package btree

import (
	"io"
	"math"
	"testing"
)

// Interface compliance check - Tree.Close() follows io.Closer pattern
var _ io.Closer = (*Tree)(nil)

// =============================================================================
// Reset Tests
// =============================================================================

func TestReset_ClearsData(t *testing.T) {
	tree := NewTree()
	defer tree.Close()

	// Insert data
	tree.Set(100, 200)
	if tree.Get(100) != 200 {
		t.Fatal("Set/Get failed before reset")
	}

	// Reset should clear
	tree.Reset()

	// Key should no longer exist (returns 0)
	if got := tree.Get(100); got != 0 {
		t.Errorf("after Reset, Get(100) = %d, want 0", got)
	}
}

// =============================================================================
// Close Tests
// =============================================================================

func TestClose_NilTree(t *testing.T) {
	var tree *Tree
	err := tree.Close()
	if err != nil {
		t.Errorf("nil.Close() = %v, want nil", err)
	}
}

func TestClose_AfterOperations(t *testing.T) {
	tree := NewTree()
	for i := uint64(1); i <= 50; i++ {
		tree.Set(i, i*10)
	}
	tree.DeleteBelow(25)

	err := tree.Close()
	if err != nil {
		t.Errorf("Close() after operations = %v, want nil", err)
	}
}

// =============================================================================
// Stats Tests
// =============================================================================

func TestStats(t *testing.T) {
	tree := NewTree()
	defer tree.Close()

	stats := tree.Stats()
	if stats.PageSize <= 0 || stats.NumPages < 1 {
		t.Fatalf("fresh tree has invalid page dimensions: %+v", stats)
	}
	if stats.NumLeafKeys != 1 {
		t.Errorf("fresh tree NumLeafKeys = %d, want 1", stats.NumLeafKeys)
	}
	if stats.Bytes != stats.NumPages*stats.PageSize || stats.Allocated < stats.Bytes {
		t.Errorf("fresh tree storage stats are inconsistent: %+v", stats)
	}
}

func TestStats_AfterInsertions(t *testing.T) {
	tree := NewTree()
	defer tree.Close()

	// Insert 10 keys.
	const numKeys = 10
	for i := uint64(1); i <= numKeys; i++ {
		tree.Set(i, i*100)
	}

	stats := tree.Stats()
	// 10 user keys + 1 sentinel
	if stats.NumLeafKeys != 11 {
		t.Errorf("NumLeafKeys = %d, want 11", stats.NumLeafKeys)
	}
}

func TestStats_AfterDeleteBelow(t *testing.T) {
	tree := NewTree()
	defer tree.Close()

	// Insert keys with values 1-10
	for i := uint64(1); i <= 10; i++ {
		tree.Set(i, i) // value = i
	}

	statsBefore := tree.Stats()

	// Delete entries with value < 5
	tree.DeleteBelow(5)

	statsAfter := tree.Stats()
	if statsAfter.NumLeafKeys != 7 || statsAfter.NumLeafKeys >= statsBefore.NumLeafKeys {
		t.Errorf("NumLeafKeys after DeleteBelow(5) = %d, want 7", statsAfter.NumLeafKeys)
	}
}

// =============================================================================
// Set Tests
// =============================================================================

func TestSet(t *testing.T) {
	tests := []struct {
		name string
		key  uint64
		val  uint64
	}{
		{"simple_set", 100, 200},
		{"min_valid_key", 1, 999},
		{"large_key", math.MaxUint64 - 2, 12345},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tree := NewTree()
			defer tree.Close()

			tree.Set(tt.key, tt.val)
			if got := tree.Get(tt.key); got != tt.val {
				t.Errorf("Get(%d) = %d, want %d", tt.key, got, tt.val)
			}
		})
	}
}

func TestSet_Update(t *testing.T) {
	tree := NewTree()
	defer tree.Close()

	tree.Set(100, 200)
	tree.Set(100, 300) // Update

	if got := tree.Get(100); got != 300 {
		t.Errorf("after update, Get(100) = %d, want 300", got)
	}
}

func TestSet_PanicOnZero(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Error("Set(0, v) should panic")
		}
	}()

	tree := NewTree()
	defer tree.Close()
	tree.Set(0, 100)
}

func TestSet_PanicOnMaxUint64(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Error("Set(MaxUint64, v) should panic")
		}
	}()

	tree := NewTree()
	defer tree.Close()
	tree.Set(math.MaxUint64, 100)
}

func TestSet_NodeSplit(t *testing.T) {
	tree := NewTree()
	defer tree.Close()

	// Insert enough keys to trigger node splits
	// maxKeys is (4096/16) - 1 = 255
	numKeys := 300
	for i := 1; i <= numKeys; i++ {
		tree.Set(uint64(i), uint64(i*10))
	}

	// Verify all keys are accessible
	for i := 1; i <= numKeys; i++ {
		if got := tree.Get(uint64(i)); got != uint64(i*10) {
			t.Errorf("Get(%d) = %d, want %d", i, got, i*10)
		}
	}

	stats := tree.Stats()
	if stats.NumPages <= 1 {
		t.Errorf("NumPages = %d, expected > 1 after splits", stats.NumPages)
	}
}

func TestSet_RootSplit(t *testing.T) {
	tree := NewTree()
	defer tree.Close()

	// Fill enough leaf nodes to split the root and create a second internal level.
	const numKeys = 35_000
	for i := 1; i <= numKeys; i++ {
		tree.Set(uint64(i), uint64(i*10))
	}

	// Verify structure is correct
	for i := 1; i <= numKeys; i++ {
		if got := tree.Get(uint64(i)); got != uint64(i*10) {
			t.Errorf("after root split, Get(%d) = %d, want %d", i, got, i*10)
		}
	}

	stats := tree.Stats()
	if stats.NumLeafKeys != numKeys+1 { // +1 for sentinel
		t.Errorf("NumLeafKeys = %d, want %d", stats.NumLeafKeys, numKeys+1)
	}
}

// =============================================================================
// Get Tests
// =============================================================================

func TestGet(t *testing.T) {
	tree := NewTree()
	defer tree.Close()

	tree.Set(100, 200)

	tests := []struct {
		name string
		key  uint64
		want uint64
	}{
		{"existing_key", 100, 200},
		{"nonexistent_key", 999, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tree.Get(tt.key); got != tt.want {
				t.Errorf("Get(%d) = %d, want %d", tt.key, got, tt.want)
			}
		})
	}
}

func TestGet_Boundary(t *testing.T) {
	tree := NewTree()
	defer tree.Close()

	tree.Set(1, 111)
	tree.Set(math.MaxUint64-2, 222)

	if got := tree.Get(1); got != 111 {
		t.Errorf("Get(1) = %d, want 111", got)
	}
	if got := tree.Get(math.MaxUint64 - 2); got != 222 {
		t.Errorf("Get(MaxUint64-2) = %d, want 222", got)
	}
}

func TestGet_PanicOnZero(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Error("Get(0) should panic")
		}
	}()

	tree := NewTree()
	defer tree.Close()
	tree.Get(0)
}

func TestGet_PanicOnMaxUint64(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Error("Get(MaxUint64) should panic")
		}
	}()

	tree := NewTree()
	defer tree.Close()
	tree.Get(math.MaxUint64)
}

func TestGet_EmptyTree(t *testing.T) {
	tree := NewTree()
	defer tree.Close()

	// Get on fresh tree (no user keys)
	if got := tree.Get(100); got != 0 {
		t.Errorf("Get on empty tree = %d, want 0", got)
	}
}

// =============================================================================
// Iterate Tests
// =============================================================================

func TestIterate_EmptyTree(t *testing.T) {
	tree := NewTree()
	defer tree.Close()

	count := 0
	tree.Iterate(func(n node) {
		count++
	})

	if want := tree.Stats().NumPages; count != want {
		t.Errorf("Iterate on an empty tree visited %d nodes, want %d allocated pages", count, want)
	}
}

func TestIterate_CountsNodes(t *testing.T) {
	tree := NewTree()
	defer tree.Close()

	for i := uint64(1); i <= 300; i++ {
		tree.Set(i, i)
	}

	leafCount := 0
	internalCount := 0
	tree.Iterate(func(n node) {
		if n.isLeaf() {
			leafCount++
		} else {
			internalCount++
		}
	})

	stats := tree.Stats()
	totalNodes := leafCount + internalCount
	if totalNodes != stats.NumPages {
		t.Errorf("Iterate count = %d, Stats.NumPages = %d", totalNodes, stats.NumPages)
	}
}

// =============================================================================
// IterateKV Tests
// =============================================================================

func TestIterateKV(t *testing.T) {
	tree := NewTree()
	defer tree.Close()

	const numKeys = 300
	for i := uint64(1); i <= numKeys; i++ {
		tree.Set(i, i*100)
	}

	visited := make(map[uint64]uint64)
	tree.IterateKV(func(key, val uint64) uint64 {
		visited[key] = val
		return 0 // no update
	})

	if len(visited) != numKeys {
		t.Fatalf("IterateKV visited %d keys, want %d", len(visited), numKeys)
	}
	for i := uint64(1); i <= numKeys; i++ {
		if v, ok := visited[i]; !ok {
			t.Errorf("key %d not visited", i)
		} else if v != i*100 {
			t.Errorf("visited[%d] = %d, want %d", i, v, i*100)
		}
		if got := tree.Get(i); got != i*100 {
			t.Errorf("IterateKV with zero updates changed key %d to %d", i, got)
		}
	}
}

func TestIterateKV_Update(t *testing.T) {
	tree := NewTree()
	defer tree.Close()

	tree.Set(100, 1000)

	// Update value via IterateKV
	tree.IterateKV(func(key, val uint64) uint64 {
		if key == 100 {
			return 2000 // new value
		}
		return 0 // no update
	})

	if got := tree.Get(100); got != 2000 {
		t.Errorf("after IterateKV update, Get(100) = %d, want 2000", got)
	}
}

// =============================================================================
// DeleteBelow Tests
// =============================================================================

func TestDeleteBelow(t *testing.T) {
	tree := NewTree()
	defer tree.Close()

	// Insert with values as timestamps
	tree.Set(1, 100) // value 100
	tree.Set(2, 200) // value 200
	tree.Set(3, 300) // value 300

	// Delete entries with value < 200
	tree.DeleteBelow(200)

	if got := tree.Get(1); got != 0 {
		t.Errorf("after DeleteBelow(200), Get(1) = %d, want 0", got)
	}
	if got := tree.Get(2); got != 200 {
		t.Errorf("after DeleteBelow(200), Get(2) = %d, want 200", got)
	}
	if got := tree.Get(3); got != 300 {
		t.Errorf("after DeleteBelow(200), Get(3) = %d, want 300", got)
	}
}

func TestDeleteBelow_Zero(t *testing.T) {
	tree := NewTree()
	defer tree.Close()

	tree.Set(1, 100)
	tree.Set(2, 200)

	statsBefore := tree.Stats()

	// DeleteBelow(0) should delete nothing (no values < 0)
	tree.DeleteBelow(0)

	statsAfter := tree.Stats()
	if statsAfter.NumLeafKeys != statsBefore.NumLeafKeys {
		t.Errorf("DeleteBelow(0) changed NumLeafKeys from %d to %d",
			statsBefore.NumLeafKeys, statsAfter.NumLeafKeys)
	}
}

func TestDeleteBelow_EmptyTree(t *testing.T) {
	tree := NewTree()
	defer tree.Close()

	tree.DeleteBelow(100)
	if got := tree.Stats().NumLeafKeys; got != 1 {
		t.Fatalf("NumLeafKeys after deleting from an empty tree = %d, want 1 sentinel", got)
	}
}

func TestDeleteBelow_AllExpired(t *testing.T) {
	tree := NewTree()
	defer tree.Close()

	for i := uint64(1); i <= 10; i++ {
		tree.Set(i, i) // values 1-10
	}

	// Delete all (values < 999)
	tree.DeleteBelow(999)

	// All user keys should be gone
	for i := uint64(1); i <= 10; i++ {
		if got := tree.Get(i); got != 0 {
			t.Errorf("after DeleteBelow(999), Get(%d) = %d, want 0", i, got)
		}
	}
	if got := tree.Stats().NumLeafKeys; got != 1 {
		t.Fatalf("NumLeafKeys after deleting all user keys = %d, want 1 sentinel", got)
	}
}

func TestDeleteBelow_NoneExpired(t *testing.T) {
	tree := NewTree()
	defer tree.Close()

	for i := uint64(1); i <= 10; i++ {
		tree.Set(i, 1000+i) // values 1001-1010
	}

	statsBefore := tree.Stats()

	// Delete none (values < 100, but all values are > 1000)
	tree.DeleteBelow(100)

	statsAfter := tree.Stats()
	if statsAfter.NumLeafKeys != statsBefore.NumLeafKeys {
		t.Errorf("DeleteBelow with none expired changed NumLeafKeys from %d to %d",
			statsBefore.NumLeafKeys, statsAfter.NumLeafKeys)
	}
}

func TestDeleteBelowReusesReclaimedPagesAndPreservesSurvivors(t *testing.T) {
	tree := NewTree()
	defer tree.Close()

	const lastKey = uint64(500)
	for i := uint64(1); i <= 500; i++ {
		tree.Set(i, i)
	}
	statsBefore := tree.Stats()
	tree.DeleteBelow(250)
	statsAfter := tree.Stats()
	if statsAfter.NumPagesFree <= statsBefore.NumPagesFree {
		t.Fatalf("DeleteBelow reclaimed no pages: before=%+v after=%+v", statsBefore, statsAfter)
	}
	for key := uint64(1); key < 250; key++ {
		if got := tree.Get(key); got != 0 {
			t.Fatalf("expired key %d has value %d", key, got)
		}
	}
	for key := uint64(250); key <= lastKey; key++ {
		if got := tree.Get(key); got != key {
			t.Fatalf("surviving key %d has value %d", key, got)
		}
	}

	for key := lastKey + 1; key <= lastKey+250; key++ {
		tree.Set(key, key)
	}
	if got := tree.Stats().NumPagesFree; got >= statsAfter.NumPagesFree {
		t.Fatalf("new inserts did not reuse reclaimed pages: free pages before=%d after=%d", statsAfter.NumPagesFree, got)
	}
	for key := lastKey + 1; key <= lastKey+250; key++ {
		if got := tree.Get(key); got != key {
			t.Fatalf("reused page lost key %d: got %d", key, got)
		}
	}
}

func TestDeleteBelowUsesValuesWhenPruningSubtrees(t *testing.T) {
	tree := NewTree()
	defer tree.Close()

	for key := uint64(1); key <= 600; key++ {
		tree.Set(key, 10_000+key)
	}
	if got := tree.Stats().NumPages; got <= 1 {
		t.Fatalf("insertions created %d pages, want a multi-level tree", got)
	}

	const threshold = uint64(10_300)
	tree.DeleteBelow(threshold)

	for key := uint64(1); key <= 600; key++ {
		want := uint64(0)
		if value := 10_000 + key; value >= threshold {
			want = value
		}
		if got := tree.Get(key); got != want {
			t.Fatalf("Get(%d) after DeleteBelow(%d) = %d, want %d", key, threshold, got, want)
		}
	}
}

// =============================================================================
// Integration Tests
// =============================================================================

func TestIntegration_ResetAndReuse(t *testing.T) {
	tree := NewTree()
	defer tree.Close()

	// First use
	for i := uint64(1); i <= 50; i++ {
		tree.Set(i, i*100)
	}

	tree.Reset()

	// Second use - should work fine
	for i := uint64(100); i <= 150; i++ {
		tree.Set(i, i*200)
	}

	// Old keys should not exist
	for i := uint64(1); i <= 50; i++ {
		if got := tree.Get(i); got != 0 {
			t.Errorf("old key Get(%d) = %d, want 0", i, got)
		}
	}

	// New keys should exist
	for i := uint64(100); i <= 150; i++ {
		if got := tree.Get(i); got != i*200 {
			t.Errorf("new key Get(%d) = %d, want %d", i, got, i*200)
		}
	}
}
