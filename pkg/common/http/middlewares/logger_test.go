package middlewares

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/huynhanx03/go-common/pkg/logger"
)

func TestRequestLoggerUsesDurationMilliseconds(t *testing.T) {
	gin.SetMode(gin.TestMode)
	core, logs := observer.New(zapcore.InfoLevel)
	engine := gin.New()
	engine.Use(RequestLogger(logger.Wrap(zap.New(core))))
	engine.GET("/health", func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	response := httptest.NewRecorder()
	engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/health", nil))

	entries := logs.FilterMessage("request").All()
	if len(entries) != 1 {
		t.Fatalf("request logs = %d, want 1", len(entries))
	}
	fields := entries[0].ContextMap()
	if duration, ok := fields["duration_ms"].(float64); !ok || duration < 0 {
		t.Fatalf("duration_ms = %#v, want nonnegative numeric milliseconds", fields["duration_ms"])
	}
	if _, exists := fields["latency"]; exists {
		t.Fatal("legacy latency field is present")
	}
}

func TestRedactQuery(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"plain params untouched", "page=2&limit=10", "page=2&limit=10"},
		{"token masked", "token=abc123", "token=REDACTED"},
		{"mixed keeps others", "page=2&access_token=abc", "access_token=REDACTED&page=2"},
		{"password masked", "password=hunter2", "password=REDACTED"},
		{"api key masked", "api_key=xyz", "api_key=REDACTED"},
		{"case insensitive", "Authorization=Bearer1", "Authorization=REDACTED"},
		{"oauth code masked", "code=4%2F0AX4", "code=REDACTED"},
		{"websocket ticket masked", "ticket=single-use-secret", "ticket=REDACTED"},
		{"source code masked", "source_code=package+main", "source_code=REDACTED"},
		{"opaque payload masked", "payload=private", "payload=REDACTED"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := redactQuery(tc.in); got != tc.want {
				t.Errorf("redactQuery(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestIsSensitiveParam(t *testing.T) {
	for _, key := range []string{"token", "refresh_token", "PASSWORD", "client_secret", "auth", "ticket", "otp", "signature", "source_code", "payload", "request_body"} {
		if !isSensitiveParam(key) {
			t.Errorf("isSensitiveParam(%q) = false, want true", key)
		}
	}
	for _, key := range []string{"page", "limit", "sort", "keyword", "user_id"} {
		if isSensitiveParam(key) {
			t.Errorf("isSensitiveParam(%q) = true, want false", key)
		}
	}
}
