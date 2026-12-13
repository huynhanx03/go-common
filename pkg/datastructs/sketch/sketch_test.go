package sketch

import "testing"

func TestEstimateTracksAndSaturatesFrequency(t *testing.T) {
	sketch := New(1_024)
	for range 7 {
		sketch.Increment(42)
	}
	if got := sketch.Estimate(42); got != 7 {
		t.Fatalf("Estimate(42) = %d after seven increments, want 7", got)
	}

	for range 20 {
		sketch.Increment(99)
	}
	if got := sketch.Estimate(99); got != maxCount {
		t.Fatalf("Estimate(99) = %d after saturation, want %d", got, maxCount)
	}
}

func TestResetHalvesFrequenciesAndClearRemovesThem(t *testing.T) {
	sketch := New(1_024)
	for range 8 {
		sketch.Increment(123)
	}
	sketch.Reset()
	if got := sketch.Estimate(123); got != 4 {
		t.Fatalf("Estimate(123) after Reset = %d, want 4", got)
	}

	sketch.Clear()
	if got := sketch.Estimate(123); got != 0 {
		t.Fatalf("Estimate(123) after Clear = %d, want 0", got)
	}
}

func TestMinimumAcceptedCounterSizesSupportUpdates(t *testing.T) {
	for _, test := range []struct {
		name string
		size int64
	}{
		{name: "one", size: 1},
		{name: "zero", size: 0},
		{name: "negative", size: -1},
	} {
		t.Run(test.name, func(t *testing.T) {
			sketch := New(test.size)
			defer func() {
				if recovered := recover(); recovered != nil {
					t.Fatalf("Increment panicked for New(%d): %v", test.size, recovered)
				}
			}()

			sketch.Increment(42)
			if got := sketch.Estimate(42); got != 1 {
				t.Fatalf("Estimate(42) for New(%d) = %d, want 1", test.size, got)
			}
		})
	}
}
