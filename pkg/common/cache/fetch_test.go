package cache

import (
	"context"
	"errors"
	"fmt"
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

func (m *readOnceL2) Get(ctx context.Context, key string) ([]byte, bool, error) {
	if key == m.key && m.calls.Add(1) == 1 {
		return nil, false, nil
	}
	if key == m.key {
		return append([]byte(nil), m.data...), true, nil
	}
	return m.memoryL2.Get(ctx, key)
}

func TestFetchValidationAndLoaderOutcomes(t *testing.T) {
	c := newTestCache(t, newMemoryL1(), nil)
	defer c.Close()
	for _, tc := range []struct {
		key string
		ttl time.Duration
	}{{"", time.Minute}, {"x", 0}, {"x", -time.Second}, {string(make([]byte, MaxKeyBytes+1)), time.Minute}} {
		if _, err := Fetch[int](context.Background(), c, tc.key, tc.ttl, func(context.Context) (int, error) { return 0, nil }); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("Fetch invalid input = %v", err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Fetch[int](ctx, c, "key", time.Minute, func(context.Context) (int, error) { return 0, nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Fetch = %v", err)
	}
	wantErr := errors.New("loader failed")
	if _, err := Fetch[int](context.Background(), c, "key", time.Minute, func(context.Context) (int, error) { return 0, wantErr }); !errors.Is(err, wantErr) {
		t.Fatalf("loader error = %v", err)
	}
}

func TestFetchFallsBackForCorruptAndExpiredL2Entries(t *testing.T) {
	for name, data := range map[string][]byte{
		"malformed": []byte("{"),
		"expired": func() []byte {
			b, _ := encodeEntry(entry[int]{Value: 1, ExpireAt: time.Now().Add(-time.Minute).UnixMilli()})
			return b
		}(),
	} {
		t.Run(name, func(t *testing.T) {
			l2 := newMemoryL2()
			l2.versions["key"] = "v1"
			l2.values["key"] = data
			c := newTestCache(t, newMemoryL1(), l2)
			defer c.Close()
			got, err := Fetch[int](context.Background(), c, "key", time.Minute, func(context.Context) (int, error) { return 7, nil })
			if err != nil || got != 7 {
				t.Fatalf("Fetch fallback = %d, %v", got, err)
			}
		})
	}
	l2 := newMemoryL2()
	l2.errors["get"] = errors.New("backend unavailable")
	c := newTestCache(t, newMemoryL1(), l2)
	defer c.Close()
	if got, err := Fetch[int](context.Background(), c, "key", time.Minute, func(context.Context) (int, error) { return 8, nil }); err != nil || got != 8 {
		t.Fatalf("Fetch backend fallback = %d, %v", got, err)
	}
}

func TestFetchRechecksPositiveAndNegativeEntriesBeforeLoading(t *testing.T) {
	encoded, err := encodeEntry(newEntry("ready", time.Minute, 0))
	if err != nil {
		t.Fatal(err)
	}
	l2 := &readOnceL2{memoryL2: newMemoryL2(), key: "key", data: encoded}
	l2.versions["key"] = "v1"
	c := newTestCache(t, newMemoryL1(), l2)
	defer c.Close()
	if got, err := Fetch[string](context.Background(), c, "key", time.Minute, func(context.Context) (string, error) { t.Fatal("loader ran after positive recheck"); return "", nil }); err != nil || got != "ready" {
		t.Fatalf("positive recheck = %q, %v", got, err)
	}

	l1 := &delayedNegativeL1{memoryL1: newMemoryL1(), negativeKey: "missing" + NegativeKeySuffix}
	l1.values[l1.negativeKey] = entry[struct{}]{Negative: true, ExpireAt: time.Now().Add(time.Minute).UnixMilli()}
	c2 := newTestCache(t, l1, nil)
	defer c2.Close()
	if _, err := Fetch[int](context.Background(), c2, "missing", time.Minute, func(context.Context) (int, error) { t.Fatal("loader ran after negative recheck"); return 0, nil }); !errors.Is(err, ErrNotFound) {
		t.Fatalf("negative recheck = %v", err)
	}
}

func TestReadRejectsInvalidEntriesAndPromotesL2NegativeEntries(t *testing.T) {
	ctx := context.Background()
	l1 := newMemoryL1()
	c := newTestCache(t, l1, nil)
	defer c.Close()
	f := fetcher[string]{cache: c, key: "key"}
	for name, value := range map[string]any{"wrong type": "value", "negative": entry[string]{Negative: true, ExpireAt: time.Now().Add(time.Minute).UnixMilli()}, "expired": entry[string]{ExpireAt: time.Now().Add(-time.Minute).UnixMilli()}} {
		l1.values["key"] = value
		if _, ok := f.read(ctx); ok {
			t.Errorf("read accepted %s value", name)
		}
		delete(l1.values, "key")
	}

	l2 := newMemoryL2()
	l2.versions["absent"] = "v1"
	negative, err := encodeNegativeEntry(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	l2.values["absent"+NegativeKeySuffix] = negative
	c2 := newTestCache(t, newMemoryL1(), l2)
	defer c2.Close()
	f2 := fetcher[int]{cache: c2, key: "absent"}
	if !f2.readNegative(ctx) || !f2.readNegative(ctx) {
		t.Fatal("L2 or promoted L1 negative entry was missed")
	}
	for name, data := range map[string][]byte{"malformed": []byte("{"), "positive": func() []byte {
		b, _ := encodeEntry(entry[struct{}]{ExpireAt: time.Now().Add(time.Minute).UnixMilli()})
		return b
	}(), "expired": func() []byte {
		b, _ := encodeEntry(entry[struct{}]{ExpireAt: time.Now().Add(-time.Minute).UnixMilli(), Negative: true})
		return b
	}()} {
		delete(c2.tiers.l1.(*memoryL1).values, "absent"+NegativeKeySuffix)
		l2.values["absent"+NegativeKeySuffix] = data
		if f2.readNegative(ctx) {
			t.Errorf("readNegative accepted %s entry", name)
		}
	}
}

func TestSingleflightCancellationAndLoaderErrors(t *testing.T) {
	var group singleflight.Group
	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = doTypedContext[int](context.Background(), &group, "key", func() (int, error) {
			close(started)
			<-release
			return 1, nil
		})
	}()
	<-started
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := doTypedContext[int](ctx, &group, "key", func() (int, error) { return 0, nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled waiter = %v", err)
	}
	close(release)
	<-done
	var failed singleflight.Group
	if _, err := doTypedContext[int](context.Background(), &failed, "failed", func() (int, error) { return 0, ErrNotFound }); !errors.Is(err, ErrNotFound) {
		t.Fatalf("singleflight error = %v", err)
	}
}

func TestRefreshLifecycleAndXFetch(t *testing.T) {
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
	for range cap(refreshSlots) {
		refreshSlots <- struct{}{}
	}
	if refreshAsync(new(singleflight.Group), "full", func() (int, error) { return 0, nil }) {
		t.Fatal("refresh exceeded concurrency limit")
	}
	for range cap(refreshSlots) {
		<-refreshSlots
	}
	done := make(chan struct{})
	if !refreshAsync(new(singleflight.Group), "free", func() (int, error) { close(done); return 0, nil }) {
		t.Fatal("refresh rejected free slot")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("refresh did not run")
	}
	deadline := time.Now().Add(time.Second)
	for len(refreshSlots) > 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if len(refreshSlots) != 0 {
		t.Fatal("refresh slot was not released")
	}
}

func TestFetchRefreshReturnsStaleValueAndHonorsCapacity(t *testing.T) {
	for _, full := range []bool{false, true} {
		t.Run(fmt.Sprintf("capacity_full_%t", full), func(t *testing.T) {
			l1 := newMemoryL1()
			l1.versions["key"] = "v1"
			l1.values["key"] = entry[int]{Value: 1, ExpireAt: time.Now().Add(time.Second).UnixMilli(), DeltaMs: 1_000_000_000_000}
			c := newTestCache(t, l1, nil)
			defer c.Close()
			if full {
				for range cap(refreshSlots) {
					refreshSlots <- struct{}{}
				}
				t.Cleanup(func() {
					for range cap(refreshSlots) {
						<-refreshSlots
					}
				})
			}
			started := make(chan struct{})
			got, err := Fetch[int](context.Background(), c, "key", time.Minute, func(context.Context) (int, error) { close(started); return 2, nil })
			if err != nil || got != 1 {
				t.Fatalf("Fetch stale = %d, %v", got, err)
			}
			if full {
				select {
				case <-started:
					t.Fatal("loader ran with full refresh slots")
				default:
				}
				return
			}
			select {
			case <-started:
			case <-time.After(time.Second):
				t.Fatal("background loader did not run")
			}
			deadline := time.Now().Add(time.Second)
			for time.Now().Before(deadline) {
				value, ok := l1.Get(context.Background(), "key")
				if cached, valid := value.(entry[int]); ok && valid && cached.Value == 2 {
					return
				}
				time.Sleep(time.Millisecond)
			}
			t.Fatal("background refresh did not replace stale value")
		})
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
		defer c.Close()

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
		defer c.Close()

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
	defer c.Close()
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
	defer cache.Close()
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
	defer cache.Close()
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
