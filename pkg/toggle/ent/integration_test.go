//go:build integration

package ent_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	"github.com/huynhanx03/go-common/pkg/toggle"
	toggleent "github.com/huynhanx03/go-common/pkg/toggle/ent"
)

func TestPostgresManagerLifecycleAndScopeIsolation(t *testing.T) {
	db, driver, _, manager := newPostgres(t)
	ctx := context.Background()

	empty, err := manager.List(ctx, postgresScope)
	if err != nil {
		t.Fatalf("List initial scope: %v", err)
	}
	if empty.Revision != 0 || len(empty.Flags) != 0 {
		t.Fatalf("initial snapshot = %+v; want revision 0 with no flags", empty)
	}
	revision, err := manager.Put(ctx, postgresScope, integrationFlag("checkout", true), 0)
	if err != nil {
		t.Fatalf("first Put: %v", err)
	}
	if revision != 1 {
		t.Fatalf("first Put revision = %d; want 1", revision)
	}
	createdAt := readCreatedAt(t, db, "billing", "test", "checkout")
	revision, err = manager.Put(ctx, postgresScope, toggle.Flag{Key: "checkout", Description: "updated", Enabled: false}, 1)
	if err != nil {
		t.Fatalf("update Put: %v", err)
	}
	if revision != 2 {
		t.Fatalf("update revision = %d; want 2", revision)
	}
	if updated := readCreatedAt(t, db, "billing", "test", "checkout"); !updated.Equal(createdAt) {
		t.Fatalf("updated created_at = %s, original = %s", updated, createdAt)
	}
	otherScope := toggle.Scope{Namespace: "billing", Environment: "production"}
	otherRevision, err := manager.Put(ctx, otherScope, integrationFlag("checkout", true), 0)
	if err != nil {
		t.Fatalf("Put other scope: %v", err)
	}
	if otherRevision != 1 {
		t.Fatalf("other-scope revision = %d; want 1", otherRevision)
	}
	snapshot, err := manager.List(ctx, postgresScope)
	if err != nil {
		t.Fatalf("List updated scope: %v", err)
	}
	if snapshot.Revision != 2 || len(snapshot.Flags) != 1 || snapshot.Flags[0].Enabled {
		t.Fatalf("updated snapshot = %+v; want revision 2 with the disabled checkout flag", snapshot)
	}
	if _, err := manager.Delete(ctx, postgresScope, "missing", 2); !errors.Is(err, toggle.ErrNotFound) {
		t.Fatalf("Delete missing flag error = %v; want ErrNotFound", err)
	}
	snapshot, err = manager.List(ctx, postgresScope)
	if err != nil {
		t.Fatalf("List scope after missing Delete: %v", err)
	}
	if snapshot.Revision != 2 || len(snapshot.Flags) != 1 {
		t.Fatalf("missing Delete changed snapshot = %+v; want revision 2 with one flag", snapshot)
	}
	revision, err = manager.Delete(ctx, postgresScope, "checkout", 2)
	if err != nil {
		t.Fatalf("Delete checkout: %v", err)
	}
	if revision != 3 {
		t.Fatalf("Delete revision = %d; want 3", revision)
	}

	reopenedStore, err := toggleent.NewStore(driver)
	if err != nil {
		t.Fatalf("reopen toggle store: %v", err)
	}
	reopened, err := toggle.NewManager(reopenedStore)
	if err != nil {
		t.Fatalf("reopen toggle manager: %v", err)
	}
	persisted, err := reopened.List(ctx, postgresScope)
	if err != nil {
		t.Fatalf("List reopened scope: %v", err)
	}
	if persisted.Revision != 3 || len(persisted.Flags) != 0 {
		t.Fatalf("reopened snapshot = %+v; want revision 3 with no flags", persisted)
	}
}

func TestPostgresClientLoadsAndRefreshesDefinitions(t *testing.T) {
	_, _, store, manager := newPostgres(t)
	ctx := context.Background()
	if _, err := manager.Put(ctx, postgresScope, targetedFlag("user-1"), 0); err != nil {
		t.Fatalf("store initial targeted definition: %v", err)
	}
	client := newEntClient(t, store, 25*time.Millisecond)
	targetEnabled, err := client.IsEnabled(ctx, "checkout-v2", toggle.EvaluationContext{UserID: "user-1"}, false)
	if err != nil {
		t.Fatalf("evaluate target user: %v", err)
	}
	if !targetEnabled {
		t.Fatal("target user was not enabled")
	}
	nonTargetEnabled, err := client.IsEnabled(ctx, "checkout-v2", toggle.EvaluationContext{UserID: "user-2"}, false)
	if err != nil {
		t.Fatalf("evaluate non-target user: %v", err)
	}
	if nonTargetEnabled {
		t.Fatal("non-target user was enabled")
	}
	variant, err := client.GetVariant(ctx, "checkout-v2", toggle.EvaluationContext{UserID: "user-1"})
	if err != nil {
		t.Fatalf("get target user's variant: %v", err)
	}
	if !variant.Enabled || variant.Name != "new-checkout" || variant.Payload == nil || variant.Payload.Value != `{"version":2}` {
		t.Fatalf("target variant = %+v; want enabled new-checkout with the configured JSON payload", variant)
	}
	if _, err := manager.Put(ctx, postgresScope, targetedFlag("user-2"), 1); err != nil {
		t.Fatalf("update targeted definition: %v", err)
	}
	waitEnabled(t, client, "checkout-v2", "user-1", false)
	waitEnabled(t, client, "checkout-v2", "user-2", true)

	newClient := newEntClient(t, store, time.Hour)
	reopenedEnabled, err := newClient.IsEnabled(ctx, "checkout-v2", toggle.EvaluationContext{UserID: "user-2"}, false)
	if err != nil {
		t.Fatalf("evaluate with reopened client: %v", err)
	}
	if !reopenedEnabled {
		t.Fatal("reopened client did not load the stored definition")
	}
}

func TestPostgresConcurrentRevisionClaims(t *testing.T) {
	_, _, _, manager := newPostgres(t)
	ctx := context.Background()
	var successes, conflicts int
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, key := range []string{"first-a", "first-b"} {
		wg.Add(1)
		go func(key string) {
			defer wg.Done()
			_, err := manager.Put(ctx, postgresScope, integrationFlag(key, true), 0)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				successes++
			case errors.Is(err, toggle.ErrConflict):
				conflicts++
			default:
				t.Errorf("concurrent first Put: %v", err)
			}
		}(key)
	}
	wg.Wait()
	if successes != 1 || conflicts != 1 {
		t.Fatalf("first write successes=%d conflicts=%d", successes, conflicts)
	}
	snapshot, err := manager.List(ctx, postgresScope)
	if err != nil {
		t.Fatalf("List after first-write race: %v", err)
	}
	if snapshot.Revision != 1 || len(snapshot.Flags) != 1 {
		t.Fatalf("first-write snapshot = %+v; want revision 1 with one flag", snapshot)
	}

	successes, conflicts = 0, 0
	for _, key := range []string{"second-a", "second-b"} {
		wg.Add(1)
		go func(key string) {
			defer wg.Done()
			_, err := manager.Put(ctx, postgresScope, integrationFlag(key, true), 1)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				successes++
			case errors.Is(err, toggle.ErrConflict):
				conflicts++
			default:
				t.Errorf("concurrent revision Put: %v", err)
			}
		}(key)
	}
	wg.Wait()
	if successes != 1 || conflicts != 1 {
		t.Fatalf("positive-revision writes successes=%d conflicts=%d", successes, conflicts)
	}
	snapshot, err = manager.List(ctx, postgresScope)
	if err != nil {
		t.Fatalf("List after positive-revision race: %v", err)
	}
	if snapshot.Revision != 2 || len(snapshot.Flags) != 2 {
		t.Fatalf("positive-revision snapshot = %+v; want revision 2 with two flags", snapshot)
	}
}

func TestPostgresFailedWriteRollsBackRevisionAndData(t *testing.T) {
	db, _, _, manager := newPostgres(t)
	ctx := context.Background()
	if _, err := manager.Put(ctx, postgresScope, integrationFlag("existing", true), 0); err != nil {
		t.Fatalf("store existing flag: %v", err)
	}
	if _, err := db.ExecContext(ctx, `ALTER TABLE toggle_flags ADD CONSTRAINT reject_toggle_key CHECK (key <> 'reject-write')`); err != nil {
		t.Fatalf("install rejecting database constraint: %v", err)
	}
	if _, err := manager.Put(ctx, postgresScope, integrationFlag("reject-write", true), 1); err == nil {
		t.Fatal("Put with a rejected database row unexpectedly succeeded")
	}
	snapshot, err := manager.List(ctx, postgresScope)
	if err != nil {
		t.Fatalf("List after rejected Put: %v", err)
	}
	if snapshot.Revision != 1 || len(snapshot.Flags) != 1 || snapshot.Flags[0].Key != "existing" {
		t.Fatalf("after rejected Put snapshot = %+v; want revision 1 with only the existing flag", snapshot)
	}
}

func TestPostgresSnapshotRevisionMatchesFlagDataDuringWrites(t *testing.T) {
	_, _, _, manager := newPostgres(t)
	ctx := context.Background()
	if _, err := manager.Put(ctx, postgresScope, integrationFlag("parity", true), 0); err != nil {
		t.Fatalf("store initial parity flag: %v", err)
	}
	stop := make(chan struct{})
	readErr := make(chan error, 1)
	var readers sync.WaitGroup
	readers.Add(1)
	go func() {
		defer readers.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			snapshot, err := manager.List(ctx, postgresScope)
			if err != nil {
				select {
				case readErr <- err:
				default:
				}
				return
			}
			if len(snapshot.Flags) != 1 || snapshot.Flags[0].Enabled != (snapshot.Revision%2 == 1) {
				select {
				case readErr <- fmt.Errorf("inconsistent snapshot: %+v", snapshot):
				default:
				}
				return
			}
		}
	}()
	revision := int64(1)
	for i := 0; i < 100; i++ {
		revision++
		if _, err := manager.Put(ctx, postgresScope, integrationFlag("parity", revision%2 == 1), revision-1); err != nil {
			close(stop)
			readers.Wait()
			t.Fatalf("write revision %d: %v", revision, err)
		}
	}
	close(stop)
	readers.Wait()
	select {
	case err := <-readErr:
		t.Fatal(err)
	default:
	}
}

func TestPostgresStoreAdmission(t *testing.T) {
	db, _, store, manager := newPostgres(t)
	ctx := context.Background()
	if _, err := store.Put(ctx, postgresScope, toggle.Flag{Key: "bad key"}, 0); !errors.Is(err, toggle.ErrInvalidDefinition) {
		t.Fatalf("direct invalid Put error = %v; want ErrInvalidDefinition", err)
	}
	if _, err := store.Put(ctx, toggle.Scope{Namespace: "bad namespace", Environment: "test"}, integrationFlag("ok", true), 0); !errors.Is(err, toggle.ErrInvalidConfig) {
		t.Fatalf("direct invalid scope error = %v; want ErrInvalidConfig", err)
	}
	if _, err := store.Put(ctx, postgresScope, integrationFlag("ok", true), -1); !errors.Is(err, toggle.ErrInvalidDefinition) {
		t.Fatalf("negative revision error = %v; want ErrInvalidDefinition", err)
	}
	if _, err := store.Put(ctx, postgresScope, integrationFlag("ok", true), math.MaxInt64); !errors.Is(err, toggle.ErrInvalidDefinition) {
		t.Fatalf("exhausted revision error = %v; want ErrInvalidDefinition", err)
	}
	if _, err := store.Put(nil, postgresScope, integrationFlag("ok", true), 0); !errors.Is(err, toggle.ErrInvalidContext) {
		t.Fatalf("nil context error = %v; want ErrInvalidContext", err)
	}

	if _, err := db.ExecContext(ctx, `INSERT INTO toggle_scopes(namespace, environment, revision) VALUES ('capacity', 'test', 1)`); err != nil {
		t.Fatalf("create at-capacity scope: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO toggle_flags(namespace, environment, key, enabled, description, definition, created_at, updated_at)
		SELECT 'capacity', 'test', 'flag-' || n, false, '', '{"schema_version":1,"rules":[]}'::jsonb, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP
		FROM generate_series(0, 9999) AS n`); err != nil {
		t.Fatalf("fill scope to the flag limit: %v", err)
	}
	capacity := toggle.Scope{Namespace: "capacity", Environment: "test"}
	if _, err := store.Put(ctx, capacity, integrationFlag("flag-0", true), 1); err != nil {
		t.Fatalf("update at capacity: %v", err)
	}
	if _, err := store.Put(ctx, capacity, integrationFlag("new-flag", true), 2); !errors.Is(err, toggle.ErrLimit) {
		t.Fatalf("new insert over capacity error = %v", err)
	}

	if _, err := manager.Put(ctx, postgresScope, integrationFlag("schema-check", true), 0); err != nil {
		t.Fatalf("store supported schema version: %v", err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE toggle_flags SET definition = '{"schema_version":2,"rules":[]}'::jsonb WHERE namespace='billing' AND environment='test' AND key='schema-check'`); err != nil {
		t.Fatalf("write unsupported schema version: %v", err)
	}
	if _, err := manager.List(ctx, postgresScope); !errors.Is(err, toggle.ErrSource) {
		t.Fatalf("unknown definition version error = %v", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO toggle_scopes(namespace, environment, revision) VALUES ('invalid', 'test', -1)`); err == nil {
		t.Fatal("database scope constraint accepted a negative revision")
	}
}

var errCommitOutcomeUnknown = errors.New("commit outcome unknown")

type ambiguousCommitDriver struct {
	dialect.Driver
	commits atomic.Int32
}

func (d *ambiguousCommitDriver) Tx(ctx context.Context) (dialect.Tx, error) {
	tx, err := d.Driver.Tx(ctx)
	if err != nil {
		return nil, err
	}
	return &ambiguousCommitTx{Tx: tx, owner: d}, nil
}

type ambiguousCommitTx struct {
	dialect.Tx
	owner *ambiguousCommitDriver
}

func (tx *ambiguousCommitTx) Commit() error {
	tx.owner.commits.Add(1)
	if err := tx.Tx.Commit(); err != nil {
		return err
	}
	return errCommitOutcomeUnknown
}

func TestPostgresClientOwnershipAndAmbiguousCommit(t *testing.T) {
	_, driver, store, manager := newPostgres(t)
	ctx := context.Background()
	client := newEntClient(t, store, time.Hour)
	closeCtx, cancel := context.WithTimeout(ctx, time.Second)
	if err := client.Shutdown(closeCtx); err != nil {
		cancel()
		t.Fatalf("shut down toggle client: %v", err)
	}
	cancel()
	revision, err := manager.Put(ctx, postgresScope, integrationFlag("after-close", true), 0)
	if err != nil {
		t.Fatalf("Put after client shutdown: %v", err)
	}
	if revision != 1 {
		t.Fatalf("Put after client shutdown revision = %d; want 1", revision)
	}

	wrapped := &ambiguousCommitDriver{Driver: driver}
	ambiguousStore, err := toggleent.NewStore(wrapped)
	if err != nil {
		t.Fatalf("create ambiguous-commit store: %v", err)
	}
	ambiguousManager, err := toggle.NewManager(ambiguousStore)
	if err != nil {
		t.Fatalf("create ambiguous-commit manager: %v", err)
	}
	if _, err := ambiguousManager.Put(ctx, postgresScope, integrationFlag("committed-despite-error", true), 1); !errors.Is(err, errCommitOutcomeUnknown) {
		t.Fatalf("ambiguous commit error = %v; want outcome-unknown error", err)
	}
	if commits := wrapped.commits.Load(); commits != 1 {
		t.Fatalf("ambiguous transaction Commit calls=%d, want exactly one", commits)
	}
	actual, err := manager.List(ctx, postgresScope)
	if err != nil {
		t.Fatalf("fresh read after ambiguous commit: %v", err)
	}
	if actual.Revision != 2 || len(actual.Flags) != 2 {
		t.Fatalf("fresh read after ambiguous commit = %+v; want revision 2 with both committed flags", actual)
	}
}

func readCreatedAt(t *testing.T, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, namespace, environment, key string) time.Time {
	t.Helper()
	var value time.Time
	if err := db.QueryRowContext(context.Background(), `SELECT created_at FROM toggle_flags WHERE namespace=$1 AND environment=$2 AND key=$3`, namespace, environment, key).Scan(&value); err != nil {
		t.Fatal(err)
	}
	return value
}
