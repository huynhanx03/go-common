package expression

import (
	"fmt"

	"cel.dev/cel-go/cel"
)

// NewCompiler creates a compiler bound to a copied schema and positive limits.
func NewCompiler(schema Schema, config Config) (*Compiler, error) {
	if config.MaxSourceBytes <= 0 || config.MaxVariables <= 0 || config.MaxCost == 0 {
		return nil, fmt.Errorf("%w: all limits must be positive", ErrInvalidConfig)
	}
	if len(schema) > config.MaxVariables {
		return nil, fmt.Errorf("%w: schema has %d variables; limit is %d", ErrInvalidSchema, len(schema), config.MaxVariables)
	}

	variables := make([]cel.EnvOption, 0, len(schema))
	declared := make(map[string]Type, len(schema))
	for _, variable := range schema {
		if !validIdentifier(variable.Name) {
			return nil, fmt.Errorf("%w: invalid variable name %q", ErrInvalidSchema, variable.Name)
		}
		if _, exists := declared[variable.Name]; exists {
			return nil, fmt.Errorf("%w: duplicate variable %q", ErrInvalidSchema, variable.Name)
		}

		celType, ok := celTypeFor(variable.Type)
		if !ok {
			return nil, fmt.Errorf("%w: unsupported type for variable %q", ErrInvalidSchema, variable.Name)
		}

		declared[variable.Name] = variable.Type
		variables = append(variables, cel.Variable(variable.Name, celType))
	}

	env, err := cel.NewEnv(variables...)
	if err != nil {
		return nil, fmt.Errorf("%w: create CEL environment: %v", ErrInvalidSchema, err)
	}

	return &Compiler{env: env, schema: declared, config: config}, nil
}

// CompileBool checks source against the compiler schema and builds a reusable Boolean program.
func (c *Compiler) CompileBool(source string) (*Program, error) {
	if c == nil || c.env == nil {
		return nil, fmt.Errorf("%w: compiler is nil", ErrInvalidConfig)
	}
	if len(source) > c.config.MaxSourceBytes {
		return nil, fmt.Errorf("%w: source is %d bytes; limit is %d", ErrInvalidExpression, len(source), c.config.MaxSourceBytes)
	}

	ast, issues := c.env.Compile(source)
	if issues != nil && issues.Err() != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidExpression, issues.Err())
	}
	if ast == nil || !ast.OutputType().IsExactType(cel.BoolType) {
		return nil, fmt.Errorf("%w: expression result must be bool", ErrInvalidExpression)
	}

	program, err := c.env.Program(ast, cel.CostLimit(c.config.MaxCost))
	if err != nil {
		return nil, fmt.Errorf("%w: create CEL program: %v", ErrInvalidExpression, err)
	}
	return &Program{program: program, schema: c.schema}, nil
}

func celTypeFor(value Type) (*cel.Type, bool) {
	switch value {
	case TypeBool:
		return cel.BoolType, true
	case TypeInt:
		return cel.IntType, true
	case TypeUint:
		return cel.UintType, true
	case TypeDouble:
		return cel.DoubleType, true
	case TypeString:
		return cel.StringType, true
	default:
		return nil, false
	}
}

func validIdentifier(name string) bool {
	if name == "" {
		return false
	}
	first := name[0]
	if !isASCIIAlpha(first) && first != '_' {
		return false
	}
	for i := 1; i < len(name); i++ {
		char := name[i]
		if !isASCIIAlpha(char) && (char < '0' || char > '9') && char != '_' {
			return false
		}
	}
	return !isCELReservedIdentifier(name)
}

func isASCIIAlpha(char byte) bool {
	return char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z'
}

func isCELReservedIdentifier(name string) bool {
	switch name {
	// Keep schema names usable as CEL identifiers; declarations alone accept
	// some tokens that the expression parser treats as literals or keywords.
	case "as", "break", "const", "continue", "else",
		"false", "for", "function", "if", "import",
		"in", "let", "loop", "namespace", "null",
		"package", "return", "true", "var", "void", "while":
		return true
	default:
		return false
	}
}
