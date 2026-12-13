package jetstreamoutbox

import "errors"

var (
	ErrInvalidRoutes  = errors.New("invalid routes")
	ErrInvalidMessage = errors.New("invalid message")
)

const (
	codeRouteNotConfigured = "route_not_configured"
	codeInvalidMessage     = "invalid_message"
	codePublish            = "publish_error"
)
