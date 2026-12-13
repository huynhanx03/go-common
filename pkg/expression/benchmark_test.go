package expression_test

import (
	"context"
	"testing"

	"github.com/huynhanx03/go-common/pkg/expression"
)

const benchmarkPredicate = "balance_vnd >= 500000"

var benchmarkResult bool

func BenchmarkCompileBool(b *testing.B) {
	compiler, err := expression.NewCompiler(expression.Schema{
		{Name: "balance_vnd", Type: expression.TypeInt},
	}, expression.DefaultConfig())
	if err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := compiler.CompileBool(benchmarkPredicate); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkProgramEval(b *testing.B) {
	compiler, err := expression.NewCompiler(expression.Schema{
		{Name: "balance_vnd", Type: expression.TypeInt},
	}, expression.DefaultConfig())
	if err != nil {
		b.Fatal(err)
	}
	program, err := compiler.CompileBool(benchmarkPredicate)
	if err != nil {
		b.Fatal(err)
	}

	ctx := context.Background()
	input := map[string]any{"balance_vnd": int64(0)}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		input["balance_vnd"] = int64(i % 1_000_000)
		got, err := program.Eval(ctx, input)
		if err != nil {
			b.Fatal(err)
		}
		benchmarkResult = got
	}
}

func BenchmarkDirectPredicate(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		balanceVND := int64(i % 1_000_000)
		benchmarkResult = balanceVND >= 500000
	}
}
