package gin

import "net/http"

const basePath = "/v1/i18n/domains"

const (
	ActionDomainRead       = "domain:read"
	ActionTranslationWrite = "translation:write"
)

type requestError struct {
	status int
	code   string
}

func (e requestError) Error() string { return e.code }

var errInvalidJSON = requestError{status: http.StatusBadRequest, code: "invalid_json"}
