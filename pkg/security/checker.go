package security

import (
	"context"
	"errors"
	"reflect"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/huynhanx03/go-common/pkg/security/authentication"
	"github.com/huynhanx03/go-common/pkg/security/authorization"
)

// Config injects the engines used by the checker. An engine may be omitted
// when its operation is not used.
type Config struct {
	Verifier   authentication.Verifier
	Authorizer authorization.Authorizer
	Clock      func() time.Time
}

type Checker struct {
	verifier   authentication.Verifier
	authorizer authorization.Authorizer
	clock      func() time.Time
}

type Permission struct {
	Scope      authorization.Scope
	Resource   string
	ResourceID string
	Action     string
}

type Request struct {
	Token       string
	Purpose     authentication.TokenPurpose
	Permissions []Permission
}

type Result struct {
	Principal authentication.Principal
	Decision  authorization.Decision
}

func NewChecker(config Config) *Checker {
	if nilDependency(config.Verifier) {
		config.Verifier = nil
	}
	if nilDependency(config.Authorizer) {
		config.Authorizer = nil
	}
	if config.Clock == nil {
		config.Clock = time.Now
	}
	return &Checker{verifier: config.Verifier, authorizer: config.Authorizer, clock: config.Clock}
}

// Check authenticates a token and requires at least one allowed permission.
// Failed checks never return an authenticated principal.
func (c *Checker) Check(ctx context.Context, request Request) (Result, error) {
	principal, err := c.Authenticate(ctx, request.Token, request.Purpose)
	if err != nil {
		return Result{}, err
	}
	decision, err := c.Authorize(ctx, principal, request.Permissions...)
	if err != nil {
		return Result{Decision: decision}, err
	}
	return Result{Principal: principal, Decision: decision}, nil
}

func (c *Checker) Authenticate(ctx context.Context, token string, purpose authentication.TokenPurpose) (authentication.Principal, error) {
	if ctx == nil {
		return authentication.Anonymous(), ErrInvalidRequest
	}
	ctx, span := otel.Tracer("go-common/security").Start(ctx, "security.authenticate")
	defer span.End()
	setSecurityString(span, "authentication.purpose", string(purpose))
	if err := ctx.Err(); err != nil {
		setSecurityString(span, "authentication.result", "canceled")
		return authentication.Anonymous(), err
	}
	if c == nil || c.verifier == nil {
		setSecurityFailure(span, "authentication.result", "authentication configuration unavailable")
		return authentication.Anonymous(), ErrInvalidConfiguration
	}
	if purpose.Validate() != nil {
		setSecurityString(span, "authentication.result", "rejected")
		return authentication.Anonymous(), ErrInvalidRequest
	}
	if token == "" {
		setSecurityString(span, "authentication.result", "rejected")
		return authentication.Anonymous(), ErrUnauthenticated
	}
	principal, err := c.verifier.Verify(ctx, token, purpose)
	if contextError := ctx.Err(); contextError != nil {
		setSecurityString(span, "authentication.result", "canceled")
		return authentication.Anonymous(), contextError
	}
	if err != nil {
		setSecurityString(span, "authentication.result", "rejected")
		return authentication.Anonymous(), errors.Join(ErrUnauthenticated, err)
	}
	if err := validatePrincipal(principal, c.clock()); err != nil {
		setSecurityString(span, "authentication.result", "rejected")
		return authentication.Anonymous(), err
	}
	setSecurityString(span, "authentication.result", "authenticated")
	return principal, nil
}

// Principal reads a verified identity from context and checks its lifetime before
// application code resolves permissions. Authorize rechecks it after resolution.
func (c *Checker) Principal(ctx context.Context) (authentication.Principal, error) {
	if ctx == nil {
		return authentication.Anonymous(), ErrUnauthenticated
	}
	if err := ctx.Err(); err != nil {
		return authentication.Anonymous(), err
	}
	if c == nil {
		return authentication.Anonymous(), ErrInvalidConfiguration
	}
	principal, _ := authentication.FromContext(ctx)
	if err := validatePrincipal(principal, c.clock()); err != nil {
		return authentication.Anonymous(), err
	}
	return principal, nil
}

// Authorize evaluates any-of requirements. All requirements are validated before
// evaluation; an evaluator error stops the check instead of trying another rule.
func (c *Checker) Authorize(ctx context.Context, principal authentication.Principal, permissions ...Permission) (authorization.Decision, error) {
	if ctx == nil {
		return authorization.Decision{}, ErrInvalidRequest
	}
	ctx, span := otel.Tracer("go-common/security").Start(ctx, "security.authorize")
	defer span.End()
	setSecurityInt64(span, "authorization.requirement_count", int64(len(permissions)))
	if err := ctx.Err(); err != nil {
		setSecurityString(span, "authorization.decision", "canceled")
		return authorization.Decision{}, err
	}
	if c == nil || c.authorizer == nil {
		setSecurityFailure(span, "authorization.decision", "authorization configuration unavailable")
		return authorization.Decision{}, ErrInvalidConfiguration
	}
	now := c.clock()
	if err := validatePrincipal(principal, now); err != nil {
		setSecurityString(span, "authorization.decision", "rejected")
		return authorization.Decision{}, err
	}
	if len(permissions) == 0 {
		setSecurityString(span, "authorization.decision", "invalid_request")
		return authorization.Decision{}, ErrInvalidRequest
	}
	for _, permission := range permissions {
		if err := permission.request(principal).Validate(now); err != nil {
			setSecurityString(span, "authorization.decision", "invalid_request")
			return authorization.Decision{}, errors.Join(ErrInvalidRequest, err)
		}
	}
	if len(permissions) == 1 {
		setSecurityString(span, "authorization.resource", permissions[0].Resource)
		setSecurityString(span, "authorization.action", permissions[0].Action)
	}
	decision := authorization.Decision{Reason: authorization.ReasonPolicyDenied}
	for _, permission := range permissions {
		var err error
		decision, err = c.authorizer.Authorize(ctx, permission.request(principal))
		if contextError := ctx.Err(); contextError != nil {
			err = contextError
		}
		if err != nil {
			decision.Allowed = false
			decision.Reason = authorization.ReasonEvaluationError
			setAuthorizationDecision(span, decision, "error")
			setSecurityFailure(span, "authorization.decision", "authorization evaluation failed")
			return decision, errors.Join(authorization.ErrEvaluation, err)
		}
		if decision.Allowed {
			setAuthorizationDecision(span, decision, "allowed")
			return decision, nil
		}
	}
	setAuthorizationDecision(span, decision, "denied")
	return decision, ErrForbidden
}

func setAuthorizationDecision(span trace.Span, decision authorization.Decision, result string) {
	if !span.IsRecording() {
		return
	}
	span.SetAttributes(
		attribute.String("authorization.decision", result),
		attribute.String("authorization.reason", decision.Reason),
		attribute.Int64("authorization.revision", decision.Revision),
	)
}

func setSecurityString(span trace.Span, key, value string) {
	if span.IsRecording() {
		span.SetAttributes(attribute.String(key, value))
	}
}

func setSecurityInt64(span trace.Span, key string, value int64) {
	if span.IsRecording() {
		span.SetAttributes(attribute.Int64(key, value))
	}
}

func setSecurityFailure(span trace.Span, key, description string) {
	if !span.IsRecording() {
		return
	}
	span.SetAttributes(attribute.String(key, "error"))
	span.SetStatus(codes.Error, description)
}

func validatePrincipal(principal authentication.Principal, now time.Time) error {
	if !principal.Authenticated {
		return ErrUnauthenticated
	}
	if err := principal.Validate(now); err != nil {
		return errors.Join(ErrUnauthenticated, err)
	}
	return nil
}

func (p Permission) request(principal authentication.Principal) authorization.Request {
	return authorization.Request{
		Principal: principal, Scope: p.Scope, Resource: p.Resource,
		ResourceID: p.ResourceID, Action: p.Action,
	}
}

func nilDependency(value any) bool {
	if value == nil {
		return true
	}
	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return reflected.IsNil()
	default:
		return false
	}
}
