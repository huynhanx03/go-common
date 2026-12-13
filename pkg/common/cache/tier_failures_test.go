package cache

import (
	"context"
	"testing"
	"time"
)

func TestFetchDoesNotCacheWhenL1VersionCannotBeRead(t *testing.T) {
	l1 := newMemoryL1()
	l1.errors["snapshot"] = context.DeadlineExceeded
	cache := newTestCache(t, l1, nil)
	defer cache.Shutdown(context.Background())

	loaderCalls := 0
	loader := func(context.Context) (int, error) {
		loaderCalls++
		return loaderCalls, nil
	}
	for want := 1; want <= 2; want++ {
		got, err := Fetch[int](context.Background(), cache, "key", time.Minute, loader)
		if err != nil || got != want {
			t.Fatalf("Fetch() = %d, %v; want %d, nil", got, err, want)
		}
	}
	if loaderCalls != 2 {
		t.Fatalf("loader calls = %d, want 2", loaderCalls)
	}
	if len(l1.values) != 0 {
		t.Fatalf("L1 entries = %v, want none after version snapshot failures", l1.values)
	}
}

func TestFetchReturnsL2HitWithoutPromotingWhenL1VersionCannotBeRead(t *testing.T) {
	l1, l2 := newMemoryL1(), newMemoryL2()
	l1.errors["snapshot"] = context.DeadlineExceeded
	encoded, err := encodeEntry(newEntry(42, time.Minute, 0))
	if err != nil {
		t.Fatal(err)
	}
	l2.versions["key"] = "v1"
	l2.values["key"] = encoded
	cache := newTestCache(t, l1, l2)
	defer cache.Shutdown(context.Background())

	loaderCalls := 0
	got, err := Fetch[int](context.Background(), cache, "key", time.Minute, func(context.Context) (int, error) {
		loaderCalls++
		return 0, nil
	})
	if err != nil || got != 42 {
		t.Fatalf("Fetch() = %d, %v; want L2 value 42", got, err)
	}
	if loaderCalls != 0 {
		t.Fatalf("loader calls = %d, want 0 for an L2 hit", loaderCalls)
	}
	if len(l1.values) != 0 {
		t.Fatalf("L1 entries = %v, want none without a valid version", l1.values)
	}
}

func TestFetchReturnsLoadedValueWhenTierWritesFail(t *testing.T) {
	l1, l2 := newMemoryL1(), newMemoryL2()
	l1.errors["set"] = context.DeadlineExceeded
	l2.errors["set"] = context.DeadlineExceeded
	cache := newTestCache(t, l1, l2)
	defer cache.Shutdown(context.Background())

	loaderCalls := 0
	loader := func(context.Context) (int, error) {
		loaderCalls++
		return 7, nil
	}
	for range 2 {
		got, err := Fetch[int](context.Background(), cache, "key", time.Minute, loader)
		if err != nil || got != 7 {
			t.Fatalf("Fetch() = %d, %v; want 7, nil despite cache write failure", got, err)
		}
	}
	if loaderCalls != 2 {
		t.Fatalf("loader calls = %d, want 2 when both tier writes fail", loaderCalls)
	}
	if len(l1.values) != 0 || len(l2.values) != 0 {
		t.Fatalf("cache entries after failed writes = (%d, %d), want (0, 0)", len(l1.values), len(l2.values))
	}
}
