package expression

import "errors"

var (
	ErrInvalidConfig     = errors.New("invalid configuration")
	ErrInvalidSchema     = errors.New("invalid schema")
	ErrInvalidExpression = errors.New("invalid expression")
	ErrInvalidContext    = errors.New("invalid evaluation context")
	ErrInvalidInput      = errors.New("invalid evaluation input")
	ErrEvaluation        = errors.New("evaluation failed")
	ErrCostLimitExceeded = errors.New("evaluation cost limit exceeded")
)
