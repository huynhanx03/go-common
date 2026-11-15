package gin

import (
	"net/http"
	"net/http/httptest"
	"testing"

	ginframework "github.com/gin-gonic/gin"
	"github.com/huynhanx03/go-common/pkg/i18n"
	"github.com/stretchr/testify/require"
)

func TestLocaleMiddlewareNegotiatesSupportedLocaleAndPreservesVary(t *testing.T) {
	ginframework.SetMode(ginframework.TestMode)
	middleware, err := NewLocaleMiddleware(LocaleConfig{
		DefaultLocale:    "vi",
		SupportedLocales: []string{"vi", "en"},
	})
	require.NoError(t, err)

	router := ginframework.New()
	router.Use(func(c *ginframework.Context) {
		c.Header("Vary", "Origin")
		c.Next()
	})
	router.Use(middleware)
	router.GET("/", func(c *ginframework.Context) {
		c.String(http.StatusOK, i18n.LocaleFromContext(c.Request.Context()))
	})

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set("Accept-Language", "fr-CA, en-US;q=0.9, vi;q=0.4")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	require.Equal(t, http.StatusOK, response.Code)
	require.Equal(t, "en", response.Body.String())
	require.ElementsMatch(t, []string{"Origin", "Accept-Language"}, response.Header().Values("Vary"))
}

func TestLocaleMiddlewareFallsBackForUnsupportedOrUnacceptablePreferences(t *testing.T) {
	ginframework.SetMode(ginframework.TestMode)
	middleware, err := NewLocaleMiddleware(LocaleConfig{
		DefaultLocale:    "vi",
		SupportedLocales: []string{"vi", "en"},
	})
	require.NoError(t, err)

	router := ginframework.New()
	router.Use(middleware)
	router.GET("/", func(c *ginframework.Context) {
		c.String(http.StatusOK, i18n.LocaleFromContext(c.Request.Context()))
	})

	for _, header := range []string{"", "fr", "en;q=0", "en;q=invalid"} {
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		if header != "" {
			request.Header.Set("Accept-Language", header)
		}
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)

		require.Equal(t, http.StatusOK, response.Code, "header %q", header)
		require.Equal(t, "vi", response.Body.String(), "header %q", header)
		require.Equal(t, []string{"Accept-Language"}, response.Header().Values("Vary"))
	}
}

func TestLocaleMiddlewareUsesHighestQualitySupportedLanguage(t *testing.T) {
	ginframework.SetMode(ginframework.TestMode)
	middleware, err := NewLocaleMiddleware(LocaleConfig{
		DefaultLocale:    "vi",
		SupportedLocales: []string{"vi", "en"},
	})
	require.NoError(t, err)
	router := ginframework.New()
	router.Use(middleware)
	router.GET("/", func(c *ginframework.Context) {
		c.String(http.StatusOK, i18n.LocaleFromContext(c.Request.Context()))
	})

	for _, test := range []struct{ header, want string }{
		{header: "en;q=0.4, vi;q=0.8", want: "vi"},
		{header: "vi;q=0.4, en;q=0.8", want: "en"},
	} {
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		request.Header.Set("Accept-Language", test.header)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		require.Equal(t, http.StatusOK, response.Code)
		require.Equal(t, test.want, response.Body.String(), "header %q", test.header)
	}
}

func TestLocaleMiddlewareDoesNotDuplicateAcceptLanguageInVary(t *testing.T) {
	ginframework.SetMode(ginframework.TestMode)
	middleware, err := NewLocaleMiddleware(LocaleConfig{
		DefaultLocale:    "vi",
		SupportedLocales: []string{"vi", "en"},
	})
	require.NoError(t, err)

	router := ginframework.New()
	router.Use(func(c *ginframework.Context) {
		c.Header("Vary", "Origin, Accept-Language")
		c.Next()
	})
	router.Use(middleware)
	router.GET("/", func(c *ginframework.Context) { c.Status(http.StatusNoContent) })
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))

	require.Equal(t, http.StatusNoContent, response.Code)
	require.Equal(t, []string{"Origin, Accept-Language"}, response.Header().Values("Vary"))
}

func TestNewLocaleMiddlewareRejectsInvalidConfiguration(t *testing.T) {
	for _, config := range []LocaleConfig{
		{DefaultLocale: "vi"},
		{DefaultLocale: "vi", SupportedLocales: []string{"en"}},
		{DefaultLocale: "vi", SupportedLocales: []string{"vi", "vi"}},
		{DefaultLocale: "en_US", SupportedLocales: []string{"en_US"}},
	} {
		_, err := NewLocaleMiddleware(config)
		require.Error(t, err, "config %+v", config)
	}
}
