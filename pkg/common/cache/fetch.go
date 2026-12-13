package cache

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"golang.org/x/sync/singleflight"

	"github.com/huynhanx03/go-common/pkg/algorithm"
	"github.com/huynhanx03/go-common/pkg/timer"
)

var refreshSlots = make(chan struct{}, maxConcurrentRefreshes)

type fetcher[T any] struct {
	cache          *Cache
	key            string
	ttl            time.Duration
	loader         func(context.Context) (T, error)
	l1Only         bool
	withoutRefresh bool
}

// FetchOption changes how one Fetch call uses the configured cache tiers.
type FetchOption struct {
	l1Only         bool
	withoutRefresh bool
}

// L1Only keeps the value in process-local memory and bypasses L2 reads and
// writes.
func L1Only() FetchOption {
	return FetchOption{l1Only: true}
}

// WithoutRefresh disables XFetch background refresh for one Fetch call.
func WithoutRefresh() FetchOption {
	return FetchOption{withoutRefresh: true}
}

// TypedCache binds a value type to a shared cache backend.
type TypedCache[T any] struct {
	cache *Cache
}

// For returns a type-safe view of a cache backend.
func For[T any](cache *Cache) *TypedCache[T] {
	return &TypedCache[T]{cache: cache}
}

// Fetch returns a cached value or loads it through the configured tiers. For
// L2, T selects decoding; []byte returns the stored payload as raw bytes.
func (c *TypedCache[T]) Fetch(ctx context.Context, key string, ttl time.Duration, loader func(context.Context) (T, error), options ...FetchOption) (T, error) {
	return fetch(ctx, c.cache, key, ttl, loader, options...)
}

// Fetch is the generic-function form of TypedCache.Fetch.
func Fetch[T any](ctx context.Context, c *Cache, key string, ttl time.Duration, loader func(context.Context) (T, error), options ...FetchOption) (T, error) {
	return fetch(ctx, c, key, ttl, loader, options...)
}

func fetch[T any](ctx context.Context, c *Cache, key string, ttl time.Duration, loader func(context.Context) (T, error), options ...FetchOption) (T, error) {
	var zero T
	if key == "" || len(key) > MaxKeyBytes || ttl <= 0 {
		return zero, ErrInvalidConfig
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	var fetchOptions FetchOption
	for _, option := range options {
		fetchOptions.l1Only = fetchOptions.l1Only || option.l1Only
		fetchOptions.withoutRefresh = fetchOptions.withoutRefresh || option.withoutRefresh
	}
	return (&fetcher[T]{
		cache:          c,
		key:            key,
		ttl:            ttl,
		loader:         loader,
		l1Only:         fetchOptions.l1Only,
		withoutRefresh: fetchOptions.withoutRefresh,
	}).run(ctx)
}

func (f *fetcher[T]) run(ctx context.Context) (T, error) {
	var zero T
	ctx, span := otel.Tracer("go-common/cache").Start(ctx, cacheFetchSpanName)
	defer span.End()
	setCacheString(ctx, cacheKeyAttribute, f.key)
	setCacheString(ctx, "cache.operation", "fetch")
	if f.cache.tiers.l1 == nil {
		setCacheString(ctx, "cache.l1.result", "disabled")
	}
	if f.l1Only || f.cache.tiers.l2 == nil {
		setCacheString(ctx, "cache.l2.result", "disabled")
	}

	if value, ok := f.read(ctx); ok {
		setCacheString(ctx, "cache.result", "hit")
		if !f.withoutRefresh && value.shouldRefresh() {
			started := f.cache.startRefresh(&f.cache.sf, f.key, ctx, func(refreshCtx context.Context) (any, error) {
				return f.load(refreshCtx)
			})
			if started {
				setCacheBool(ctx, "cache.refresh.scheduled", true)
			}
		}
		return value.Value, nil
	}
	if f.readNegative(ctx) {
		setCacheString(ctx, "cache.result", "negative_hit")
		return zero, ErrNotFound
	}
	setCacheString(ctx, "cache.result", "miss")
	value, err := doTypedContext(ctx, f.singleflight(), f.key, func() (T, error) {
		if value, ok := f.read(ctx); ok {
			return value.Value, nil
		}
		if f.readNegative(ctx) {
			return zero, ErrNotFound
		}
		return f.load(ctx)
	})
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			setCacheString(ctx, "cache.result", "error")
			if span.IsRecording() && ctx.Err() == nil {
				span.SetAttributes(attribute.String("error.type", fmt.Sprintf("%T", err)))
				span.SetStatus(codes.Error, "cache fetch failed")
			}
		}
		return zero, err
	}
	return value, nil
}

func (f *fetcher[T]) read(ctx context.Context) (entry[T], bool) {
	if value, ok := f.cache.tiers.getL1(ctx, f.key); ok {
		if cached, valid := value.(entry[T]); valid && !cached.Negative && time.Until(time.UnixMilli(cached.ExpireAt)) > 0 {
			setCacheString(ctx, "cache.l1.result", "hit")
			setCacheString(ctx, "cache.l2.result", "skipped")
			setCacheString(ctx, "cache.hit_tier", "L1")
			setCacheString(ctx, "cache.result", "hit")
			return cached, true
		}
	}
	if f.cache.tiers.l1 != nil {
		setCacheString(ctx, "cache.l1.result", "miss")
	}
	if f.l1Only {
		setCacheString(ctx, "cache.l2.result", "disabled")
		return entry[T]{}, false
	}
	if f.cache.tiers.l2 == nil {
		setCacheString(ctx, "cache.l2.result", "disabled")
		return entry[T]{}, false
	}

	data, l1Version, found := f.cache.tiers.getL2ForPromotion(ctx, f.key, f.key, operationL2Get)
	if !found {
		return entry[T]{}, false
	}
	cached, err := decodeEntry[T](data)
	if err != nil {
		setCacheString(ctx, "cache.l2.result", "invalid")
		f.cache.tiers.reportError(ctx, operationL2Decode, err)
		return entry[T]{}, false
	}
	remaining := time.Until(time.UnixMilli(cached.ExpireAt))
	if remaining <= 0 {
		setCacheString(ctx, "cache.l2.result", "expired")
		return entry[T]{}, false
	}
	f.cache.tiers.setL1(ctx, f.key, f.key, cached, remaining, l1Version, operationL1Promote)
	setCacheString(ctx, "cache.l2.result", "hit")
	setCacheString(ctx, "cache.hit_tier", "L2")
	setCacheString(ctx, "cache.result", "hit")
	return cached, true
}

func (f *fetcher[T]) readNegative(ctx context.Context) bool {
	negativeKey := f.key + NegativeKeySuffix
	if f.cache.tiers.l1 != nil {
		if _, ok := f.cache.tiers.getL1(ctx, negativeKey); ok {
			setCacheString(ctx, "cache.negative.result", "hit")
			setCacheString(ctx, "cache.negative.l1.result", "hit")
			setCacheString(ctx, "cache.negative.hit_tier", "L1")
			setCacheString(ctx, "cache.result", "negative_hit")
			return true
		}
		setCacheString(ctx, "cache.negative.l1.result", "miss")
	} else {
		setCacheString(ctx, "cache.negative.l1.result", "disabled")
	}
	if f.l1Only {
		setCacheString(ctx, "cache.negative.l2.result", "disabled")
		return false
	}
	if f.cache.tiers.l2 == nil {
		setCacheString(ctx, "cache.negative.l2.result", "disabled")
		return false
	}

	data, l1Version, found := f.cache.tiers.getL2ForPromotion(ctx, f.key, negativeKey, operationL2GetNegative)
	if !found {
		return false
	}
	expiresAt, err := decodeNegativeEntry(data)
	if err != nil {
		setCacheString(ctx, "cache.negative.l2.result", "invalid")
		f.cache.tiers.reportError(ctx, operationL2DecodeNegative, err)
		return false
	}
	remaining := time.Until(expiresAt)
	if remaining <= 0 {
		setCacheString(ctx, "cache.negative.l2.result", "expired")
		return false
	}
	f.cache.tiers.setL1(ctx, f.key, negativeKey, entry[struct{}]{ExpireAt: expiresAt.UnixMilli(), Negative: true}, remaining, l1Version, operationL1PromoteNegative)
	setCacheString(ctx, "cache.negative.l2.result", "hit")
	setCacheString(ctx, "cache.negative.hit_tier", "L2")
	setCacheString(ctx, "cache.negative.result", "hit")
	setCacheString(ctx, "cache.result", "negative_hit")
	return true
}

func (f *fetcher[T]) load(ctx context.Context) (T, error) {
	var zero T
	versions := tierVersions{l1: f.cache.tiers.snapshotL1(ctx, f.key)}
	if !f.l1Only {
		versions.l2 = f.cache.tiers.snapshotL2(ctx, f.key)
	}

	started := time.Now()
	setCacheBool(ctx, "cache.loader.executed", true)
	if span := trace.SpanFromContext(ctx); span.IsRecording() {
		span.AddEvent("cache.loader.started")
	}
	value, err := f.loader(ctx)
	if ctx.Err() != nil {
		return zero, ctx.Err()
	}
	switch {
	case err == nil:
		setCacheString(ctx, "cache.loader.result", "success")
		setCacheString(ctx, "cache.result", "miss")
		f.store(ctx, value, time.Since(started), versions)
	case errors.Is(err, ErrNotFound):
		setCacheString(ctx, "cache.loader.result", "not_found")
		setCacheString(ctx, "cache.result", "not_found")
		f.cache.tiers.storeNegative(ctx, f.key, jitterTTL(NegativeTTL), versions)
	default:
		setCacheString(ctx, "cache.loader.result", "error")
		setCacheString(ctx, "cache.result", "error")
	}
	return value, err
}

func setCacheString(ctx context.Context, key, value string) {
	span := trace.SpanFromContext(ctx)
	if span.IsRecording() {
		span.SetAttributes(attribute.String(key, value))
	}
}

func setCacheBool(ctx context.Context, key string, value bool) {
	span := trace.SpanFromContext(ctx)
	if span.IsRecording() {
		span.SetAttributes(attribute.Bool(key, value))
	}
}

func (f *fetcher[T]) store(ctx context.Context, value T, loadTime time.Duration, versions tierVersions) {
	ttl := jitterTTL(f.ttl)
	cached := newEntry(value, ttl, loadTime)
	f.cache.tiers.setL1(ctx, f.key, f.key, cached, ttl, versions.l1, operationL1Set)
	storeEntryL2(ctx, f.cache.tiers, f.key, cached, ttl, versions.l2)
}

func (f *fetcher[T]) singleflight() *singleflight.Group {
	if f.l1Only {
		return &f.cache.l1sf
	}
	return &f.cache.sf
}

func doTypedContext[T any](ctx context.Context, sf *singleflight.Group, key string, fn func() (T, error)) (T, error) {
	result := sf.DoChan(key, func() (any, error) { return fn() })
	select {
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	case outcome := <-result:
		if outcome.Err != nil {
			var zero T
			return zero, outcome.Err
		}
		return outcome.Val.(T), nil
	}
}

func detachedContext(ctx context.Context) (context.Context, context.CancelFunc) {
	detached := context.WithoutCancel(ctx)
	if deadline, ok := ctx.Deadline(); ok {
		return context.WithDeadline(detached, deadline)
	}
	return detached, func() {}
}

func refreshAsync[T any](sf *singleflight.Group, key string, load func() (T, error)) bool {
	if !reserveRefreshSlot() {
		return false
	}
	launchRefresh(sf, key, func() (any, error) { return load() }, nil)
	return true
}

func reserveRefreshSlot() bool {
	select {
	case refreshSlots <- struct{}{}:
		return true
	default:
		return false
	}
}

func launchRefresh(sf *singleflight.Group, key string, load func() (any, error), done func()) {
	go func() {
		defer func() {
			<-refreshSlots
			if done != nil {
				done()
			}
		}()
		_, _, _ = sf.Do(key+refreshKeySuffix, load)
	}()
}

func jitterTTL(ttl time.Duration) time.Duration {
	if ttl <= 0 {
		return ttl
	}
	return timer.JitterDuration(ttl, cacheTTLJitterFraction, rand.Float64())
}

func (e entry[T]) shouldRefresh() bool {
	return algorithm.XFetchShouldRefresh(
		time.UnixMilli(e.ExpireAt),
		timer.ToDurationMs(e.DeltaMs),
		xfetchBeta,
	)
}
