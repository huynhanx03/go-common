package expression

import "cel.dev/cel-go/cel"

// Type is a supported primitive input type.
type Type uint8

const (
	TypeBool Type = iota + 1
	TypeInt
	TypeUint
	TypeDouble
	TypeString
)

// Variable declares one primitive value available to an expression.
type Variable struct {
	Name string
	Type Type
}

// Schema declares the complete set of values visible to expressions.
type Schema []Variable

// Config bounds expression compilation and evaluation.
type Config struct {
	MaxSourceBytes int
	MaxVariables   int
	MaxCost        uint64
}

// DefaultConfig returns the package's reviewed expression limits.
func DefaultConfig() Config {
	return Config{
		MaxSourceBytes: 4 * 1024,
		MaxVariables:   64,
		MaxCost:        10_000,
	}
}

// Compiler checks expressions against one immutable schema and configuration.
type Compiler struct {
	env    *cel.Env
	schema map[string]Type
	config Config
}

// Program is an immutable, compiled Boolean expression safe for concurrent evaluation.
type Program struct {
	program cel.Program
	schema  map[string]Type
}
