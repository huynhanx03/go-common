package jetstream

import "errors"

var (
	ErrInvalidConfig          = errors.New("invalid config")
	ErrClientClosed           = errors.New("client closed")
	ErrInvalidMessage         = errors.New("invalid message")
	ErrMissingAcknowledgement = errors.New("missing publish acknowledgement")
	ErrClientUnavailable      = errors.New("client unavailable")
)
