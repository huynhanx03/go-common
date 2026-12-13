package authorization_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/huynhanx03/go-common/pkg/security/authentication"
	"github.com/huynhanx03/go-common/pkg/security/authorization"
)

func TestRequestValidateAcceptsValidRequests(t *testing.T) {
	now := time.Date(2026, 7, 18, 12, 0, 0, 0, time.UTC)
	base := validRequest(now)
	scoped := base
	scoped.Scope = authorization.Scope{Type: "tenant-2_team", ID: "acme"}
	scoped.ResourceID = "contest:1"
	anonymous := base
	anonymous.Principal = authentication.Anonymous()

	tests := []struct {
		name    string
		request authorization.Request
	}{
		{name: "legacy request without optional scope", request: base},
		{name: "scoped request with resource ID", request: scoped},
		{name: "anonymous request shape", request: anonymous},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := test.request.Validate(now); err != nil {
				t.Fatalf("Validate() error = %v", err)
			}
		})
	}
}

func TestRequestValidateRejectsInvalidRequests(t *testing.T) {
	now := time.Date(2026, 7, 18, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		mutate func(*authorization.Request)
	}{
		{
			name: "missing authenticated subject",
			mutate: func(request *authorization.Request) {
				request.Principal.Subject = ""
			},
		},
		{
			name: "expired principal",
			mutate: func(request *authorization.Request) {
				request.Principal.AuthenticatedUntil = now
			},
		},
		{
			name: "missing resource",
			mutate: func(request *authorization.Request) {
				request.Resource = ""
			},
		},
		{
			name: "padded resource",
			mutate: func(request *authorization.Request) {
				request.Resource = " document"
			},
		},
		{
			name: "control character in resource",
			mutate: func(request *authorization.Request) {
				request.Resource = "doc\nument"
			},
		},
		{
			name: "resource exceeds limit",
			mutate: func(request *authorization.Request) {
				request.Resource = strings.Repeat("r", 257)
			},
		},
		{
			name: "padded resource ID",
			mutate: func(request *authorization.Request) {
				request.ResourceID = " contest:1"
			},
		},
		{
			name: "resource ID exceeds limit",
			mutate: func(request *authorization.Request) {
				request.ResourceID = strings.Repeat("r", 257)
			},
		},
		{
			name: "missing action",
			mutate: func(request *authorization.Request) {
				request.Action = ""
			},
		},
		{
			name: "control character in action",
			mutate: func(request *authorization.Request) {
				request.Action = "re\nad"
			},
		},
		{
			name: "action exceeds limit",
			mutate: func(request *authorization.Request) {
				request.Action = strings.Repeat("a", 129)
			},
		},
		{
			name: "invalid scope type",
			mutate: func(request *authorization.Request) {
				request.Scope = authorization.Scope{Type: "Tenant", ID: "acme"}
			},
		},
		{
			name: "invalid scope ID",
			mutate: func(request *authorization.Request) {
				request.Scope = authorization.Scope{Type: "tenant", ID: "ac\nme"}
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := validRequest(now)
			test.mutate(&request)
			if err := request.Validate(now); !errors.Is(err, authorization.ErrInvalidRequest) {
				t.Fatalf("Validate() error = %v, want invalid request", err)
			}
		})
	}
}

func TestScopeValidateAcceptsValidScopeAndBuildsItsKey(t *testing.T) {
	scope := authorization.Scope{Type: "tenant-2_team", ID: "acme"}
	if err := scope.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if got, want := scope.Key(), "tenant-2_team:acme"; got != want {
		t.Fatalf("Key() = %q, want %q", got, want)
	}
}

func TestScopeValidateRejectsInvalidScopes(t *testing.T) {
	tests := []struct {
		name  string
		scope authorization.Scope
	}{
		{name: "missing type", scope: authorization.Scope{ID: "acme"}},
		{name: "type exceeds limit", scope: authorization.Scope{Type: strings.Repeat("a", 65), ID: "acme"}},
		{name: "uppercase type", scope: authorization.Scope{Type: "Tenant", ID: "acme"}},
		{name: "digit at start of type", scope: authorization.Scope{Type: "1tenant", ID: "acme"}},
		{name: "separator at start of type", scope: authorization.Scope{Type: "_tenant", ID: "acme"}},
		{name: "missing ID", scope: authorization.Scope{Type: "tenant"}},
		{name: "ID exceeds limit", scope: authorization.Scope{Type: "tenant", ID: strings.Repeat("i", 257)}},
		{name: "padded ID", scope: authorization.Scope{Type: "tenant", ID: " acme"}},
		{name: "control character in ID", scope: authorization.Scope{Type: "tenant", ID: "ac\nme"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := test.scope.Validate(); !errors.Is(err, authorization.ErrInvalidRequest) {
				t.Fatalf("Validate() error = %v, want invalid request", err)
			}
		})
	}
}

func TestDefaultSystemScopeIsUsable(t *testing.T) {
	scope := authorization.DefaultSystemScope()
	if err := scope.Validate(); err != nil {
		t.Fatalf("DefaultSystemScope().Validate() error = %v", err)
	}
	if scope.Key() == "" {
		t.Fatal("DefaultSystemScope().Key() is empty")
	}
}

func validRequest(now time.Time) authorization.Request {
	return authorization.Request{
		Principal: authentication.Principal{
			Authenticated:      true,
			Subject:            "user:1",
			AuthenticatedUntil: now.Add(time.Minute),
		},
		Resource: "document",
		Action:   "read",
	}
}
