package i18n

import "errors"

var (
	ErrInvalidConfig     = errors.New("invalid configuration")
	ErrInvalidDefinition = errors.New("invalid translation")
	ErrInvalidParams     = errors.New("invalid template parameters")
	ErrNotFound          = errors.New("translation not found")
	ErrLimit             = errors.New("resource limit exceeded")
	ErrSource            = errors.New("translation storage unavailable")
	ErrClosed            = errors.New("client closed")
	ErrInvalidation      = errors.New("translation saved but cache invalidation failed")
)
