package gin

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	ginframework "github.com/gin-gonic/gin"
	jsoncodec "github.com/huynhanx03/go-common/pkg/encoding/json"
	"github.com/huynhanx03/go-common/pkg/i18n"
)

type Handler struct {
	manager    *i18n.Manager
	authorizer Authorizer
}

func New(manager *i18n.Manager, authorizer Authorizer) (*Handler, error) {
	if manager == nil || nilValue(authorizer) {
		return nil, i18n.ErrInvalidConfig
	}
	return &Handler{manager: manager, authorizer: authorizer}, nil
}

func (h *Handler) RegisterRoutes(routes ginframework.IRoutes) {
	routes.GET(basePath, h.noStore(h.domains))
	routes.GET(basePath+"/:domain/entries", h.noStore(h.list))
	routes.PUT(basePath+"/:domain/entries", h.noStore(h.put))
	routes.DELETE(basePath+"/:domain/entries/:key/:locale/:form", h.noStore(h.delete))
	routes.GET(basePath+"/:domain/coverage", h.noStore(h.coverage))
}

func (h *Handler) noStore(next ginframework.HandlerFunc) ginframework.HandlerFunc {
	return func(c *ginframework.Context) {
		c.Header("Cache-Control", "no-store")
		next(c)
	}
}

func (h *Handler) domains(c *ginframework.Context) {
	domains, err := h.manager.Domains(c.Request.Context())
	if err != nil {
		writeError(c, err)
		return
	}
	visible := make([]string, 0, len(domains))
	for _, domain := range domains {
		err := h.authorizer.Authorize(c.Request.Context(), domain, ActionDomainRead)
		switch {
		case err == nil:
			visible = append(visible, domain)
		case errors.Is(err, ErrForbidden):
			continue
		default:
			writeError(c, err)
			return
		}
	}
	writeJSON(c, http.StatusOK, visible)
}

func (h *Handler) list(c *ginframework.Context) {
	domain, err := h.authorize(c, ActionDomainRead)
	if err != nil {
		writeError(c, err)
		return
	}
	limit := 0
	if raw := c.Query("limit"); raw != "" {
		limit, err = strconv.Atoi(raw)
		if err != nil {
			writeError(c, i18n.ErrInvalidDefinition)
			return
		}
	}
	page, err := h.manager.List(c.Request.Context(), domain, i18n.Query{
		Locale: c.Query("locale"), Search: c.Query("search"), After: c.Query("after"), Limit: limit,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	writeJSON(c, http.StatusOK, page)
}

func (h *Handler) put(c *ginframework.Context) {
	domain, err := h.authorize(c, ActionTranslationWrite)
	if err != nil {
		writeError(c, err)
		return
	}
	var entry i18n.Entry
	if err := decodeJSON(c, &entry); err != nil {
		writeError(c, err)
		return
	}
	entry.Domain = domain
	if err := h.manager.Put(c.Request.Context(), entry); err != nil {
		writeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) delete(c *ginframework.Context) {
	domain, err := h.authorize(c, ActionTranslationWrite)
	if err == nil {
		err = h.manager.Delete(c.Request.Context(), domain, c.Param("key"), c.Param("locale"), i18n.Form(c.Param("form")))
	}
	if err != nil {
		writeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) coverage(c *ginframework.Context) {
	domain, err := h.authorize(c, ActionDomainRead)
	if err != nil {
		writeError(c, err)
		return
	}
	locales := strings.Split(c.Query("locales"), ",")
	coverage, err := h.manager.Coverage(c.Request.Context(), domain, locales)
	if err != nil {
		writeError(c, err)
		return
	}
	writeJSON(c, http.StatusOK, coverage)
}

func (h *Handler) authorize(c *ginframework.Context, action string) (string, error) {
	domain := c.Param("domain")
	if i18n.ValidateDomain(domain) != nil {
		return "", i18n.ErrInvalidDefinition
	}
	if err := h.authorizer.Authorize(c.Request.Context(), domain, action); err != nil {
		return "", err
	}
	return domain, nil
}

func decodeJSON(c *ginframework.Context, target any) error {
	const maxRequestBytes = 32 << 10
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, maxRequestBytes))
	if err != nil {
		return errInvalidJSON
	}
	if err := jsoncodec.UnmarshalStrictLimit(body, target, maxRequestBytes); err != nil {
		return errInvalidJSON
	}
	return nil
}

func writeJSON(c *ginframework.Context, status int, value any) {
	body, err := jsoncodec.Marshal(value)
	if err != nil {
		status, body = http.StatusInternalServerError, []byte(`{"error":"internal_error"}`)
	}
	c.Data(status, "application/json; charset=utf-8", body)
}

func writeError(c *ginframework.Context, err error) {
	status, code := http.StatusInternalServerError, "internal_error"
	switch {
	case errors.Is(err, errInvalidJSON):
		status, code = http.StatusBadRequest, "invalid_json"
	case errors.Is(err, ErrUnauthenticated):
		status, code = http.StatusUnauthorized, "unauthenticated"
	case errors.Is(err, ErrForbidden):
		status, code = http.StatusForbidden, "forbidden"
	case errors.Is(err, i18n.ErrInvalidConfig), errors.Is(err, i18n.ErrInvalidDefinition), errors.Is(err, i18n.ErrInvalidParams):
		status, code = http.StatusBadRequest, "invalid_request"
	case errors.Is(err, i18n.ErrLimit):
		status, code = http.StatusRequestEntityTooLarge, "limit_exceeded"
	case errors.Is(err, i18n.ErrNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, i18n.ErrInvalidation):
		status, code = http.StatusServiceUnavailable, "cache_invalidation_pending"
	}
	writeJSON(c, status, struct {
		Error string `json:"error"`
	}{Error: code})
}
