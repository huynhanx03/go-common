package expression

import (
	"context"
	"errors"
	"fmt"

	celtypes "cel.dev/cel-go/common/types"
	"cel.dev/cel-go/interpreter"
)

// Eval evaluates the compiled predicate against exactly the values declared by its schema.
// Callers must not mutate input while evaluation is in progress.
func (p *Program) Eval(ctx context.Context, input map[string]any) (bool, error) {
	if ctx == nil {
		return false, fmt.Errorf("%w: context is nil", ErrInvalidContext)
	}
	if p == nil || p.program == nil {
		return false, fmt.Errorf("%w: program is nil", ErrEvaluation)
	}
	if err := ctx.Err(); err != nil {
		return false, fmt.Errorf("%w: %w", ErrEvaluation, err)
	}
	if err := validateInput(p.schema, input); err != nil {
		return false, err
	}
	if input == nil {
		input = map[string]any{}
	}

	result, _, err := p.program.ContextEval(ctx, input)
	if err != nil {
		return false, normalizeEvaluationError(err)
	}
	if celtypes.IsError(result) || celtypes.IsUnknown(result) {
		return false, fmt.Errorf("%w: CEL returned an error or unknown value", ErrEvaluation)
	}
	value, ok := result.(celtypes.Bool)
	if !ok {
		return false, fmt.Errorf("%w: CEL returned %T instead of bool", ErrEvaluation, result)
	}
	return bool(value), nil
}

func validateInput(schema map[string]Type, input map[string]any) error {
	for name, expected := range schema {
		value, exists := input[name]
		if !exists {
			return fmt.Errorf("%w: missing variable %q", ErrInvalidInput, name)
		}
		if !matchesType(expected, value) {
			return fmt.Errorf("%w: variable %q has type %T", ErrInvalidInput, name, value)
		}
	}
	for name := range input {
		if _, exists := schema[name]; !exists {
			return fmt.Errorf("%w: undeclared variable %q", ErrInvalidInput, name)
		}
	}
	return nil
}

func matchesType(expected Type, value any) bool {
	switch expected {
	case TypeBool:
		_, ok := value.(bool)
		return ok
	case TypeInt:
		_, ok := value.(int64)
		return ok
	case TypeUint:
		_, ok := value.(uint64)
		return ok
	case TypeDouble:
		_, ok := value.(float64)
		return ok
	case TypeString:
		_, ok := value.(string)
		return ok
	default:
		return false
	}
}

func normalizeEvaluationError(err error) error {
	var cancelled interpreter.EvalCancelledError
	if errors.As(err, &cancelled) && cancelled.Cause == interpreter.CostLimitExceeded {
		return fmt.Errorf("%w: %w", ErrEvaluation, ErrCostLimitExceeded)
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %w", ErrEvaluation, err)
	}
	return fmt.Errorf("%w: %v", ErrEvaluation, err)
}
