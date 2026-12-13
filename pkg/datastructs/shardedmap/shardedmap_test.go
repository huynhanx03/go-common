package shardedmap_test

import (
	"fmt"
	"sync"
	"testing"

	"github.com/huynhanx03/go-common/pkg/datastructs/shardedmap"
)

func simpleHash(key string) uint64 {
	var hash uint64
	for i := 0; i < len(key); i++ {
		hash = hash*31 + uint64(key[i])
	}
	return hash
}

func TestMapOperationsMatchReferenceState(t *testing.T) {
	mapUnderTest := shardedmap.New[string, int](17, simpleHash)
	knownKeys := []string{"", "a", "b", "missing"}
	want := map[string]int{}
	steps := []struct {
		name  string
		apply func()
	}{
		{
			name: "insert including zero value",
			apply: func() {
				mapUnderTest.Set("a", 1)
				mapUnderTest.Set("b", 0)
				want["a"], want["b"] = 1, 0
			},
		},
		{
			name: "update existing key",
			apply: func() {
				mapUnderTest.Set("a", 2)
				want["a"] = 2
			},
		},
		{
			name:  "delete missing key",
			apply: func() { mapUnderTest.Del("missing") },
		},
		{
			name: "delete existing key",
			apply: func() {
				mapUnderTest.Del("a")
				delete(want, "a")
			},
		},
		{
			name: "clear and reuse",
			apply: func() {
				mapUnderTest.Clear()
				clear(want)
				mapUnderTest.Set("", 9)
				want[""] = 9
			},
		},
	}

	for _, step := range steps {
		t.Run(step.name, func(t *testing.T) {
			step.apply()
			if got := mapUnderTest.Len(); got != len(want) {
				t.Fatalf("Len() = %d, want %d", got, len(want))
			}
			for _, key := range knownKeys {
				got, ok := mapUnderTest.Get(key)
				wantValue, wantOK := want[key]
				if ok != wantOK || got != wantValue {
					t.Errorf("Get(%q) = (%d, %t), want (%d, %t)", key, got, ok, wantValue, wantOK)
				}
			}
		})
	}
}

func TestDoVisitsEveryStoredPairOnce(t *testing.T) {
	mapUnderTest := shardedmap.New[string, int](8, simpleHash)
	want := map[string]int{"a": 1, "b": 2, "c": 3}
	for key, value := range want {
		mapUnderTest.Set(key, value)
	}

	visited := make(map[string]int)
	mapUnderTest.Do(func(key string, value int) {
		if _, duplicate := visited[key]; duplicate {
			t.Errorf("Do visited key %q more than once", key)
		}
		visited[key] = value
	})
	if len(visited) != len(want) {
		t.Fatalf("Do visited %d pairs, want %d", len(visited), len(want))
	}
	for key, wantValue := range want {
		if got := visited[key]; got != wantValue {
			t.Errorf("Do visited %q with value %d, want %d", key, got, wantValue)
		}
	}
}

func TestConcurrentOperationsPreserveDisjointEntries(t *testing.T) {
	const workers, entriesPerWorker = 16, 256
	mapUnderTest := shardedmap.New[int, string](32, func(key int) uint64 { return uint64(key) })
	start := make(chan struct{})
	errors := make(chan error, workers)
	var group sync.WaitGroup

	for worker := range workers {
		group.Add(1)
		go func(worker int) {
			defer group.Done()
			<-start
			for entry := range entriesPerWorker {
				key := worker*entriesPerWorker + entry
				want := fmt.Sprintf("worker-%d-entry-%d", worker, entry)
				mapUnderTest.Set(key, want)
				if got, ok := mapUnderTest.Get(key); !ok || got != want {
					errors <- fmt.Errorf("Get(%d) = (%q, %t), want (%q, true)", key, got, ok, want)
					return
				}
			}
		}(worker)
	}

	close(start)
	group.Wait()
	close(errors)
	for err := range errors {
		t.Error(err)
	}
	if got, want := mapUnderTest.Len(), workers*entriesPerWorker; got != want {
		t.Fatalf("Len() after concurrent inserts = %d, want %d", got, want)
	}
}
