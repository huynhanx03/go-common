package unleash_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/huynhanx03/go-common/pkg/settings"
	"github.com/huynhanx03/go-common/pkg/toggle"
	"github.com/huynhanx03/go-common/pkg/toggle/core"
)

func TestClientTargetingUsesAllMatchingRules(t *testing.T) {
	flags := []toggle.Flag{{
		Key:     "targeting",
		Enabled: true,
		Rules: []toggle.Rule{
			{
				Rollout: 100,
				Constraints: []toggle.Constraint{
					{ContextName: "channel", Operator: "IN", Values: []string{"beta"}},
					{ContextName: "age", Operator: "NUM_GTE", Value: "18"},
				},
			},
			{
				Rollout: 100,
				Constraints: []toggle.Constraint{
					{ContextName: "region", Operator: "IN", Values: []string{"us"}},
				},
			},
		},
	}}
	client := newEvaluationClient(t, flags, nil)

	checkEvaluation(t, client, "targeting", evaluationForSampleUser(map[string]string{"channel": "beta", "age": "21", "region": "eu"}), true)
	checkEvaluation(t, client, "targeting", evaluationForSampleUser(map[string]string{"channel": "beta", "age": "17", "region": "eu"}), false)
	checkEvaluation(t, client, "targeting", evaluationForSampleUser(map[string]string{"channel": "stable", "age": "17", "region": "us"}), true)
	checkEvaluation(t, client, "targeting", evaluationForSampleUser(map[string]string{"channel": "stable", "age": "17", "region": "eu"}), false)
}

func TestClientEvaluatesStringAndNumericOperators(t *testing.T) {
	flags := []toggle.Flag{
		operatorFlag("op-in", toggle.Constraint{ContextName: "value", Operator: "IN", Values: []string{"match"}}),
		operatorFlag("op-not-in", toggle.Constraint{ContextName: "value", Operator: "NOT_IN", Values: []string{"match"}}),
		operatorFlag("op-contains", toggle.Constraint{ContextName: "value", Operator: "STR_CONTAINS", Values: []string{"match"}}),
		operatorFlag("op-starts", toggle.Constraint{ContextName: "value", Operator: "STR_STARTS_WITH", Values: []string{"match"}}),
		operatorFlag("op-ends", toggle.Constraint{ContextName: "value", Operator: "STR_ENDS_WITH", Values: []string{"match"}}),
		operatorFlag("op-eq", toggle.Constraint{ContextName: "value", Operator: "NUM_EQ", Value: "5"}),
		operatorFlag("op-lt", toggle.Constraint{ContextName: "value", Operator: "NUM_LT", Value: "5"}),
		operatorFlag("op-lte", toggle.Constraint{ContextName: "value", Operator: "NUM_LTE", Value: "5"}),
		operatorFlag("op-gt", toggle.Constraint{ContextName: "value", Operator: "NUM_GT", Value: "5"}),
		operatorFlag("op-gte", toggle.Constraint{ContextName: "value", Operator: "NUM_GTE", Value: "5"}),
	}
	client := newEvaluationClient(t, flags, nil)

	tests := []struct {
		name        string
		key         string
		match       string
		nonmatching string
	}{
		{name: "membership", key: "op-in", match: "match", nonmatching: "other"},
		{name: "non-membership", key: "op-not-in", match: "other", nonmatching: "match"},
		{name: "contains", key: "op-contains", match: "prefix-match-suffix", nonmatching: "prefix-other-suffix"},
		{name: "prefix", key: "op-starts", match: "match-suffix", nonmatching: "prefix-match"},
		{name: "suffix", key: "op-ends", match: "prefix-match", nonmatching: "match-suffix"},
		{name: "numeric equality", key: "op-eq", match: "5", nonmatching: "4"},
		{name: "less than", key: "op-lt", match: "4", nonmatching: "5"},
		{name: "less than or equal", key: "op-lte", match: "5", nonmatching: "6"},
		{name: "greater than", key: "op-gt", match: "6", nonmatching: "5"},
		{name: "greater than or equal", key: "op-gte", match: "5", nonmatching: "4"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			checkEvaluation(t, client, test.key, evaluationForSampleUser(map[string]string{"value": test.match}), true)
			checkEvaluation(t, client, test.key, evaluationForSampleUser(map[string]string{"value": test.nonmatching}), false)
		})
	}
}

func TestClientEvaluatesCaseInsensitiveAndInvertedConstraints(t *testing.T) {
	flags := []toggle.Flag{
		operatorFlag("case-insensitive", toggle.Constraint{ContextName: "value", Operator: "STR_CONTAINS", Values: []string{"beta"}, CaseInsensitive: true}),
		operatorFlag("inverted", toggle.Constraint{ContextName: "value", Operator: "IN", Values: []string{"allowed"}, Inverted: true}),
	}
	client := newEvaluationClient(t, flags, nil)

	checkEvaluation(t, client, "case-insensitive", evaluationForSampleUser(map[string]string{"value": "ALPHA-BETA"}), true)
	checkEvaluation(t, client, "inverted", evaluationForSampleUser(map[string]string{"value": "denied"}), true)
	checkEvaluation(t, client, "inverted", evaluationForSampleUser(map[string]string{"value": "allowed"}), false)
}

func TestClientRolloutBoundariesAndMonotonicity(t *testing.T) {
	flags := []toggle.Flag{
		rolloutFlag("zero", 0, "boundary-cohort", "userId"),
		rolloutFlag("all", 100, "boundary-cohort", "userId"),
		rolloutFlag("rollout-25", 25, "monotonic-cohort", "userId"),
		rolloutFlag("rollout-75", 75, "monotonic-cohort", "userId"),
	}
	client := newEvaluationClient(t, flags, nil)
	identity := toggle.EvaluationContext{UserID: "user-1"}
	checkEvaluation(t, client, "zero", identity, false)
	checkEvaluation(t, client, "all", identity, true)

	if enabled, err := client.IsEnabled(context.Background(), "all", toggle.EvaluationContext{}, false); err != nil || enabled {
		t.Fatalf("rollout without stickiness identity = %v, %v; want disabled", enabled, err)
	}

	for i := 0; i < 300; i++ {
		user := fmt.Sprintf("user-%d", i)
		identity := toggle.EvaluationContext{UserID: user}
		quarter, err := client.IsEnabled(context.Background(), "rollout-25", identity, false)
		if err != nil {
			t.Fatalf("25%% rollout for %q: %v", user, err)
		}
		quarterAgain, err := client.IsEnabled(context.Background(), "rollout-25", identity, false)
		if err != nil || quarterAgain != quarter {
			t.Fatalf("25%% rollout changed for %q: %v, %v", user, quarterAgain, err)
		}
		threeQuarters, err := client.IsEnabled(context.Background(), "rollout-75", identity, false)
		if err != nil || (quarter && !threeQuarters) {
			t.Fatalf("75%% rollout excluded 25%% member %q: %v, %v", user, threeQuarters, err)
		}
	}
}

func TestClientRolloutUsesConfiguredStickiness(t *testing.T) {
	flags := []toggle.Flag{
		rolloutFlag("user-sticky", 50, "user-cohort", "userId"),
		rolloutFlag("session-sticky", 50, "session-cohort", "sessionId"),
		rolloutFlag("property-sticky", 50, "property-cohort", "tenantKey"),
	}
	client := newEvaluationClient(t, flags, nil)

	assertSameDecision(t, client, "user-sticky", toggle.EvaluationContext{UserID: "same-user", SessionID: "session-a"}, toggle.EvaluationContext{UserID: "same-user", SessionID: "session-b"})
	assertSameDecision(t, client, "session-sticky", toggle.EvaluationContext{UserID: "user-a", SessionID: "same-session"}, toggle.EvaluationContext{UserID: "user-b", SessionID: "same-session"})
	assertSameDecision(t, client, "property-sticky", toggle.EvaluationContext{UserID: "user-a", Properties: map[string]string{"tenantKey": "tenant-a"}}, toggle.EvaluationContext{UserID: "user-b", Properties: map[string]string{"tenantKey": "tenant-a"}})
}

func TestClientUsesFirstMatchingVariantRule(t *testing.T) {
	flag := toggle.Flag{
		Key:     "ordered-variants",
		Enabled: true,
		Rules: []toggle.Rule{
			{
				Rollout: 100, GroupID: "first-rule", Stickiness: "userId",
				Constraints: []toggle.Constraint{{ContextName: "team", Operator: "IN", Values: []string{"blue"}}},
				Variants:    []toggle.Variant{{Name: "first", Weight: 1000, Payload: &toggle.Payload{Type: "string", Value: "first-payload"}}},
			},
			{
				Rollout: 100, GroupID: "second-rule", Stickiness: "userId",
				Constraints: []toggle.Constraint{{ContextName: "region", Operator: "IN", Values: []string{"west"}}},
				Variants:    []toggle.Variant{{Name: "second", Weight: 1000, Payload: &toggle.Payload{Type: "string", Value: "second-payload"}}},
			},
		},
	}
	client := newEvaluationClient(t, []toggle.Flag{flag}, nil)

	got, err := client.GetVariant(context.Background(), "ordered-variants", toggle.EvaluationContext{
		UserID: "user-1", Properties: map[string]string{"team": "blue", "region": "west"},
	})
	if err != nil {
		t.Fatalf("GetVariant() error = %v", err)
	}
	if !got.Enabled || got.Name != "first" || got.Payload == nil || got.Payload.Value != "first-payload" {
		t.Fatalf("GetVariant() = %+v, want first matching rule's variant", got)
	}
}

func TestClientWeightedVariantsMatchPayloadsAndRemainIsolated(t *testing.T) {
	flag := toggle.Flag{
		Key:     "weighted",
		Enabled: true,
		Rules: []toggle.Rule{{
			Rollout: 100, GroupID: "weighted-cohort", Stickiness: "userId",
			Variants: []toggle.Variant{
				{Name: "control", Weight: 500, Payload: &toggle.Payload{Type: "json", Value: `{"arm":"control"}`}},
				{Name: "treatment", Weight: 500, Payload: &toggle.Payload{Type: "json", Value: `{"arm":"treatment"}`}},
			},
		}},
	}
	client := newEvaluationClient(t, []toggle.Flag{flag}, nil)
	seen := map[string]bool{}
	var stableName string

	for i := 0; i < 300; i++ {
		user := fmt.Sprintf("variant-user-%d", i)
		identity := toggle.EvaluationContext{UserID: user}
		variant, err := client.GetVariant(context.Background(), "weighted", identity)
		if err != nil || !variant.Enabled || (variant.Name != "control" && variant.Name != "treatment") || variant.Payload == nil {
			t.Fatalf("GetVariant(%q) = %+v, %v", user, variant, err)
		}
		wantPayload := fmt.Sprintf(`{"arm":%q}`, variant.Name)
		if variant.Payload.Value != wantPayload {
			t.Fatalf("payload for %q = %q, want %q", variant.Name, variant.Payload.Value, wantPayload)
		}
		seen[variant.Name] = true
		if user == "variant-user-17" {
			stableName = variant.Name
			variant.Payload.Value = "mutated"
			again, err := client.GetVariant(context.Background(), "weighted", identity)
			if err != nil || again.Name != stableName || again.Payload == nil || again.Payload.Value == "mutated" {
				t.Fatalf("variant result shares caller-owned payload: %+v, %v", again, err)
			}
		}
	}
	if !seen["control"] || !seen["treatment"] {
		t.Fatalf("weighted cohort did not exercise both variants: %v", seen)
	}
}

func TestClientRejectsInvalidEvaluationContexts(t *testing.T) {
	client := newEvaluationClient(t, []toggle.Flag{{Key: "checkout", Enabled: true}}, nil)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	tooManyProperties := make(map[string]string, core.MaxEvaluationProperties+1)
	for i := 0; i <= core.MaxEvaluationProperties; i++ {
		tooManyProperties[fmt.Sprintf("property-%d", i)] = "value"
	}
	largeValue := strings.Repeat("x", core.MaxContextValueLength+1)
	cases := []struct {
		name       string
		ctx        context.Context
		key        string
		evaluation toggle.EvaluationContext
		want       error
	}{
		{name: "nil context", ctx: nil, key: "checkout", want: toggle.ErrInvalidContext},
		{name: "canceled context", ctx: canceled, key: "checkout", want: context.Canceled},
		{name: "invalid flag key", ctx: context.Background(), key: "bad key", want: toggle.ErrInvalidContext},
		{name: "long user ID", ctx: context.Background(), key: "checkout", evaluation: toggle.EvaluationContext{UserID: largeValue}, want: toggle.ErrLimit},
		{name: "long session ID", ctx: context.Background(), key: "checkout", evaluation: toggle.EvaluationContext{SessionID: largeValue}, want: toggle.ErrLimit},
		{name: "long remote address", ctx: context.Background(), key: "checkout", evaluation: toggle.EvaluationContext{RemoteAddress: largeValue}, want: toggle.ErrLimit},
		{name: "too many properties", ctx: context.Background(), key: "checkout", evaluation: toggle.EvaluationContext{Properties: tooManyProperties}, want: toggle.ErrLimit},
		{name: "invalid property name", ctx: context.Background(), key: "checkout", evaluation: toggle.EvaluationContext{Properties: map[string]string{"bad name": "value"}}, want: toggle.ErrInvalidContext},
		{name: "reserved property name", ctx: context.Background(), key: "checkout", evaluation: toggle.EvaluationContext{Properties: map[string]string{"userId": "other"}}, want: toggle.ErrInvalidContext},
		{name: "long property value", ctx: context.Background(), key: "checkout", evaluation: toggle.EvaluationContext{Properties: map[string]string{"tenant": largeValue}}, want: toggle.ErrLimit},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			enabled, err := client.IsEnabled(test.ctx, test.key, test.evaluation, true)
			if !enabled || !errors.Is(err, test.want) {
				t.Fatalf("IsEnabled() = (%v, %v), want fallback true and %v", enabled, err, test.want)
			}
			variant, err := client.GetVariant(test.ctx, test.key, test.evaluation)
			if variant.Name != "disabled" || !errors.Is(err, test.want) {
				t.Fatalf("GetVariant() = (%+v, %v), want disabled and %v", variant, err, test.want)
			}
		})
	}
}

func TestClientGetVariantFailsClosedAfterShutdown(t *testing.T) {
	client := newEvaluationClient(t, []toggle.Flag{{Key: "checkout", Enabled: true}}, nil)
	if err := client.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown() error = %v", err)
	}

	variant, err := client.GetVariant(context.Background(), "checkout", toggle.EvaluationContext{})
	if variant.Name != "disabled" || !errors.Is(err, toggle.ErrClosed) {
		t.Fatalf("GetVariant() after Shutdown() = (%+v, %v), want disabled and closed", variant, err)
	}
}

func operatorFlag(key string, constraint toggle.Constraint) toggle.Flag {
	return toggle.Flag{Key: key, Enabled: true, Rules: []toggle.Rule{{Rollout: 100, Constraints: []toggle.Constraint{constraint}}}}
}

func rolloutFlag(key string, rollout int, group, stickiness string) toggle.Flag {
	return toggle.Flag{Key: key, Enabled: true, Rules: []toggle.Rule{{Rollout: rollout, GroupID: group, Stickiness: stickiness}}}
}

func newEvaluationClient(t *testing.T, flags []toggle.Flag, onError func(error)) toggle.Client {
	t.Helper()
	snapshot := toggle.Snapshot{Scope: testScope, Revision: 1, Flags: flags}
	client, err := toggle.New(context.Background(), settings.Toggle{
		Namespace: testScope.Namespace, Environment: settings.Env(testScope.Environment), AppName: "evaluation-test",
		RefreshIntervalSeconds: int(time.Hour.Seconds()), SourceTimeoutSeconds: 1,
	}, sourceFunc(func(context.Context, toggle.Scope) (toggle.Snapshot, error) { return snapshot, nil }), toggle.WithOnError(onError))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := client.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	})
	return client
}

func checkEvaluation(t *testing.T, client toggle.Client, key string, evaluation toggle.EvaluationContext, want bool) {
	t.Helper()
	got, err := client.IsEnabled(context.Background(), key, evaluation, false)
	if err != nil || got != want {
		t.Fatalf("IsEnabled(%s)=%v err=%v want=%v context=%+v", key, got, err, want, evaluation)
	}
}

func evaluationForSampleUser(properties map[string]string) toggle.EvaluationContext {
	return toggle.EvaluationContext{UserID: "evaluation-user", Properties: properties}
}

func assertSameDecision(t *testing.T, client toggle.Client, key string, left, right toggle.EvaluationContext) {
	t.Helper()
	a, err := client.IsEnabled(context.Background(), key, left, false)
	if err != nil {
		t.Fatal(err)
	}
	b, err := client.IsEnabled(context.Background(), key, right, false)
	if err != nil || a != b {
		t.Fatalf("stickiness %q differs for equivalent identity: %v vs %v (%v)", key, a, b, err)
	}
}
