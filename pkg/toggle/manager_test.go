package toggle_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/huynhanx03/go-common/pkg/toggle"
	"github.com/huynhanx03/go-common/pkg/toggle/core"
)

func TestManagerCompleteDefinitionLifecycle(t *testing.T) {
	store := &recordingStore{
		snapshot: toggle.Snapshot{Scope: managerScope, Revision: 3, Flags: []toggle.Flag{
			{Key: "z-last", Enabled: false},
			{Key: "checkout", Enabled: true},
		}},
		putRevision: 4,
		delRevision: 5,
	}
	manager, err := toggle.NewManager(store)
	if err != nil {
		t.Fatal(err)
	}

	listed, err := manager.List(context.Background(), managerScope)
	if err != nil {
		t.Fatal(err)
	}
	if listed.Revision != 3 || len(listed.Flags) != 2 || listed.Flags[0].Key != "checkout" || listed.Flags[1].Key != "z-last" {
		t.Fatalf("list=%+v", listed)
	}
	got, revision, err := manager.Get(context.Background(), managerScope, "checkout")
	if err != nil || revision != 3 || got.Key != "checkout" {
		t.Fatalf("get=%+v revision=%d err=%v", got, revision, err)
	}

	input := toggle.Flag{
		Key: "checkout", Description: "new checkout", Enabled: true,
		Rules: []toggle.Rule{{Rollout: 100, Constraints: []toggle.Constraint{{
			ContextName: "plan", Operator: "IN", Values: []string{"pro"},
		}}, Variants: []toggle.Variant{{Name: "v2", Weight: 1000, Payload: &toggle.Payload{Type: "json", Value: `{"version":2}`}}}}},
	}
	revision, err = manager.Put(context.Background(), managerScope, input, 3)
	if err != nil || revision != 4 {
		t.Fatalf("put revision=%d err=%v", revision, err)
	}
	if store.puts != 1 || store.putExpected != 3 || store.lastScope != managerScope {
		t.Fatalf("store put calls=%d expected=%d scope=%+v", store.puts, store.putExpected, store.lastScope)
	}
	saved := store.lastFlag
	if saved.Rules[0].GroupID != "checkout" || saved.Rules[0].Stickiness != "userId" {
		t.Fatalf("rule defaults not persisted: %+v", saved.Rules[0])
	}
	if saved.Rules[0].Constraints[0].Values[0] != "pro" || saved.Rules[0].Variants[0].Payload.Value != `{"version":2}` {
		t.Fatalf("put did not retain complete definition: %+v", saved)
	}
	input.Description = "mutated"
	input.Rules[0].Constraints[0].Values[0] = "mutated"
	input.Rules[0].Variants[0].Payload.Value = "mutated"
	if store.lastFlag.Description != "new checkout" || store.lastFlag.Rules[0].Constraints[0].Values[0] != "pro" || store.lastFlag.Rules[0].Variants[0].Payload.Value != `{"version":2}` {
		t.Fatalf("store received caller-owned memory: %+v", store.lastFlag)
	}

	revision, err = manager.Delete(context.Background(), managerScope, "checkout", 4)
	if err != nil || revision != 5 {
		t.Fatalf("delete revision=%d err=%v", revision, err)
	}
	if store.deletes != 1 || store.deleteExpected != 4 || store.lastKey != "checkout" {
		t.Fatalf("store delete calls=%d expected=%d key=%q", store.deletes, store.deleteExpected, store.lastKey)
	}
}

func TestManagerRejectsMissingStore(t *testing.T) {
	if _, err := toggle.NewManager(nil); !errors.Is(err, toggle.ErrInvalidConfig) {
		t.Fatalf("NewManager(nil) error=%v", err)
	}
	var typedNil *recordingStore
	if _, err := toggle.NewManager(typedNil); !errors.Is(err, toggle.ErrInvalidConfig) {
		t.Fatalf("NewManager(typed nil) error=%v", err)
	}
}

func TestManagerAcceptsValueStoreImplementations(t *testing.T) {
	manager, err := toggle.NewManager(valueStore{snapshot: toggle.Snapshot{
		Scope: managerScope, Revision: 1, Flags: []toggle.Flag{{Key: "checkout", Enabled: true}},
	}})
	if err != nil {
		t.Fatal(err)
	}

	snapshot, err := manager.List(context.Background(), managerScope)
	if err != nil || snapshot.Revision != 1 || len(snapshot.Flags) != 1 || !snapshot.Flags[0].Enabled {
		t.Fatalf("List() = (%+v, %v), want the stored value snapshot", snapshot, err)
	}
}

func TestManagerRejectsInvalidReadsBeforeStore(t *testing.T) {
	store := &recordingStore{snapshot: toggle.Snapshot{Scope: managerScope, Revision: 1}}
	manager, err := toggle.NewManager(store)
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	tests := []struct {
		name   string
		invoke func(*toggle.Manager) error
		want   error
	}{
		{
			name: "List rejects a nil context",
			invoke: func(manager *toggle.Manager) error {
				_, err := manager.List(nil, managerScope)
				return err
			},
			want: toggle.ErrInvalidContext,
		},
		{
			name: "List rejects an invalid scope",
			invoke: func(manager *toggle.Manager) error {
				_, err := manager.List(context.Background(), toggle.Scope{Namespace: "bad scope", Environment: "test"})
				return err
			},
			want: toggle.ErrInvalidConfig,
		},
		{
			name: "Get rejects a canceled context",
			invoke: func(manager *toggle.Manager) error {
				_, _, err := manager.Get(canceled, managerScope, "checkout")
				return err
			},
			want: context.Canceled,
		},
		{
			name: "Get rejects an invalid key",
			invoke: func(manager *toggle.Manager) error {
				_, _, err := manager.Get(context.Background(), managerScope, "bad key")
				return err
			},
			want: toggle.ErrInvalidDefinition,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := test.invoke(manager); !errors.Is(err, test.want) {
				t.Fatalf("operation error = %v, want it to wrap %v", err, test.want)
			}
		})
	}
	if store.loads != 0 {
		t.Fatalf("invalid reads reached Store.Load %d times, want 0", store.loads)
	}
}

func TestManagerRejectsInvalidDeletesBeforeStore(t *testing.T) {
	store := &recordingStore{}
	manager, err := toggle.NewManager(store)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name     string
		key      string
		revision int64
	}{
		{name: "invalid key", key: "bad key"},
		{name: "negative revision", key: "checkout", revision: -1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := manager.Delete(context.Background(), managerScope, test.key, test.revision); !errors.Is(err, toggle.ErrInvalidDefinition) {
				t.Fatalf("Delete() error = %v, want ErrInvalidDefinition", err)
			}
		})
	}
	if store.deletes != 0 {
		t.Fatalf("invalid deletes reached Store.Delete %d times, want 0", store.deletes)
	}
}

func TestNilManagerRejectsOperations(t *testing.T) {
	var manager *toggle.Manager
	tests := []struct {
		name   string
		invoke func(*toggle.Manager) error
	}{
		{
			name: "List",
			invoke: func(manager *toggle.Manager) error {
				_, err := manager.List(context.Background(), managerScope)
				return err
			},
		},
		{
			name: "Get",
			invoke: func(manager *toggle.Manager) error {
				_, _, err := manager.Get(context.Background(), managerScope, "checkout")
				return err
			},
		},
		{
			name: "Put",
			invoke: func(manager *toggle.Manager) error {
				_, err := manager.Put(context.Background(), managerScope, validManagerFlag("checkout"), 0)
				return err
			},
		},
		{
			name: "Delete",
			invoke: func(manager *toggle.Manager) error {
				_, err := manager.Delete(context.Background(), managerScope, "checkout", 0)
				return err
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := test.invoke(manager); !errors.Is(err, toggle.ErrInvalidConfig) {
				t.Fatalf("operation error = %v, want ErrInvalidConfig", err)
			}
		})
	}
}

func TestManagerRejectsInvalidWritesBeforeStore(t *testing.T) {
	tooManyRules := make([]toggle.Rule, core.MaxRulesPerFlag+1)
	for index := range tooManyRules {
		tooManyRules[index].Rollout = 100
	}
	tooManyValues := make([]string, core.MaxValuesPerConstraint+1)
	for index := range tooManyValues {
		tooManyValues[index] = "pro"
	}
	oversizedDefinition := make([]string, core.MaxDefinitionSize/core.MaxConstraintValueLength+1)
	for index := range oversizedDefinition {
		oversizedDefinition[index] = strings.Repeat("x", core.MaxConstraintValueLength)
	}
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	tests := []struct {
		name       string
		ctx        context.Context
		nilContext bool
		scope      toggle.Scope
		flag       toggle.Flag
		revision   int64
		wantErrors []error
	}{
		{name: "rollout below zero", scope: managerScope, flag: managerFlagWithRule(toggle.Rule{Rollout: -1}), wantErrors: []error{toggle.ErrInvalidDefinition}},
		{name: "rollout above maximum", scope: managerScope, flag: managerFlagWithRule(toggle.Rule{Rollout: 101}), wantErrors: []error{toggle.ErrInvalidDefinition}},
		{name: "variant weights below total", scope: managerScope, flag: managerFlagWithRule(toggle.Rule{Rollout: 100, Variants: managerVariants(500, 499)}), wantErrors: []error{toggle.ErrInvalidDefinition}},
		{name: "variant weights above total", scope: managerScope, flag: managerFlagWithRule(toggle.Rule{Rollout: 100, Variants: managerVariants(500, 501)}), wantErrors: []error{toggle.ErrInvalidDefinition}},
		{
			name:       "duplicate variant names",
			scope:      managerScope,
			flag:       managerFlagWithRule(toggle.Rule{Rollout: 100, Variants: []toggle.Variant{{Name: "same", Weight: 500}, {Name: "same", Weight: 500}}}),
			wantErrors: []error{toggle.ErrInvalidDefinition},
		},
		{
			name:       "invalid JSON payload",
			scope:      managerScope,
			flag:       managerFlagWithRule(toggle.Rule{Rollout: 100, Variants: []toggle.Variant{{Name: "v1", Weight: 1000, Payload: &toggle.Payload{Type: "json", Value: "{"}}}}),
			wantErrors: []error{toggle.ErrInvalidDefinition},
		},
		{name: "unsupported constraint operator", scope: managerScope, flag: managerFlagWithRule(toggle.Rule{Rollout: 100, Constraints: []toggle.Constraint{{ContextName: "plan", Operator: "REGEX", Value: "pro"}}}), wantErrors: []error{toggle.ErrInvalidDefinition}},
		{name: "list constraint has no operands", scope: managerScope, flag: managerFlagWithRule(toggle.Rule{Rollout: 100, Constraints: []toggle.Constraint{{ContextName: "plan", Operator: "IN"}}}), wantErrors: []error{toggle.ErrInvalidDefinition}},
		{name: "numeric constraint has no operand", scope: managerScope, flag: managerFlagWithRule(toggle.Rule{Rollout: 100, Constraints: []toggle.Constraint{{ContextName: "score", Operator: "NUM_EQ"}}}), wantErrors: []error{toggle.ErrInvalidDefinition}},
		{name: "numeric constraint is NaN", scope: managerScope, flag: managerFlagWithRule(toggle.Rule{Rollout: 100, Constraints: []toggle.Constraint{{ContextName: "score", Operator: "NUM_EQ", Value: "NaN"}}}), wantErrors: []error{toggle.ErrInvalidDefinition}},
		{name: "numeric constraint is infinite", scope: managerScope, flag: managerFlagWithRule(toggle.Rule{Rollout: 100, Constraints: []toggle.Constraint{{ContextName: "score", Operator: "NUM_GT", Value: "Inf"}}}), wantErrors: []error{toggle.ErrInvalidDefinition}},
		{name: "malformed flag identifier", scope: managerScope, flag: validManagerFlag("bad key"), wantErrors: []error{toggle.ErrInvalidDefinition}},
		{name: "flag identifier exceeds limit", scope: managerScope, flag: validManagerFlag(strings.Repeat("a", core.MaxIdentifierLength+1)), wantErrors: []error{toggle.ErrInvalidDefinition, toggle.ErrLimit}},
		{
			name:       "malformed constraint property",
			scope:      managerScope,
			flag:       managerFlagWithRule(toggle.Rule{Rollout: 100, Constraints: []toggle.Constraint{{ContextName: "bad name", Operator: "IN", Values: []string{"x"}}}}),
			wantErrors: []error{toggle.ErrInvalidDefinition},
		},
		{name: "rule count exceeds limit", scope: managerScope, flag: managerFlagWithRules(tooManyRules...), wantErrors: []error{toggle.ErrInvalidDefinition, toggle.ErrLimit}},
		{name: "constraint value count exceeds limit", scope: managerScope, flag: managerFlagWithRule(toggle.Rule{Rollout: 100, Constraints: []toggle.Constraint{{ContextName: "plan", Operator: "IN", Values: tooManyValues}}}), wantErrors: []error{toggle.ErrInvalidDefinition, toggle.ErrLimit}},
		{name: "encoded definition exceeds limit", scope: managerScope, flag: managerFlagWithRule(toggle.Rule{Rollout: 100, Constraints: []toggle.Constraint{{ContextName: "plan", Operator: "IN", Values: oversizedDefinition}}}), wantErrors: []error{toggle.ErrInvalidDefinition, toggle.ErrLimit}},
		{name: "invalid scope", scope: toggle.Scope{Namespace: "", Environment: "test"}, flag: validManagerFlag("checkout"), wantErrors: []error{toggle.ErrInvalidConfig}},
		{name: "negative revision", scope: managerScope, flag: validManagerFlag("checkout"), revision: -1, wantErrors: []error{toggle.ErrInvalidDefinition}},
		{name: "nil context", nilContext: true, scope: managerScope, flag: validManagerFlag("checkout"), wantErrors: []error{toggle.ErrInvalidContext}},
		{name: "canceled context", ctx: canceledCtx, scope: managerScope, flag: validManagerFlag("checkout"), wantErrors: []error{context.Canceled}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := &recordingStore{putRevision: 1}
			manager, err := toggle.NewManager(store)
			if err != nil {
				t.Fatal(err)
			}
			ctx := test.ctx
			if !test.nilContext && ctx == nil {
				ctx = context.Background()
			}
			_, err = manager.Put(ctx, test.scope, test.flag, test.revision)
			if err == nil {
				t.Fatal("Put succeeded with invalid input")
			}
			for _, want := range test.wantErrors {
				if !errors.Is(err, want) {
					t.Errorf("Put() error = %v, want it to wrap %v", err, want)
				}
			}
			if store.puts != 0 || store.deletes != 0 {
				t.Fatalf("invalid write reached Store: puts=%d deletes=%d", store.puts, store.deletes)
			}
		})
	}
}

func managerFlagWithRule(rule toggle.Rule) toggle.Flag {
	flag := validManagerFlag("checkout")
	flag.Rules = []toggle.Rule{rule}
	return flag
}

func managerFlagWithRules(rules ...toggle.Rule) toggle.Flag {
	flag := validManagerFlag("checkout")
	flag.Rules = rules
	return flag
}

func managerVariants(firstWeight, secondWeight int) []toggle.Variant {
	return []toggle.Variant{
		{Name: "first", Weight: firstWeight},
		{Name: "second", Weight: secondWeight},
	}
}

func TestManagerReturnsOwnedReadData(t *testing.T) {
	store := &recordingStore{snapshot: toggle.Snapshot{
		Scope:    managerScope,
		Revision: 7,
		Flags: []toggle.Flag{{
			Key:     "checkout",
			Enabled: true,
			Rules: []toggle.Rule{{
				Rollout:     100,
				Constraints: []toggle.Constraint{{ContextName: "plan", Operator: "IN", Values: []string{"pro"}}},
				Variants:    []toggle.Variant{{Name: "v1", Weight: 1000, Payload: &toggle.Payload{Type: "string", Value: "stable"}}},
			}},
		}},
	}}
	manager, err := toggle.NewManager(store)
	if err != nil {
		t.Fatal(err)
	}

	listed, err := manager.List(context.Background(), managerScope)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed.Flags) != 1 {
		t.Fatalf("List() returned %d flags, want 1", len(listed.Flags))
	}
	listed.Flags[0].Rules[0].Constraints[0].Values[0] = "changed list result"
	listed.Flags[0].Rules[0].Variants[0].Payload.Value = "changed list result"

	got, revision, err := manager.Get(context.Background(), managerScope, "checkout")
	if err != nil {
		t.Fatal(err)
	}
	if revision != 7 || got.Rules[0].Constraints[0].Values[0] != "pro" || got.Rules[0].Variants[0].Payload.Value != "stable" {
		t.Fatalf("Get() after mutating List() = (%+v, revision %d), want original values", got, revision)
	}
	got.Rules[0].Constraints[0].Values[0] = "changed get result"
	got.Rules[0].Variants[0].Payload.Value = "changed get result"

	got, _, err = manager.Get(context.Background(), managerScope, "checkout")
	if err != nil {
		t.Fatal(err)
	}
	if got.Rules[0].Constraints[0].Values[0] != "pro" || got.Rules[0].Variants[0].Payload.Value != "stable" {
		t.Fatalf("second Get() = %+v, want original values", got)
	}
}

func TestManagerGetMissingFlagReturnsObservedRevision(t *testing.T) {
	store := &recordingStore{snapshot: toggle.Snapshot{Scope: managerScope, Revision: 7}}
	manager, err := toggle.NewManager(store)
	if err != nil {
		t.Fatal(err)
	}

	flag, revision, err := manager.Get(context.Background(), managerScope, "missing")
	if !errors.Is(err, toggle.ErrNotFound) || revision != 7 || flag.Key != "" {
		t.Fatalf("Get(missing) = (%+v, revision %d, %v), want empty flag, revision 7, ErrNotFound", flag, revision, err)
	}
}

func TestManagerRejectsMalformedSourceSnapshots(t *testing.T) {
	tests := []struct {
		name     string
		snapshot toggle.Snapshot
	}{
		{
			name: "wrong scope",
			snapshot: toggle.Snapshot{
				Scope:    toggle.Scope{Namespace: "other", Environment: managerScope.Environment},
				Revision: 1,
			},
		},
		{
			name:     "revision zero with flags",
			snapshot: toggle.Snapshot{Scope: managerScope, Flags: []toggle.Flag{{Key: "checkout"}}},
		},
		{
			name: "duplicate keys",
			snapshot: toggle.Snapshot{
				Scope: managerScope, Revision: 1,
				Flags: []toggle.Flag{{Key: "checkout"}, {Key: "checkout"}},
			},
		},
		{
			name:     "negative revision",
			snapshot: toggle.Snapshot{Scope: managerScope, Revision: -1},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			manager, err := toggle.NewManager(&recordingStore{snapshot: test.snapshot})
			if err != nil {
				t.Fatal(err)
			}

			got, err := manager.List(context.Background(), managerScope)
			if !errors.Is(err, toggle.ErrSource) || !errors.Is(err, toggle.ErrInvalidDefinition) || len(got.Flags) != 0 {
				t.Fatalf("List() = (%+v, %v), want an empty snapshot and wrapped source validation error", got, err)
			}
		})
	}
}

func TestManagerListPreservesStoreReadError(t *testing.T) {
	storeErr := errors.New("database unavailable")
	manager, err := toggle.NewManager(&recordingStore{loadErr: storeErr})
	if err != nil {
		t.Fatal(err)
	}

	got, err := manager.List(context.Background(), managerScope)
	if !errors.Is(err, toggle.ErrSource) || !errors.Is(err, storeErr) || got.Revision != 0 || len(got.Flags) != 0 {
		t.Fatalf("List() = (%+v, %v), want empty snapshot and wrapped source cause", got, err)
	}
}

func TestManagerGetPreservesStoreReadError(t *testing.T) {
	storeErr := errors.New("database unavailable")
	manager, err := toggle.NewManager(&recordingStore{loadErr: storeErr})
	if err != nil {
		t.Fatal(err)
	}

	flag, revision, err := manager.Get(context.Background(), managerScope, "checkout")
	if !errors.Is(err, toggle.ErrSource) || !errors.Is(err, storeErr) || revision != 0 || flag.Key != "" {
		t.Fatalf("Get() = (%+v, revision %d, %v), want empty result and wrapped source cause", flag, revision, err)
	}
}

func TestManagerWriteConflictsDoNotReturnRevision(t *testing.T) {
	manager, err := toggle.NewManager(&recordingStore{
		putErr: toggle.ErrConflict,
		delErr: toggle.ErrConflict,
	})
	if err != nil {
		t.Fatal(err)
	}

	if revision, err := manager.Put(context.Background(), managerScope, validManagerFlag("checkout"), 1); revision != 0 || !errors.Is(err, toggle.ErrConflict) {
		t.Errorf("Put() = (revision %d, %v), want revision 0 and ErrConflict", revision, err)
	}
	if revision, err := manager.Delete(context.Background(), managerScope, "checkout", 1); revision != 0 || !errors.Is(err, toggle.ErrConflict) {
		t.Errorf("Delete() = (revision %d, %v), want revision 0 and ErrConflict", revision, err)
	}
}

func TestManagerWriteErrorPreservesCauseWithoutExposingDetails(t *testing.T) {
	cause := errors.New("sensitive database detail")
	tests := []struct {
		name      string
		putErr    error
		deleteErr error
		invoke    func(*toggle.Manager) (int64, error)
	}{
		{
			name:   "Put",
			putErr: cause,
			invoke: func(manager *toggle.Manager) (int64, error) {
				return manager.Put(context.Background(), managerScope, validManagerFlag("checkout"), 1)
			},
		},
		{
			name:      "Delete",
			deleteErr: cause,
			invoke: func(manager *toggle.Manager) (int64, error) {
				return manager.Delete(context.Background(), managerScope, "checkout", 1)
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			manager, err := toggle.NewManager(&recordingStore{putErr: test.putErr, delErr: test.deleteErr})
			if err != nil {
				t.Fatal(err)
			}

			revision, err := test.invoke(manager)
			if revision != 0 || !errors.Is(err, cause) {
				t.Fatalf("write = (revision %d, %v), want revision 0 and preserved cause", revision, err)
			}
			if strings.Contains(err.Error(), cause.Error()) {
				t.Fatalf("outer write error exposed storage details: %v", err)
			}
		})
	}
}

func TestManagerPreservesRuleOrderAndExactByteBoundaries(t *testing.T) {
	boundaryScope := toggle.Scope{Namespace: strings.Repeat("n", 100), Environment: strings.Repeat("e", 100)}
	wideName := strings.Repeat("p", 1024)
	wideValue := strings.Repeat("é", 512)
	boundaryFlag := toggle.Flag{
		Key: strings.Repeat("k", 100), Description: strings.Repeat("d", 4096), Enabled: true,
		Rules: []toggle.Rule{
			{Rollout: 100, GroupID: strings.Repeat("g", 100), Stickiness: wideName, Constraints: []toggle.Constraint{{ContextName: wideName, Operator: "IN", Values: []string{wideValue}}}, Variants: []toggle.Variant{{Name: "v1", Weight: 1000, Payload: &toggle.Payload{Type: "string", Value: wideValue}}}},
			{Rollout: 25, GroupID: "second"},
		},
	}
	store := &recordingStore{putRevision: 1, snapshot: toggle.Snapshot{Scope: boundaryScope, Revision: 1, Flags: []toggle.Flag{{Key: "z-last"}, boundaryFlag}}}
	manager, err := toggle.NewManager(store)
	if err != nil {
		t.Fatal(err)
	}
	if revision, err := manager.Put(context.Background(), boundaryScope, boundaryFlag, 0); err != nil || revision != 1 {
		t.Fatalf("exact-byte-limit Put revision=%d err=%v", revision, err)
	}
	saved := store.lastFlag
	if saved.Key != strings.Repeat("k", 100) || saved.Description != strings.Repeat("d", 4096) || saved.Rules[0].Stickiness != wideName || saved.Rules[0].Constraints[0].Values[0] != wideValue {
		t.Fatalf("valid boundary definition changed: %+v", saved)
	}
	listed, err := manager.List(context.Background(), boundaryScope)
	if err != nil {
		t.Fatal(err)
	}
	if listed.Flags[0].Key != strings.Repeat("k", 100) || listed.Flags[1].Key != "z-last" {
		t.Fatalf("flags not sorted: %+v", listed.Flags)
	}
	if len(listed.Flags[0].Rules) != 2 || listed.Flags[0].Rules[0].GroupID != strings.Repeat("g", 100) || listed.Flags[0].Rules[1].GroupID != "second" {
		t.Fatalf("rule order changed: %+v", listed.Flags[0].Rules)
	}
	if len(listed.Flags[0].Rules[0].Constraints[0].Values[0]) != 1024 || len(listed.Flags[0].Rules[0].Variants[0].Payload.Value) != 1024 {
		t.Fatal("multibyte operands were not measured in bytes")
	}
}
