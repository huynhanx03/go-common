package expression_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/huynhanx03/go-common/pkg/expression"
)

func TestCompileBool(t *testing.T) {
	t.Parallel()

	t.Run("compiles typed boolean predicate", func(t *testing.T) {
		t.Parallel()

		compiler, err := expression.NewCompiler(expression.Schema{
			{Name: "balance_vnd", Type: expression.TypeInt},
		}, expression.DefaultConfig())
		if err != nil {
			t.Fatalf("NewCompiler() error = %v", err)
		}

		if _, err := compiler.CompileBool("balance_vnd >= 500000"); err != nil {
			t.Fatalf("CompileBool() error = %v", err)
		}
	})

	tests := []struct {
		name   string
		source string
	}{
		{name: "invalid syntax", source: "balance_vnd >= "},
		{name: "undeclared variable", source: "account_balance > 0"},
		{name: "incompatible types", source: `balance_vnd > "500000"`},
		{name: "non boolean output", source: "balance_vnd + 1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			compiler, err := expression.NewCompiler(expression.Schema{
				{Name: "balance_vnd", Type: expression.TypeInt},
			}, expression.DefaultConfig())
			if err != nil {
				t.Fatalf("NewCompiler() error = %v", err)
			}

			if _, err := compiler.CompileBool(tt.source); !errors.Is(err, expression.ErrInvalidExpression) {
				t.Fatalf("CompileBool() error = %v, want ErrInvalidExpression", err)
			}
		})
	}
}

func TestNewCompilerRejectsInvalidSchema(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		schema expression.Schema
	}{
		{
			name: "duplicate variable",
			schema: expression.Schema{
				{Name: "balance", Type: expression.TypeInt},
				{Name: "balance", Type: expression.TypeInt},
			},
		},
		{
			name: "invalid identifier",
			schema: expression.Schema{
				{Name: "balance-vnd", Type: expression.TypeInt},
			},
		},
		{
			name: "non ASCII identifier",
			schema: expression.Schema{
				{Name: "balancé", Type: expression.TypeInt},
			},
		},
		{
			name: "identifier starts with digit",
			schema: expression.Schema{
				{Name: "1balance", Type: expression.TypeInt},
			},
		},
		{
			name: "empty identifier",
			schema: expression.Schema{
				{Name: "", Type: expression.TypeInt},
			},
		},
		{
			name: "unsupported type",
			schema: expression.Schema{
				{Name: "balance", Type: expression.Type(255)},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if _, err := expression.NewCompiler(tt.schema, expression.DefaultConfig()); !errors.Is(err, expression.ErrInvalidSchema) {
				t.Fatalf("NewCompiler() error = %v, want ErrInvalidSchema", err)
			}
		})
	}
}

func TestNewCompilerRejectsCELReservedIdentifier(t *testing.T) {
	t.Parallel()

	if _, err := expression.NewCompiler(expression.Schema{
		{Name: "true", Type: expression.TypeBool},
	}, expression.DefaultConfig()); !errors.Is(err, expression.ErrInvalidSchema) {
		t.Fatalf("NewCompiler() error = %v, want ErrInvalidSchema", err)
	}
}

func TestNilReceiversReturnErrors(t *testing.T) {
	t.Parallel()

	var compiler *expression.Compiler
	if _, err := compiler.CompileBool("true"); !errors.Is(err, expression.ErrInvalidConfig) {
		t.Fatalf("CompileBool() error = %v, want ErrInvalidConfig", err)
	}

	var program *expression.Program
	if got, err := program.Eval(context.Background(), nil); got || !errors.Is(err, expression.ErrEvaluation) {
		t.Fatalf("Eval() = (%t, %v), want false and ErrEvaluation", got, err)
	}
}

func TestNewCompilerRejectsNonPositiveLimits(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name   string
		update func(*expression.Config)
	}{
		{name: "source bytes", update: func(config *expression.Config) { config.MaxSourceBytes = 0 }},
		{name: "variables", update: func(config *expression.Config) { config.MaxVariables = 0 }},
		{name: "cost", update: func(config *expression.Config) { config.MaxCost = 0 }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			config := expression.DefaultConfig()
			tt.update(&config)
			if _, err := expression.NewCompiler(nil, config); !errors.Is(err, expression.ErrInvalidConfig) {
				t.Fatalf("NewCompiler() error = %v, want ErrInvalidConfig", err)
			}
		})
	}
}

func TestCompilerEnforcesConfiguredSchemaAndSourceLimits(t *testing.T) {
	t.Parallel()

	t.Run("variable count", func(t *testing.T) {
		t.Parallel()

		config := expression.DefaultConfig()
		config.MaxVariables = 2
		compiler, err := expression.NewCompiler(expression.Schema{
			{Name: "first", Type: expression.TypeBool},
			{Name: "second", Type: expression.TypeBool},
		}, config)
		if err != nil {
			t.Fatalf("NewCompiler() at variable limit error = %v", err)
		}
		program, err := compiler.CompileBool("first && second")
		if err != nil {
			t.Fatalf("CompileBool() at variable limit error = %v", err)
		}
		got, err := program.Eval(context.Background(), map[string]any{
			"first":  true,
			"second": true,
		})
		if err != nil || !got {
			t.Fatalf("Eval() at variable limit = (%t, %v), want (true, nil)", got, err)
		}

		_, err = expression.NewCompiler(expression.Schema{
			{Name: "first", Type: expression.TypeBool},
			{Name: "second", Type: expression.TypeBool},
			{Name: "third", Type: expression.TypeBool},
		}, config)
		if !errors.Is(err, expression.ErrInvalidSchema) {
			t.Fatalf("NewCompiler() above variable limit error = %v, want ErrInvalidSchema", err)
		}
	})

	t.Run("source bytes", func(t *testing.T) {
		t.Parallel()

		config := expression.DefaultConfig()
		config.MaxSourceBytes = 4
		compiler, err := expression.NewCompiler(nil, config)
		if err != nil {
			t.Fatalf("NewCompiler() error = %v", err)
		}
		program, err := compiler.CompileBool("true")
		if err != nil {
			t.Fatalf("CompileBool() at source limit error = %v", err)
		}
		got, err := program.Eval(context.Background(), nil)
		if err != nil || !got {
			t.Fatalf("Eval() at source limit = (%t, %v), want (true, nil)", got, err)
		}

		if _, err := compiler.CompileBool("true "); !errors.Is(err, expression.ErrInvalidExpression) {
			t.Fatalf("CompileBool() above source limit error = %v, want ErrInvalidExpression", err)
		}
	})
}

func TestCompilerCountsSourceLimitInBytes(t *testing.T) {
	t.Parallel()

	const source = `"é" == "é"`
	if len(source) <= utf8.RuneCountInString(source) {
		t.Fatal("test source must contain multibyte UTF-8 characters")
	}

	config := expression.DefaultConfig()
	config.MaxSourceBytes = utf8.RuneCountInString(source)
	compiler, err := expression.NewCompiler(nil, config)
	if err != nil {
		t.Fatalf("NewCompiler() error = %v", err)
	}
	if _, err := compiler.CompileBool(source); !errors.Is(err, expression.ErrInvalidExpression) {
		t.Fatalf("CompileBool() error = %v, want ErrInvalidExpression when UTF-8 source exceeds byte limit", err)
	}
}

func TestCompilerCopiesDeclaredSchema(t *testing.T) {
	t.Parallel()

	schema := expression.Schema{{Name: "balance", Type: expression.TypeInt}}
	compiler, err := expression.NewCompiler(schema, expression.DefaultConfig())
	if err != nil {
		t.Fatalf("NewCompiler() error = %v", err)
	}

	schema[0] = expression.Variable{Name: "label", Type: expression.TypeString}
	program, err := compiler.CompileBool("balance >= 500")
	if err != nil {
		t.Fatalf("CompileBool() after caller mutates schema = %v", err)
	}

	got, err := program.Eval(context.Background(), map[string]any{"balance": int64(500)})
	if err != nil || !got {
		t.Fatalf("Eval() with original declared schema = (%t, %v), want (true, nil)", got, err)
	}
}

func TestProgramEvalThresholdAndCompoundPredicate(t *testing.T) {
	t.Parallel()

	t.Run("integer threshold", func(t *testing.T) {
		t.Parallel()

		program := compileForTest(t, expression.Schema{
			{Name: "balance_vnd", Type: expression.TypeInt},
		}, expression.DefaultConfig(), "balance_vnd >= 500000")

		for _, tt := range []struct {
			name  string
			value int64
			want  bool
		}{
			{name: "at threshold", value: 500000, want: true},
			{name: "below threshold", value: 499999, want: false},
		} {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				got, err := program.Eval(context.Background(), map[string]any{"balance_vnd": tt.value})
				if err != nil {
					t.Fatalf("Eval() error = %v", err)
				}
				if got != tt.want {
					t.Fatalf("Eval() = %t, want %t", got, tt.want)
				}
			})
		}
	})

	t.Run("compound predicate with list literal", func(t *testing.T) {
		t.Parallel()

		program := compileForTest(t, expression.Schema{
			{Name: "enabled", Type: expression.TypeBool},
			{Name: "tier", Type: expression.TypeString},
		}, expression.DefaultConfig(), `enabled && tier in ["gold", "platinum"]`)

		for _, tt := range []struct {
			name  string
			input map[string]any
			want  bool
		}{
			{name: "enabled allowed tier", input: map[string]any{"enabled": true, "tier": "gold"}, want: true},
			{name: "disabled allowed tier", input: map[string]any{"enabled": false, "tier": "platinum"}, want: false},
			{name: "enabled other tier", input: map[string]any{"enabled": true, "tier": "bronze"}, want: false},
		} {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				got, err := program.Eval(context.Background(), tt.input)
				if err != nil {
					t.Fatalf("Eval() error = %v", err)
				}
				if got != tt.want {
					t.Fatalf("Eval() = %t, want %t", got, tt.want)
				}
			})
		}
	})
}

func TestProgramEvalSupportsPredicateWithoutInputs(t *testing.T) {
	t.Parallel()

	program := compileForTest(t, nil, expression.DefaultConfig(), "true")
	got, err := program.Eval(context.Background(), nil)
	if err != nil {
		t.Fatalf("Eval() error = %v", err)
	}
	if !got {
		t.Fatal("Eval() = false, want true")
	}
}

func TestProgramEvalRejectsInputsOutsideSchema(t *testing.T) {
	t.Parallel()

	program := compileForTest(t, expression.Schema{
		{Name: "active", Type: expression.TypeBool},
		{Name: "balance", Type: expression.TypeInt},
	}, expression.DefaultConfig(), "active && balance > 0")

	for _, tt := range []struct {
		name  string
		input map[string]any
	}{
		{name: "missing variable", input: map[string]any{"active": true}},
		{name: "extra variable", input: map[string]any{"active": true, "balance": int64(10), "admin": true}},
		{name: "native int is not int64", input: map[string]any{"active": true, "balance": 10}},
		{name: "wrong boolean type", input: map[string]any{"active": "true", "balance": int64(10)}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := program.Eval(context.Background(), tt.input)
			if got {
				t.Fatal("Eval() = true for invalid input")
			}
			if !errors.Is(err, expression.ErrInvalidInput) {
				t.Fatalf("Eval() error = %v, want ErrInvalidInput", err)
			}
		})
	}
}

func TestProgramEvalPreservesContextCancellation(t *testing.T) {
	t.Parallel()

	program := compileForTest(t, expression.Schema{
		{Name: "enabled", Type: expression.TypeBool},
	}, expression.DefaultConfig(), "enabled")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	got, err := program.Eval(ctx, map[string]any{"enabled": true})
	if got {
		t.Fatal("Eval() = true after context cancellation")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Eval() error = %v, want context.Canceled", err)
	}
	if !errors.Is(err, expression.ErrEvaluation) {
		t.Fatalf("Eval() error = %v, want ErrEvaluation", err)
	}
	if _, err := program.Eval(nil, map[string]any{"enabled": true}); !errors.Is(err, expression.ErrInvalidContext) {
		t.Fatalf("Eval(nil) error = %v, want ErrInvalidContext", err)
	}

	deadlineCtx, cancelDeadline := context.WithTimeout(context.Background(), 0)
	defer cancelDeadline()
	if _, err := program.Eval(deadlineCtx, map[string]any{"enabled": true}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Eval() error = %v, want context.DeadlineExceeded", err)
	}
}

func TestProgramEvalAcceptsCanonicalPrimitiveValues(t *testing.T) {
	t.Parallel()

	program := compileForTest(t, expression.Schema{
		{Name: "enabled", Type: expression.TypeBool},
		{Name: "count", Type: expression.TypeUint},
		{Name: "ratio", Type: expression.TypeDouble},
		{Name: "label", Type: expression.TypeString},
	}, expression.DefaultConfig(), `enabled && count > 0u && ratio < 3.5 && label == "ok"`)

	got, err := program.Eval(context.Background(), map[string]any{
		"enabled": true,
		"count":   uint64(2),
		"ratio":   float64(3.25),
		"label":   "ok",
	})
	if err != nil {
		t.Fatalf("Eval() error = %v", err)
	}
	if !got {
		t.Fatal("Eval() = false, want true")
	}
}

func TestProgramEvalAcceptsZeroValuesForCanonicalPrimitiveTypes(t *testing.T) {
	t.Parallel()

	program := compileForTest(t, expression.Schema{
		{Name: "enabled", Type: expression.TypeBool},
		{Name: "balance", Type: expression.TypeInt},
		{Name: "count", Type: expression.TypeUint},
		{Name: "ratio", Type: expression.TypeDouble},
		{Name: "label", Type: expression.TypeString},
	}, expression.DefaultConfig(), `!enabled && balance == 0 && count == 0u && ratio == 0.0 && label == ""`)

	got, err := program.Eval(context.Background(), map[string]any{
		"enabled": false,
		"balance": int64(0),
		"count":   uint64(0),
		"ratio":   float64(0),
		"label":   "",
	})
	if err != nil || !got {
		t.Fatalf("Eval() with canonical zero values = (%t, %v), want (true, nil)", got, err)
	}
}

func TestProgramEvalRejectsWrongGoTypeForEveryPrimitive(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		wantType  expression.Type
		wrongType any
	}{
		{name: "boolean", wantType: expression.TypeBool, wrongType: int64(1)},
		{name: "signed integer", wantType: expression.TypeInt, wrongType: int(1)},
		{name: "unsigned integer", wantType: expression.TypeUint, wrongType: int64(1)},
		{name: "double", wantType: expression.TypeDouble, wrongType: float32(1)},
		{name: "string", wantType: expression.TypeString, wrongType: []byte("value")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			program := compileForTest(t, expression.Schema{{Name: "value", Type: tt.wantType}}, expression.DefaultConfig(), "true")
			got, err := program.Eval(context.Background(), map[string]any{"value": tt.wrongType})
			if got {
				t.Fatal("Eval() = true for an input with a non-canonical Go type")
			}
			if !errors.Is(err, expression.ErrInvalidInput) {
				t.Fatalf("Eval() error = %v, want ErrInvalidInput", err)
			}
		})
	}
}

func TestProgramEvalHonorsCELBooleanShortCircuit(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		source string
		input  bool
		want   bool
	}{
		{name: "true disjunction skips failing right side", source: "enabled || 1 / 0 > 0", input: true, want: true},
		{name: "false conjunction skips failing right side", source: "enabled && 1 / 0 > 0", input: false, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			program := compileForTest(t, expression.Schema{{Name: "enabled", Type: expression.TypeBool}}, expression.DefaultConfig(), tt.source)
			got, err := program.Eval(context.Background(), map[string]any{"enabled": tt.input})
			if err != nil || got != tt.want {
				t.Fatalf("Eval() = (%t, %v), want (%t, nil)", got, err, tt.want)
			}
		})
	}
}

func TestProgramEvalFailsClosedOnRuntimeError(t *testing.T) {
	t.Parallel()

	program := compileForTest(t, nil, expression.DefaultConfig(), "1 / 0 > 0")
	got, err := program.Eval(context.Background(), nil)
	if got {
		t.Fatal("Eval() = true after CEL runtime error")
	}
	if !errors.Is(err, expression.ErrEvaluation) {
		t.Fatalf("Eval() error = %v, want ErrEvaluation", err)
	}
}

func TestProgramEvalEnforcesCostLimit(t *testing.T) {
	t.Parallel()

	config := expression.DefaultConfig()
	config.MaxCost = 1
	program := compileForTest(t, expression.Schema{
		{Name: "enabled", Type: expression.TypeBool},
	}, config, "enabled && enabled && enabled && enabled && enabled")

	got, err := program.Eval(context.Background(), map[string]any{"enabled": true})
	if got {
		t.Fatal("Eval() = true after exceeding the cost limit")
	}
	if !errors.Is(err, expression.ErrEvaluation) || !errors.Is(err, expression.ErrCostLimitExceeded) {
		t.Fatalf("Eval() error = %v, want ErrEvaluation and ErrCostLimitExceeded", err)
	}
}

func TestProgramEvalFailsClosedOnCELRuntimeError(t *testing.T) {
	t.Parallel()

	program := compileForTest(t, expression.Schema{
		{Name: "balance", Type: expression.TypeInt},
		{Name: "divisor", Type: expression.TypeInt},
	}, expression.DefaultConfig(), "balance / divisor > 10")

	got, err := program.Eval(context.Background(), map[string]any{
		"balance": int64(100),
		"divisor": int64(0),
	})
	if got {
		t.Fatal("Eval() = true after a CEL runtime error")
	}
	if !errors.Is(err, expression.ErrEvaluation) {
		t.Fatalf("Eval() error = %v, want ErrEvaluation", err)
	}
}

func TestProgramEvalSupportsConcurrentReuse(t *testing.T) {
	t.Parallel()

	program := compileForTest(t, expression.Schema{
		{Name: "balance", Type: expression.TypeInt},
		{Name: "minimum", Type: expression.TypeInt},
	}, expression.DefaultConfig(), "balance >= minimum")

	const evaluations = 32
	var wg sync.WaitGroup
	errCh := make(chan error, evaluations)
	for i := 0; i < evaluations; i++ {
		wg.Add(1)
		go func(value int64) {
			defer wg.Done()
			got, err := program.Eval(context.Background(), map[string]any{
				"balance": value,
				"minimum": int64(16),
			})
			if err != nil {
				errCh <- err
				return
			}
			if got != (value >= 16) {
				errCh <- fmt.Errorf("Eval(%d) = %t, want %t", value, got, value >= 16)
			}
		}(int64(i))
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
}

func FuzzCompileBool(f *testing.F) {
	f.Add("true")
	f.Add("enabled && balance > 0")
	f.Add("1 / 0 > 0")
	f.Add("enabled &&")
	f.Add("unknown > 0")

	config := expression.DefaultConfig()
	config.MaxSourceBytes = 256
	compiler, err := expression.NewCompiler(nil, config)
	if err != nil {
		f.Fatalf("NewCompiler() error = %v", err)
	}

	f.Fuzz(func(t *testing.T, source string) {
		program, err := compiler.CompileBool(source)
		if err != nil {
			if !errors.Is(err, expression.ErrInvalidExpression) {
				t.Fatalf("CompileBool() error = %v, want ErrInvalidExpression", err)
			}
			return
		}
		if program == nil {
			t.Fatal("CompileBool() returned a nil program without an error")
		}

		got, err := program.Eval(context.Background(), nil)
		if err != nil && !errors.Is(err, expression.ErrEvaluation) {
			t.Fatalf("Eval() error = %v, want ErrEvaluation", err)
		}
		if err != nil && got {
			t.Fatal("Eval() = true after evaluation error")
		}
	})
}

func compileForTest(t *testing.T, schema expression.Schema, config expression.Config, source string) *expression.Program {
	t.Helper()

	compiler, err := expression.NewCompiler(schema, config)
	if err != nil {
		t.Fatalf("NewCompiler() error = %v", err)
	}
	program, err := compiler.CompileBool(source)
	if err != nil {
		t.Fatalf("CompileBool() error = %v", err)
	}
	return program
}
