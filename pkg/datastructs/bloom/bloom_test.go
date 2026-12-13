package bloom

import (
	"encoding/json"
	"testing"
)

var (
	_ json.Marshaler   = (*Bloom)(nil)
	_ json.Unmarshaler = (*Bloom)(nil)
)

func newTestBloom(t *testing.T) *Bloom {
	t.Helper()

	filter, err := New(1_000, 0.01)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return filter
}

func TestNewRejectsInvalidConfiguration(t *testing.T) {
	for _, test := range []struct {
		name     string
		capacity uint64
		fpRate   float64
	}{
		{name: "zero capacity", capacity: 0, fpRate: 0.01},
		{name: "zero false-positive rate", capacity: 1_000, fpRate: 0},
		{name: "negative false-positive rate", capacity: 1_000, fpRate: -0.1},
		{name: "unit false-positive rate", capacity: 1_000, fpRate: 1},
		{name: "false-positive rate above one", capacity: 1_000, fpRate: 1.1},
	} {
		t.Run(test.name, func(t *testing.T) {
			if filter, err := New(test.capacity, test.fpRate); err == nil || filter != nil {
				t.Fatalf("New(%d, %g) = (%v, %v), want an error and nil filter", test.capacity, test.fpRate, filter, err)
			}
		})
	}
}

func TestMembershipAndAddIfNotHas(t *testing.T) {
	filter := newTestBloom(t)

	if filter.AddIfNotHas(123) {
		t.Fatal("first insertion reported that the hash was already present")
	}
	if !filter.Has(123) {
		t.Fatal("inserted hash is not reported present")
	}
	if !filter.AddIfNotHas(123) {
		t.Fatal("repeated insertion did not report the existing hash")
	}

	filter.Add(456)
	if !filter.Has(456) {
		t.Fatal("Add did not make its hash present")
	}
}

func TestClearForgetsInsertedHashesAndAllowsReuse(t *testing.T) {
	filter := newTestBloom(t)
	for _, hash := range []uint64{1, 42, 99, 1_000} {
		filter.Add(hash)
	}

	filter.Clear()
	for _, hash := range []uint64{1, 42, 99, 1_000} {
		if filter.Has(hash) {
			t.Errorf("hash %d remained present after Clear", hash)
		}
	}

	filter.Add(777)
	if !filter.Has(777) {
		t.Fatal("filter did not accept an insertion after Clear")
	}
}

func TestJSONRoundTripPreservesMembership(t *testing.T) {
	original := newTestBloom(t)
	for _, hash := range []uint64{0, 42, ^uint64(0)} {
		original.Add(hash)
	}

	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	var restored Bloom
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	for _, hash := range []uint64{0, 42, ^uint64(0)} {
		if !restored.Has(hash) {
			t.Errorf("hash %d was lost during JSON round trip", hash)
		}
	}
}

func TestInvalidJSONDoesNotReplaceExistingFilter(t *testing.T) {
	filter := newTestBloom(t)
	filter.Add(42)

	if err := filter.UnmarshalJSON([]byte("{")); err == nil {
		t.Fatal("UnmarshalJSON accepted malformed input")
	}
	if !filter.Has(42) {
		t.Fatal("failed unmarshal changed existing filter state")
	}
}
