// Package expression provides bounded, typed Boolean predicates backed by CEL.
//
// Declare the primitive inputs an expression may read, compile expressions when
// configuration is loaded or refreshed, then retain each Program with that
// configuration snapshot and reuse it during evaluation. Compilation performs
// no I/O, and evaluation accepts only the exact schema values with canonical Go
// types: bool, int64, uint64, float64, and string.
//
// The default limits are 4 KiB of source, 64 schema variables, and 10,000 CEL
// cost units. For security-sensitive decisions, callers should provide
// authoritative server-side values and treat every evaluation error as a
// failed predicate. Fixed business rules should remain ordinary Go code.
//
// Example:
//
//	schema := expression.Schema{{Name: "balance_vnd", Type: expression.TypeInt}}
//	compiler, err := expression.NewCompiler(schema, expression.DefaultConfig())
//	if err != nil {
//		return err
//	}
//	program, err := compiler.CompileBool("balance_vnd >= 500000")
//	if err != nil {
//		return err
//	}
//	eligible, err := program.Eval(ctx, map[string]any{"balance_vnd": int64(750000)})
package expression
