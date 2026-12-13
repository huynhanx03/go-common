package batch

import (
	"context"
	"errors"
	"math"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/huynhanx03/go-common/pkg/coordination"
	"github.com/huynhanx03/go-common/pkg/logger"
	"github.com/huynhanx03/go-common/pkg/settings"
	"go.uber.org/zap"
)

func TestBatchRun(t *testing.T) {
	tests := []struct {
		name string
		run  func(*testing.T)
	}{
		{name: "commits each page and reports progress", run: testRunCommitsPages},
		{name: "completed reruns do no work", run: testRunCompletedCheckpointIsNoOp},
		{name: "checkpoint keys remain isolated", run: testRunIsolatesCheckpointKeys},
		{name: "callback failure preserves committed progress", run: testRunPreservesProgressAfterCallbackFailure},
		{name: "definition conflicts stop before claim", run: testRunRejectsDefinitionConflict},
		{name: "invalid progress does not commit", run: testRunRejectsInvalidProgress},
		{name: "incomplete identity is rejected before opening", run: testRunRejectsIncompleteIdentity},
		{name: "invalid execution budgets are rejected", run: testRunRejectsInvalidBudgets},
		{name: "oversized boundaries are rejected before opening", run: testRunRejectsOversizedBoundary},
		{name: "page limit returns resumable progress", run: testRunStopsAtPageLimit},
		{name: "page timeout leaves a resumable checkpoint", run: testRunLeavesCheckpointAfterTimeout},
		{name: "caller cancellation releases ownership", run: testRunReleasesOwnershipAfterCancellation},
		{name: "ambiguous commits reuse the same receipt", run: testRunReconcilesAmbiguousCommit},
		{name: "completion before claim skips callback", run: testRunHandlesCompletionBeforeClaim},
		{name: "invalid fence stops before callback", run: testRunRejectsInvalidFence},
		{name: "callback receives checkpoint byte copies", run: testRunProtectsCheckpointBytes},
	}
	for _, test := range tests {
		t.Run(test.name, test.run)
	}
}

func testRunCommitsPages(t *testing.T) {
	store := newMemoryStore()
	runner := newTestRunner(t, store, Config{})
	definition := testDefinition("job/pages")
	var calls int
	var observed []Result
	step := func(_ context.Context, checkpoint Checkpoint) (Progress, error) {
		calls++
		next := byte(1)
		if len(checkpoint.Cursor) != 0 {
			next = checkpoint.Cursor[0] + 1
		}
		return Progress{Cursor: []byte{next}, Processed: 1, Done: next == 3}, nil
	}

	result, err := runner.Run(context.Background(), definition, step, WithProgressObserver(func(_ context.Context, result Result) {
		observed = append(observed, result)
	}))
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	want := Result{Key: definition.Key, Version: 3, ProcessedCount: 3, Done: true}
	if result != want || calls != 3 {
		t.Fatalf("Run() = %#v after %d callbacks, want %#v after 3", result, calls, want)
	}
	if len(observed) != 3 || observed[0].Version != 1 || observed[2] != result {
		t.Fatalf("observed progress = %#v, want all three committed pages", observed)
	}
}

func testRunCompletedCheckpointIsNoOp(t *testing.T) {
	store := newMemoryStore()
	runner := newTestRunner(t, store, Config{})
	definition := testDefinition("job/completed")
	var calls int
	step := func(context.Context, Checkpoint) (Progress, error) {
		calls++
		return Progress{Cursor: []byte{1}, Processed: 1, Done: true}, nil
	}
	completed, err := runner.Run(context.Background(), definition, step)
	if err != nil {
		t.Fatalf("initial Run() error = %v", err)
	}
	calls = 0

	rerun, err := runner.Run(context.Background(), definition, step)
	if err != nil {
		t.Fatalf("completed rerun error = %v", err)
	}
	if rerun != completed || calls != 0 {
		t.Fatalf("completed rerun = %#v after %d callbacks, want %#v and no callbacks", rerun, calls, completed)
	}
}

func testRunIsolatesCheckpointKeys(t *testing.T) {
	store := newMemoryStore()
	runner := newTestRunner(t, store, Config{})
	for _, test := range []struct {
		key       string
		processed int64
	}{
		{key: "job/a", processed: 2},
		{key: "job/b", processed: 4},
	} {
		result, err := runner.Run(context.Background(), testDefinition(test.key), func(context.Context, Checkpoint) (Progress, error) {
			return Progress{Cursor: []byte{1}, Processed: test.processed, Done: true}, nil
		})
		if err != nil {
			t.Fatalf("Run(%q) error = %v", test.key, err)
		}
		if result.Key != test.key || result.ProcessedCount != test.processed {
			t.Fatalf("Run(%q) = %#v", test.key, result)
		}
	}
	if got := store.checkpoint("job/a").ProcessedCount; got != 2 {
		t.Fatalf("job/a processed count = %d, want 2", got)
	}
	if got := store.checkpoint("job/b").ProcessedCount; got != 4 {
		t.Fatalf("job/b processed count = %d, want 4", got)
	}
}

func testRunPreservesProgressAfterCallbackFailure(t *testing.T) {
	store := newMemoryStore()
	runner := newTestRunner(t, store, Config{})
	definition := testDefinition("job/failure")
	callbackFailure := errors.New("page query failed")
	var calls int
	var observed []Result
	result, err := runner.Run(context.Background(), definition, func(_ context.Context, checkpoint Checkpoint) (Progress, error) {
		calls++
		if checkpoint.Version == 1 {
			return Progress{}, callbackFailure
		}
		return Progress{Cursor: []byte{1}, Processed: 1}, nil
	}, WithProgressObserver(func(_ context.Context, result Result) { observed = append(observed, result) }))
	if !errors.Is(err, callbackFailure) {
		t.Fatalf("Run() error = %v, want callback failure", err)
	}
	checkpoint := store.checkpoint(definition.Key)
	if result.Version != 1 || result.ProcessedCount != 1 || result.Done || checkpoint.Version != 1 || !reflect.DeepEqual(checkpoint.Cursor, []byte{1}) {
		t.Fatalf("failed run result/checkpoint = %#v / %#v", result, checkpoint)
	}
	if checkpoint.Status != Ready || len(observed) != 1 || observed[0].Version != 1 || calls != 2 {
		t.Fatalf("failure state = %#v, observed %#v, callbacks %d", checkpoint, observed, calls)
	}
}

func testRunRejectsDefinitionConflict(t *testing.T) {
	store := newMemoryStore()
	runner := newTestRunner(t, store, Config{})
	original := testDefinition("job/identity")
	if _, err := runner.Run(context.Background(), original, func(context.Context, Checkpoint) (Progress, error) {
		return Progress{Done: true}, nil
	}); err != nil {
		t.Fatalf("initial Run() error = %v", err)
	}
	store.resetObservations()
	mismatch := original
	mismatch.InputFingerprint = "different-input"
	var calls int
	if _, err := runner.Run(context.Background(), mismatch, func(context.Context, Checkpoint) (Progress, error) {
		calls++
		return Progress{}, nil
	}); !errors.Is(err, ErrDefinitionConflict) {
		t.Fatalf("Run() error = %v, want definition conflict", err)
	}
	if calls != 0 || store.acquireCount != 0 {
		t.Fatalf("conflict triggered %d callbacks and %d claims, want neither", calls, store.acquireCount)
	}
}

func testRunRejectsInvalidProgress(t *testing.T) {
	cases := []struct {
		name          string
		seed          func(*memoryStore, Definition)
		progress      Progress
		wantVersion   int64
		wantProcessed int64
	}{
		{
			name: "unchanged nonterminal cursor",
			seed: func(store *memoryStore, definition Definition) {
				store.seed(definition, Checkpoint{Cursor: []byte{1}})
			},
			progress: Progress{Cursor: []byte{1}, Processed: 1},
		},
		{name: "cursor exceeds configured limit", progress: Progress{Cursor: []byte{1, 2, 3}, Processed: 1}},
		{name: "negative processed count", progress: Progress{Cursor: []byte{1}, Processed: -1}},
		{
			name: "processed count overflow",
			seed: func(store *memoryStore, definition Definition) {
				store.seed(definition, Checkpoint{ProcessedCount: math.MaxInt64})
			},
			progress:      Progress{Cursor: []byte{1}, Processed: 1},
			wantProcessed: math.MaxInt64,
		},
		{
			name: "version overflow",
			seed: func(store *memoryStore, definition Definition) {
				store.seed(definition, Checkpoint{Version: math.MaxInt64})
			},
			progress:    Progress{Cursor: []byte{1}, Processed: 1},
			wantVersion: math.MaxInt64,
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			store := newMemoryStore()
			definition := testDefinition("job/invalid/" + test.name)
			if test.seed != nil {
				test.seed(store, definition)
			}
			runner := newTestRunner(t, store, Config{MaxCursorBytes: 2})
			var observed int
			_, err := runner.Run(context.Background(), definition, func(context.Context, Checkpoint) (Progress, error) {
				return test.progress, nil
			}, WithProgressObserver(func(context.Context, Result) { observed++ }))
			if !errors.Is(err, ErrInvalidProgress) {
				t.Fatalf("Run() error = %v, want invalid progress", err)
			}
			stored := store.checkpoint(definition.Key)
			if observed != 0 || stored.Version != test.wantVersion || stored.ProcessedCount != test.wantProcessed {
				t.Fatalf("invalid progress changed checkpoint: %#v; observed %d results", stored, observed)
			}
		})
	}
}

func testRunRejectsIncompleteIdentity(t *testing.T) {
	store := newMemoryStore()
	runner := newTestRunner(t, store, Config{})
	definition := testDefinition("job/incomplete")
	definition.CursorSchema = ""
	if _, err := runner.Run(context.Background(), definition, func(context.Context, Checkpoint) (Progress, error) {
		return Progress{}, nil
	}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("Run() error = %v, want invalid identity", err)
	}
	if store.openCount != 0 {
		t.Fatalf("Open() called %d times, want 0", store.openCount)
	}
}

func testRunRejectsInvalidBudgets(t *testing.T) {
	cases := []struct {
		name   string
		config Config
	}{
		{name: "negative page limit", config: Config{MaxPages: -1}},
		{
			name: "page timeout exceeds lease operation budget",
			config: Config{
				PageTimeout: 3 * time.Second,
				Lease:       settings.Coordination{OperationTimeoutMilliseconds: 2000},
			},
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			_, err := New(newMemoryStore(), logger.Wrap(zap.NewNop()), test.config)
			if !errors.Is(err, ErrInvalidConfig) {
				t.Fatalf("New() error = %v, want invalid config", err)
			}
		})
	}
}

func testRunRejectsOversizedBoundary(t *testing.T) {
	store := newMemoryStore()
	runner := newTestRunner(t, store, Config{MaxBoundaryBytes: 2})
	definition := testDefinition("job/boundary")
	definition.Boundary = []byte{1, 2, 3}
	if _, err := runner.Run(context.Background(), definition, func(context.Context, Checkpoint) (Progress, error) {
		return Progress{}, nil
	}); !errors.Is(err, ErrInvalidProgress) {
		t.Fatalf("Run() error = %v, want invalid boundary", err)
	}
	if store.openCount != 0 {
		t.Fatalf("Open() called %d times, want 0", store.openCount)
	}
}

func testRunStopsAtPageLimit(t *testing.T) {
	store := newMemoryStore()
	runner := newTestRunner(t, store, Config{MaxPages: 2})
	result, err := runner.Run(context.Background(), testDefinition("job/segment"), func(_ context.Context, checkpoint Checkpoint) (Progress, error) {
		return Progress{Cursor: []byte{byte(checkpoint.Version + 1)}, Processed: 1}, nil
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.Version != 2 || result.ProcessedCount != 2 || result.Done {
		t.Fatalf("Run() = %#v, want a resumable checkpoint after two pages", result)
	}
}

func testRunLeavesCheckpointAfterTimeout(t *testing.T) {
	store := newMemoryStore()
	runner := newTestRunner(t, store, Config{PageTimeout: 20 * time.Millisecond})
	definition := testDefinition("job/timeout")
	result, err := runner.Run(context.Background(), definition, func(ctx context.Context, _ Checkpoint) (Progress, error) {
		<-ctx.Done()
		return Progress{}, ctx.Err()
	})
	checkpoint := store.checkpoint(definition.Key)
	if !errors.Is(err, context.DeadlineExceeded) || result.Version != 0 || checkpoint.Status != Ready {
		t.Fatalf("timed-out run = %#v, %v, checkpoint %#v", result, err, checkpoint)
	}
}

func testRunReleasesOwnershipAfterCancellation(t *testing.T) {
	store := newMemoryStore()
	runner := newTestRunner(t, store, Config{})
	definition := testDefinition("job/canceled")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := runner.Run(ctx, definition, func(ctx context.Context, _ Checkpoint) (Progress, error) {
			close(started)
			<-ctx.Done()
			return Progress{}, ctx.Err()
		})
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("page callback did not start")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run() error = %v, want caller cancellation", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run() did not return after cancellation")
	}
	checkpoint := store.checkpoint(definition.Key)
	if checkpoint.Status != Ready || checkpoint.Version != 0 || checkpoint.Owner != "" {
		t.Fatalf("canceled run left non-resumable checkpoint: %#v", checkpoint)
	}
}

func testRunReconcilesAmbiguousCommit(t *testing.T) {
	cases := []struct {
		name               string
		commitFirstAttempt bool
		wantStepCalls      int
	}{
		{name: "committed receipt avoids repeating work", commitFirstAttempt: true, wantStepCalls: 1},
		{name: "rolled back page retries once", commitFirstAttempt: false, wantStepCalls: 2},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			store := newMemoryStore()
			store.ambiguousFirstApply = true
			store.commitBeforeAmbiguous = test.commitFirstAttempt
			runner := newTestRunner(t, store, Config{})
			var calls int
			result, err := runner.Run(context.Background(), testDefinition("job/ambiguous"), func(context.Context, Checkpoint) (Progress, error) {
				calls++
				return Progress{Cursor: []byte{1}, Processed: 2, Done: true}, nil
			})
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			if result.Version != 1 || result.ProcessedCount != 2 || !result.Done {
				t.Fatalf("Run() = %#v, want one completed page", result)
			}
			if store.applyCount != 2 || len(store.stepIDs) != 2 || store.stepIDs[0] != store.stepIDs[1] {
				t.Fatalf("apply calls = %d, receipt IDs = %#v; want two attempts with the same receipt", store.applyCount, store.stepIDs)
			}
			if calls != test.wantStepCalls {
				t.Fatalf("page callback calls = %d, want %d", calls, test.wantStepCalls)
			}
		})
	}
}

func testRunHandlesCompletionBeforeClaim(t *testing.T) {
	store := newMemoryStore()
	store.completeOnClaim = true
	runner := newTestRunner(t, store, Config{})
	var calls int
	result, err := runner.Run(context.Background(), testDefinition("job/completed-race"), func(context.Context, Checkpoint) (Progress, error) {
		calls++
		return Progress{}, nil
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !result.Done || result.Version != 4 || calls != 0 {
		t.Fatalf("Run() = %#v after %d callbacks, want completed checkpoint with no callback", result, calls)
	}
}

func testRunRejectsInvalidFence(t *testing.T) {
	store := newMemoryStore()
	store.invalidGrant = true
	runner := newTestRunner(t, store, Config{})
	var calls int
	if _, err := runner.Run(context.Background(), testDefinition("job/bad-fence"), func(context.Context, Checkpoint) (Progress, error) {
		calls++
		return Progress{}, nil
	}); !errors.Is(err, coordination.ErrInvalidFence) {
		t.Fatalf("Run() error = %v, want invalid fence", err)
	}
	if calls != 0 {
		t.Fatalf("page callback called %d times with an invalid grant", calls)
	}
}

func testRunProtectsCheckpointBytes(t *testing.T) {
	store := newMemoryStore()
	definition := testDefinition("job/copy")
	definition.Boundary = []byte{4, 5}
	store.seed(definition, Checkpoint{Cursor: []byte{1}})
	runner := newTestRunner(t, store, Config{})
	_, err := runner.Run(context.Background(), definition, func(_ context.Context, checkpoint Checkpoint) (Progress, error) {
		checkpoint.Cursor[0] = 9
		checkpoint.Definition.Boundary[0] = 9
		return Progress{Cursor: []byte{2}, Processed: 1, Done: true}, nil
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	stored := store.checkpoint(definition.Key)
	if !reflect.DeepEqual(stored.Definition.Boundary, []byte{4, 5}) || !reflect.DeepEqual(stored.Cursor, []byte{2}) {
		t.Fatalf("stored bytes changed through callback mutation: %#v", stored)
	}
}

type memoryStore struct {
	mu                    sync.Mutex
	checkpoints           map[string]Checkpoint
	fences                map[string]int64
	openCount             int
	acquireCount          int
	applyCount            int
	stepIDs               []string
	invalidGrant          bool
	completeOnClaim       bool
	ambiguousFirstApply   bool
	commitBeforeAmbiguous bool
	ambiguousUsed         bool
}

func newMemoryStore() *memoryStore {
	return &memoryStore{checkpoints: make(map[string]Checkpoint), fences: make(map[string]int64)}
}

func (s *memoryStore) Open(ctx context.Context, definition Definition) (Checkpoint, error) {
	if err := ctx.Err(); err != nil {
		return Checkpoint{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.openCount++
	checkpoint, ok := s.checkpoints[definition.Key]
	if !ok {
		now := time.Now()
		checkpoint = Checkpoint{Definition: cloneDefinition(definition), Status: Ready, CreatedAt: now, UpdatedAt: now}
		s.checkpoints[definition.Key] = cloneCheckpoint(checkpoint)
		return checkpoint, nil
	}
	if !sameDefinition(checkpoint.Definition, definition) {
		return Checkpoint{}, ErrDefinitionConflict
	}
	return cloneCheckpoint(checkpoint), nil
}

func (s *memoryStore) Get(ctx context.Context, key string) (Checkpoint, error) {
	if err := ctx.Err(); err != nil {
		return Checkpoint{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	checkpoint, ok := s.checkpoints[key]
	if !ok {
		return Checkpoint{}, ErrConflict
	}
	return cloneCheckpoint(checkpoint), nil
}

func (s *memoryStore) TryAcquire(context.Context, coordination.AcquireRequest) (coordination.Lease, error) {
	return nil, errors.New("advisory acquisition is not used by fenced batch runner")
}

func (s *memoryStore) TryAcquireFenced(_ context.Context, request coordination.AcquireRequest) (coordination.FencedLease, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.acquireCount++
	checkpoint, ok := s.checkpoints[request.Resource]
	if !ok {
		return nil, ErrConflict
	}
	if s.completeOnClaim {
		checkpoint.Status = Completed
		checkpoint.Version = 4
		checkpoint.ProcessedCount = 4
		checkpoint.CompletedAt = timePointer(time.Now())
		s.checkpoints[request.Resource] = checkpoint
		return nil, ErrCompleted
	}
	if checkpoint.Status == Completed {
		return nil, ErrCompleted
	}
	if checkpoint.Status == Running && checkpoint.LeaseUntil.After(time.Now()) {
		return nil, coordination.ErrHeld
	}
	s.fences[request.Resource]++
	fenceValue := s.fences[request.Resource]
	if s.invalidGrant {
		fenceValue = 0
	}
	grant := coordination.Grant{Resource: request.Resource, Owner: request.Owner, Fence: coordination.FenceToken{Authority: "test-authority", Value: fenceValue}}
	checkpoint.Status = Running
	checkpoint.Owner = request.Owner
	checkpoint.Fence = grant.Fence
	checkpoint.LeaseUntil = time.Now().Add(request.TTL)
	s.checkpoints[request.Resource] = checkpoint
	return &memoryFencedLease{store: s, grant: grant, ttl: request.TTL}, nil
}

func (s *memoryStore) Apply(ctx context.Context, request StepRequest, step Step) (Checkpoint, error) {
	if err := ctx.Err(); err != nil {
		return Checkpoint{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.applyCount++
	s.stepIDs = append(s.stepIDs, request.StepID)
	checkpoint := s.checkpoints[request.Grant.Resource]
	if checkpoint.LastStepID == request.StepID && checkpoint.Version == request.ExpectedVersion+1 {
		return cloneCheckpoint(checkpoint), nil
	}
	if checkpoint.Status != Running || checkpoint.Owner != request.Grant.Owner || checkpoint.Fence != request.Grant.Fence || !checkpoint.LeaseUntil.After(time.Now()) {
		return Checkpoint{}, coordination.ErrLeaseLost
	}
	if checkpoint.Version != request.ExpectedVersion {
		return Checkpoint{}, ErrConflict
	}
	progress, err := step(ctx, cloneCheckpoint(checkpoint))
	if err != nil {
		return Checkpoint{}, err
	}
	if s.ambiguousFirstApply && !s.ambiguousUsed {
		s.ambiguousUsed = true
		if !s.commitBeforeAmbiguous {
			return Checkpoint{}, errors.Join(coordination.ErrAmbiguous, errors.New("commit response lost"))
		}
	}
	checkpoint.Cursor = append([]byte(nil), progress.Cursor...)
	checkpoint.Version++
	checkpoint.LastStepID = request.StepID
	checkpoint.ProcessedCount += progress.Processed
	checkpoint.UpdatedAt = time.Now()
	if progress.Done {
		checkpoint.Status = Completed
		checkpoint.CompletedAt = timePointer(checkpoint.UpdatedAt)
	}
	s.checkpoints[request.Grant.Resource] = cloneCheckpoint(checkpoint)
	if s.ambiguousFirstApply && s.ambiguousUsed && s.commitBeforeAmbiguous && s.applyCount == 1 {
		return Checkpoint{}, errors.Join(coordination.ErrAmbiguous, errors.New("commit response lost"))
	}
	return cloneCheckpoint(checkpoint), nil
}

func (s *memoryStore) seed(definition Definition, checkpoint Checkpoint) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if checkpoint.CreatedAt.IsZero() {
		checkpoint.CreatedAt = time.Now()
	}
	checkpoint.Definition = cloneDefinition(definition)
	checkpoint.Status = Ready
	checkpoint.UpdatedAt = checkpoint.CreatedAt
	s.checkpoints[definition.Key] = cloneCheckpoint(checkpoint)
	s.fences[definition.Key] = checkpoint.Fence.Value
}

func (s *memoryStore) checkpoint(key string) Checkpoint {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneCheckpoint(s.checkpoints[key])
}

func (s *memoryStore) resetObservations() { s.mu.Lock(); s.acquireCount = 0; s.mu.Unlock() }

type memoryFencedLease struct {
	store  *memoryStore
	grant  coordination.Grant
	ttl    time.Duration
	closed bool
}

func (l *memoryFencedLease) Grant() coordination.Grant { return l.grant }
func (l *memoryFencedLease) Renew(context.Context) error {
	l.store.mu.Lock()
	defer l.store.mu.Unlock()
	checkpoint := l.store.checkpoints[l.grant.Resource]
	if l.closed || checkpoint.Owner != l.grant.Owner || checkpoint.Fence != l.grant.Fence {
		return coordination.ErrLeaseLost
	}
	checkpoint.LeaseUntil = time.Now().Add(l.ttl)
	l.store.checkpoints[l.grant.Resource] = checkpoint
	return nil
}
func (l *memoryFencedLease) Release(context.Context) error {
	l.store.mu.Lock()
	defer l.store.mu.Unlock()
	checkpoint := l.store.checkpoints[l.grant.Resource]
	if l.closed {
		return nil
	}
	if checkpoint.Owner != l.grant.Owner || checkpoint.Fence != l.grant.Fence {
		return coordination.ErrLeaseLost
	}
	l.closed = true
	if checkpoint.Status == Running {
		checkpoint.Status = Ready
		checkpoint.Owner = ""
		checkpoint.LeaseUntil = time.Time{}
		l.store.checkpoints[l.grant.Resource] = checkpoint
	}
	return nil
}

func newTestRunner(t *testing.T, store Store, config Config) *Runner {
	t.Helper()
	if config.Lease.TTLMilliseconds == 0 {
		config.Lease.TTLMilliseconds = 30_000
	}
	if config.Lease.RenewIntervalMilliseconds == 0 {
		config.Lease.RenewIntervalMilliseconds = 10_000
	}
	if config.Lease.OperationTimeoutMilliseconds == 0 {
		config.Lease.OperationTimeoutMilliseconds = 2_000
	}
	if config.Lease.CleanupTimeoutMilliseconds == 0 {
		config.Lease.CleanupTimeoutMilliseconds = 1_000
	}
	if config.PageTimeout == 0 {
		config.PageTimeout = 500 * time.Millisecond
	}
	runner, err := New(store, logger.Wrap(zap.NewNop()), config)
	if err != nil {
		t.Fatal(err)
	}
	return runner
}

func testDefinition(key string) Definition {
	return Definition{Key: key, InputFingerprint: "input-v1", CursorSchema: "cursor-v1", Boundary: []byte("cutoff")}
}

func timePointer(value time.Time) *time.Time { return &value }
