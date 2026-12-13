package cache

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"golang.org/x/sync/singleflight"
)

type readOnceL2 struct {
	*memoryL2
	key   string
	data  []byte
	calls atomic.Int32
}

type writeSignalL1 struct {
	*memoryL1
	writeObserved chan any
}

func (l1 *writeSignalL1) SetWithVersion(ctx context.Context, versionKey, storageKey string, value any, ttl time.Duration, token string) error {
	if err := l1.memoryL1.SetWithVersion(ctx, versionKey, storageKey, value, ttl, token); err != nil {
		return err
	}
	select {
	case l1.writeObserved <- value:
	default:
	}
	return nil
}

func (m *readOnceL2) Get(ctx context.Context, key string) ([]byte, bool, error) {
	if key == m.key && m.calls.Add(1) == 1 {
		return nil, false, nil
	}
	if key == m.key {
		return append([]byte(nil), m.data...), true, nil
	}
	return m.memoryL2.Get(ctx, key)
}

func TestFetchRejectsInvalidRequestsBeforeCallingLoader(t *testing.T) {
	c := newTestCache(t, newMemoryL1(), nil)
	defer c.Shutdown(context.Background())
	var loaderCalls int
	cases := []struct {
		name string
		key  string
		ttl  time.Duration
	}{
		{name: "empty key", ttl: time.Minute},
		{name: "zero TTL", key: "key"},
		{name: "negative TTL", key: "key", ttl: -time.Second},
		{name: "key exceeds maximum length", key: string(make([]byte, MaxKeyBytes+1)), ttl: time.Minute},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Fetch[int](context.Background(), c, tc.key, tc.ttl, func(context.Context) (int, error) {
				loaderCalls++
				return 1, nil
			})
			if !errors.Is(err, ErrInvalidConfig) {
				t.Fatalf("Fetch() error = %v, want ErrInvalidConfig", err)
			}
		})
	}
	if loaderCalls != 0 {
		t.Fatalf("loader calls = %d, want 0", loaderCalls)
	}
}

func TestFetchRejectsCanceledContextBeforeCallingLoader(t *testing.T) {
	c := newTestCache(t, newMemoryL1(), nil)
	defer c.Shutdown(context.Background())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Fetch[int](ctx, c, "key", time.Minute, func(context.Context) (int, error) { return 0, nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Fetch = %v", err)
	}
	if len(c.tiers.l1.(*memoryL1).values) != 0 {
		t.Fatal("canceled Fetch changed the cache")
	}
}

func TestFetchDoesNotCacheLoaderErrors(t *testing.T) {
	c := newTestCache(t, newMemoryL1(), newMemoryL2())
	defer c.Shutdown(context.Background())
	wantErr := errors.New("loader failed")
	loaderCalls := 0
	loader := func(context.Context) (int, error) {
		loaderCalls++
		if loaderCalls == 1 {
			return 0, wantErr
		}
		return 7, nil
	}
	if _, err := Fetch[int](context.Background(), c, "key", time.Minute, loader); !errors.Is(err, wantErr) {
		t.Fatalf("first Fetch() error = %v, want loader error", err)
	}
	if value, err := Fetch[int](context.Background(), c, "key", time.Minute, loader); err != nil || value != 7 {
		t.Fatalf("Fetch() after loader error = %d, %v; want 7, nil", value, err)
	}
	if loaderCalls != 2 {
		t.Fatalf("loader calls = %d, want 2", loaderCalls)
	}
}

func TestFetchFallsBackForInvalidL2Entries(t *testing.T) {
	expired, err := encodeEntry(entry[int]{Value: 1, ExpireAt: time.Now().Add(-time.Minute).UnixMilli()})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		data []byte
	}{
		{name: "malformed", data: []byte("{")},
		{name: "expired", data: expired},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l2 := newMemoryL2()
			l2.versions["key"] = "v1"
			l2.values["key"] = tc.data
			c := newTestCache(t, newMemoryL1(), l2)
			defer c.Shutdown(context.Background())

			loaderCalls := 0
			got, err := Fetch[int](context.Background(), c, "key", time.Minute, func(context.Context) (int, error) {
				loaderCalls++
				return 7, nil
			})
			if err != nil || got != 7 {
				t.Fatalf("Fetch() = %d, %v; want 7, nil", got, err)
			}
			if loaderCalls != 1 {
				t.Fatalf("loader calls = %d, want 1", loaderCalls)
			}
		})
	}

	t.Run("unavailable backend", func(t *testing.T) {
		l2 := newMemoryL2()
		l2.errors["get"] = errors.New("backend unavailable")
		c := newTestCache(t, newMemoryL1(), l2)
		defer c.Shutdown(context.Background())

		got, err := Fetch[int](context.Background(), c, "key", time.Minute, func(context.Context) (int, error) { return 8, nil })
		if err != nil || got != 8 {
			t.Fatalf("Fetch() fallback = %d, %v; want 8, nil", got, err)
		}
	})
}

func TestFetchRechecksPositiveAndNegativeEntriesBeforeLoading(t *testing.T) {
	encoded, err := encodeEntry(newEntry("ready", time.Minute, 0))
	if err != nil {
		t.Fatal(err)
	}
	l2 := &readOnceL2{memoryL2: newMemoryL2(), key: "key", data: encoded}
	l2.versions["key"] = "v1"
	c := newTestCache(t, newMemoryL1(), l2)
	defer c.Shutdown(context.Background())
	if got, err := Fetch[string](context.Background(), c, "key", time.Minute, func(context.Context) (string, error) { t.Fatal("loader ran after positive recheck"); return "", nil }); err != nil || got != "ready" {
		t.Fatalf("positive recheck = %q, %v", got, err)
	}

	l1 := &delayedNegativeL1{memoryL1: newMemoryL1(), negativeKey: "missing" + NegativeKeySuffix}
	l1.values[l1.negativeKey] = entry[struct{}]{Negative: true, ExpireAt: time.Now().Add(time.Minute).UnixMilli()}
	c2 := newTestCache(t, l1, nil)
	defer c2.Shutdown(context.Background())
	if _, err := Fetch[int](context.Background(), c2, "missing", time.Minute, func(context.Context) (int, error) { t.Fatal("loader ran after negative recheck"); return 0, nil }); !errors.Is(err, ErrNotFound) {
		t.Fatalf("negative recheck = %v", err)
	}
}

func TestFetchFallsBackWhenL1ContainsInvalidEntries(t *testing.T) {
	expired := entry[int]{Value: 1, ExpireAt: time.Now().Add(-time.Minute).UnixMilli()}
	cases := []struct {
		name  string
		value any
	}{
		{name: "wrong type", value: "unexpected"},
		{name: "negative entry", value: entry[int]{Negative: true, ExpireAt: time.Now().Add(time.Minute).UnixMilli()}},
		{name: "expired entry", value: expired},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l1 := newMemoryL1()
			l1.versions["key"] = "v1"
			l1.values["key"] = tc.value
			c := newTestCache(t, l1, nil)
			defer c.Shutdown(context.Background())

			loaderCalls := 0
			loader := func(context.Context) (int, error) {
				loaderCalls++
				return 7, nil
			}
			if value, err := Fetch[int](context.Background(), c, "key", time.Minute, loader); err != nil || value != 7 {
				t.Fatalf("Fetch() = %d, %v; want 7, nil", value, err)
			}
			if value, err := Fetch[int](context.Background(), c, "key", time.Minute, loader); err != nil || value != 7 {
				t.Fatalf("Fetch() after repair = %d, %v; want 7, nil", value, err)
			}
			if loaderCalls != 1 {
				t.Fatalf("loader calls = %d, want 1 after cache repair", loaderCalls)
			}
		})
	}
}

func TestFetchPromotesL2NegativeEntriesAndRejectsInvalidOnes(t *testing.T) {
	validNegative, err := encodeNegativeEntry(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	l1, l2 := newMemoryL1(), newMemoryL2()
	l2.versions["missing"] = "v1"
	l2.values["missing"+NegativeKeySuffix] = validNegative
	c := newTestCache(t, l1, l2)
	defer c.Shutdown(context.Background())
	loaderCalls := 0
	loader := func(context.Context) (int, error) {
		loaderCalls++
		return 0, nil
	}
	for range 2 {
		if _, err := Fetch[int](context.Background(), c, "missing", time.Minute, loader); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Fetch() error = %v, want ErrNotFound", err)
		}
	}
	if loaderCalls != 0 {
		t.Fatalf("loader calls = %d, want 0", loaderCalls)
	}
	if _, ok := l1.Get(context.Background(), "missing"+NegativeKeySuffix); !ok {
		t.Fatal("L2 negative entry was not promoted to L1")
	}

	invalidPositive, err := encodeEntry(entry[struct{}]{ExpireAt: time.Now().Add(time.Minute).UnixMilli()})
	if err != nil {
		t.Fatal(err)
	}
	expiredNegative, err := encodeEntry(entry[struct{}]{ExpireAt: time.Now().Add(-time.Minute).UnixMilli(), Negative: true})
	if err != nil {
		t.Fatal(err)
	}
	invalidCases := []struct {
		name string
		data []byte
	}{
		{name: "malformed", data: []byte("{")},
		{name: "positive entry", data: invalidPositive},
		{name: "expired entry", data: expiredNegative},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			key := "missing-" + tc.name
			l2.versions[key] = "v1"
			l2.values[key+NegativeKeySuffix] = tc.data
			got, fetchErr := Fetch[int](context.Background(), c, key, time.Minute, func(context.Context) (int, error) { return 9, nil })
			if fetchErr != nil || got != 9 {
				t.Fatalf("Fetch() fallback = %d, %v; want 9, nil", got, fetchErr)
			}
		})
	}
}

func TestSingleflightCancellationAndLoaderErrors(t *testing.T) {
	var group singleflight.Group
	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan struct{})
	var releaseOnce sync.Once
	defer releaseOnce.Do(func() { close(release) })
	go func() {
		defer close(done)
		_, _ = doTypedContext[int](context.Background(), &group, "key", func() (int, error) {
			close(started)
			<-release
			return 1, nil
		})
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("singleflight loader did not start")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := doTypedContext[int](ctx, &group, "key", func() (int, error) { return 0, nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled waiter = %v", err)
	}
	releaseOnce.Do(func() { close(release) })
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("singleflight loader did not finish after release")
	}
	var failed singleflight.Group
	if _, err := doTypedContext[int](context.Background(), &failed, "failed", func() (int, error) { return 0, ErrNotFound }); !errors.Is(err, ErrNotFound) {
		t.Fatalf("singleflight error = %v", err)
	}
}

func TestDetachedContextPreservesDeadlineWithoutParentCancellation(t *testing.T) {
	base := context.Background()
	detached, cancel := detachedContext(base)
	if detached.Err() != nil {
		t.Fatalf("detached error = %v", detached.Err())
	}
	cancel()
	withDeadline, stop := context.WithTimeout(base, time.Second)
	defer stop()
	detached, cancel = detachedContext(withDeadline)
	defer cancel()
	if _, ok := detached.Deadline(); !ok {
		t.Fatal("detached context lost deadline")
	}
	parent, cancelParent := context.WithCancel(context.Background())
	detached, cancelDetached := detachedContext(parent)
	defer cancelDetached()
	cancelParent()
	if err := detached.Err(); err != nil {
		t.Fatalf("detached context inherited parent cancellation: %v", err)
	}
}

func TestRefreshEligibilityAndTTLJitter(t *testing.T) {
	if jitterTTL(0) != 0 || jitterTTL(-time.Second) != -time.Second {
		t.Fatal("non-positive TTL was changed")
	}
	if v := jitterTTL(time.Second); v < 900*time.Millisecond || v > 1100*time.Millisecond {
		t.Fatalf("jittered TTL = %v", v)
	}
	if !(entry[int]{ExpireAt: time.Now().Add(-time.Second).UnixMilli()}).shouldRefresh() {
		t.Fatal("expired value should refresh")
	}
	if (entry[int]{ExpireAt: time.Now().Add(time.Hour).UnixMilli()}).shouldRefresh() {
		t.Fatal("fresh value unexpectedly refreshes")
	}
	if !(entry[int]{ExpireAt: time.Now().Add(time.Second).UnixMilli(), DeltaMs: 1_000_000_000_000}).shouldRefresh() {
		t.Fatal("value inside its measured refresh window should refresh")
	}
}

func TestReserveRefreshSlotRejectsWorkAtCapacity(t *testing.T) {
	for range cap(refreshSlots) {
		refreshSlots <- struct{}{}
	}
	t.Cleanup(func() {
		for len(refreshSlots) > 0 {
			<-refreshSlots
		}
	})
	if reserveRefreshSlot() {
		t.Fatal("refresh slot reservation succeeded at capacity")
	}
}

func TestLaunchRefreshReleasesItsSlotBeforeCompletionCallback(t *testing.T) {
	released := make(chan int, 1)
	if !reserveRefreshSlot() {
		t.Fatal("could not reserve a refresh slot")
	}
	launchRefresh(new(singleflight.Group), "observed", func() (any, error) { return nil, nil }, func() {
		released <- len(refreshSlots)
	})
	select {
	case slotsInUse := <-released:
		if slotsInUse != 0 {
			t.Fatalf("refresh slots in use at completion = %d, want 0", slotsInUse)
		}
	case <-time.After(time.Second):
		t.Fatal("refresh completion was not observed")
	}
}

func TestFetchReturnsStaleValueWhileRefreshRuns(t *testing.T) {
	l1 := &writeSignalL1{memoryL1: newMemoryL1(), writeObserved: make(chan any, 1)}
	l1.versions["key"] = "v1"
	l1.values["key"] = entry[int]{Value: 1, ExpireAt: time.Now().Add(time.Second).UnixMilli(), DeltaMs: 1_000_000_000_000}
	c := newTestCache(t, l1, nil)
	defer c.Shutdown(context.Background())
	started, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	defer releaseOnce.Do(func() { close(release) })
	loader := func(context.Context) (int, error) {
		close(started)
		<-release
		return 2, nil
	}

	got, err := Fetch[int](context.Background(), c, "key", time.Minute, loader)
	if err != nil || got != 1 {
		t.Fatalf("Fetch() = %d, %v; want stale value 1", got, err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("background loader did not start")
	}
	releaseOnce.Do(func() { close(release) })
	select {
	case value := <-l1.writeObserved:
		cached, ok := value.(entry[int])
		if !ok || cached.Value != 2 {
			t.Fatalf("refreshed L1 value = %#v, want entry containing 2", value)
		}
	case <-time.After(time.Second):
		t.Fatal("background refresh did not replace the stale value")
	}
}

func TestFetchSkipsBackgroundRefreshWhenCapacityIsFull(t *testing.T) {
	l1 := newMemoryL1()
	l1.versions["key"] = "v1"
	l1.values["key"] = entry[int]{Value: 1, ExpireAt: time.Now().Add(time.Second).UnixMilli(), DeltaMs: 1_000_000_000_000}
	c := newTestCache(t, l1, nil)
	defer c.Shutdown(context.Background())
	for range cap(refreshSlots) {
		refreshSlots <- struct{}{}
	}
	t.Cleanup(func() {
		for range cap(refreshSlots) {
			<-refreshSlots
		}
	})

	loaderStarted := make(chan struct{}, 1)
	got, err := Fetch[int](context.Background(), c, "key", time.Minute, func(context.Context) (int, error) {
		loaderStarted <- struct{}{}
		return 2, nil
	})
	if err != nil || got != 1 {
		t.Fatalf("Fetch() = %d, %v; want stale value 1", got, err)
	}
	if err := c.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown() error = %v", err)
	}
	select {
	case <-loaderStarted:
		t.Fatal("background loader ran while every refresh slot was occupied")
	default:
	}
}

func TestFetchOptionsControlSharedTierAndBackgroundRefresh(t *testing.T) {
	t.Run("L1 only bypasses L2 reads and writes", func(t *testing.T) {
		l1, l2 := newMemoryL1(), newMemoryL2()
		oldValue, err := encodeEntry(newEntry(1, time.Minute, 0))
		if err != nil {
			t.Fatal(err)
		}
		l2.versions["key"] = "v1"
		l2.values["key"] = oldValue
		c := newTestCache(t, l1, l2)
		defer c.Shutdown(context.Background())

		loads := 0
		got, err := Fetch[int](context.Background(), c, "key", time.Minute, func(context.Context) (int, error) {
			loads++
			return 2, nil
		}, L1Only())
		if err != nil || got != 2 || loads != 1 {
			t.Fatalf("L1Only Fetch = %d, %v; loader calls=%d", got, err, loads)
		}
		if string(l2.values["key"]) != string(oldValue) {
			t.Fatal("L1Only changed the shared cache entry")
		}
		if cached, ok := l1.Get(context.Background(), "key"); !ok || cached.(entry[int]).Value != 2 {
			t.Fatalf("L1Only did not cache the loaded value in L1: %v", cached)
		}
	})

	t.Run("without refresh leaves a stale value for the caller", func(t *testing.T) {
		l1 := newMemoryL1()
		l1.versions["key"] = "v1"
		l1.values["key"] = entry[int]{Value: 1, ExpireAt: time.Now().Add(time.Second).UnixMilli(), DeltaMs: 1_000_000_000_000}
		c := newTestCache(t, l1, nil)
		defer c.Shutdown(context.Background())

		loads := 0
		got, err := Fetch[int](context.Background(), c, "key", time.Minute, func(context.Context) (int, error) {
			loads++
			return 2, nil
		}, WithoutRefresh())
		if err != nil || got != 1 || loads != 0 {
			t.Fatalf("WithoutRefresh Fetch = %d, %v; loader calls=%d", got, err, loads)
		}
		if cached, ok := l1.Get(context.Background(), "key"); !ok || cached.(entry[int]).Value != 1 {
			t.Fatalf("WithoutRefresh replaced the stale value: %v", cached)
		}
	})
}

func TestLoadDoesNotCacheAfterContextCancellation(t *testing.T) {
	l1 := newMemoryL1()
	c := newTestCache(t, l1, nil)
	defer c.Shutdown(context.Background())
	ctx, cancel := context.WithCancel(context.Background())
	f := fetcher[int]{cache: c, key: "key", ttl: time.Minute, loader: func(context.Context) (int, error) { cancel(); return 9, nil }}
	if _, err := f.load(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("load = %v", err)
	}
	if len(l1.values) != 0 {
		t.Fatalf("canceled load cached: %v", l1.values)
	}
}

func TestFetchTraceShowsL1MissAndHit(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	previousProvider := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	t.Cleanup(func() {
		_ = provider.Shutdown(context.Background())
		otel.SetTracerProvider(previousProvider)
	})

	cache := newTestCache(t, newMemoryL1(), nil)
	defer cache.Shutdown(context.Background())
	loads := 0
	loader := func(context.Context) (int, error) {
		loads++
		return 42, nil
	}
	for range 2 {
		if value, err := Fetch[int](context.Background(), cache, "example-key", time.Minute, loader); err != nil || value != 42 {
			t.Fatalf("Fetch = %d, %v", value, err)
		}
	}
	if loads != 1 {
		t.Fatalf("loader calls = %d, want 1", loads)
	}

	spans := exporter.GetSpans()
	var fetchSpans []tracetest.SpanStub
	for _, span := range spans {
		if span.Name == cacheFetchSpanName {
			fetchSpans = append(fetchSpans, span)
		}
	}
	if len(fetchSpans) != 2 {
		t.Fatalf("cache.fetch spans = %d, want 2; spans=%+v", len(fetchSpans), spans)
	}
	stringAttribute := func(span tracetest.SpanStub, key string) string {
		for _, field := range span.Attributes {
			if string(field.Key) == key {
				return field.Value.AsString()
			}
		}
		return ""
	}
	if got := stringAttribute(fetchSpans[0], "cache.result"); got != "miss" {
		t.Errorf("cold cache result = %q, want miss", got)
	}
	if got := stringAttribute(fetchSpans[0], "cache.key"); got != "example-key" {
		t.Errorf("cache key = %q, want example-key", got)
	}
	if got := stringAttribute(fetchSpans[0], "cache.l1.result"); got != "miss" {
		t.Errorf("cold L1 result = %q, want miss", got)
	}
	if got := stringAttribute(fetchSpans[0], "cache.l2.result"); got != "disabled" {
		t.Errorf("cold L2 result = %q, want disabled", got)
	}
	if got := stringAttribute(fetchSpans[1], "cache.result"); got != "hit" {
		t.Errorf("warm cache result = %q, want hit", got)
	}
	if got := stringAttribute(fetchSpans[1], "cache.hit_tier"); got != "L1" {
		t.Errorf("warm cache hit tier = %q, want L1", got)
	}
	for _, field := range fetchSpans[0].Attributes {
		if string(field.Key) == "cache.loader.executed" && field.Value.AsBool() {
			return
		}
	}
	t.Error("cold cache miss did not report that the loader ran")
}

func TestFetchTraceShowsL2Promotion(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	previousProvider := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	t.Cleanup(func() {
		_ = provider.Shutdown(context.Background())
		otel.SetTracerProvider(previousProvider)
	})

	l1, l2 := newMemoryL1(), newMemoryL2()
	encoded, err := encodeEntry(newEntry(42, time.Minute, 0))
	if err != nil {
		t.Fatal(err)
	}
	l2.versions["example-key"] = "v1"
	l2.values["example-key"] = encoded
	cache := newTestCache(t, l1, l2)
	defer cache.Shutdown(context.Background())
	if value, err := Fetch[int](context.Background(), cache, "example-key", time.Minute, func(context.Context) (int, error) {
		t.Fatal("loader ran for an L2 hit")
		return 0, nil
	}); err != nil || value != 42 {
		t.Fatalf("Fetch = %d, %v", value, err)
	}

	spans := exporter.GetSpans()
	for _, span := range spans {
		if span.Name != "cache.fetch" {
			continue
		}
		for _, field := range span.Attributes {
			if string(field.Key) == "cache.hit_tier" && field.Value.AsString() == "L2" {
				return
			}
		}
	}
	t.Fatalf("no cache.fetch span reports an L2 hit: %+v", spans)
}
