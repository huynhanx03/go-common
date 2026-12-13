package money

import (
	"errors"
	"math"
	"math/big"
	"testing"
)

func TestSplitPreservesTotalAndDistributesRemainderInOrder(t *testing.T) {
	cases := []struct {
		name   string
		amount int64
		parts  int
		want   []int64
	}{
		{name: "positive-remainder", amount: 10, parts: 3, want: []int64{4, 3, 3}},
		{name: "amount-smaller-than-recipient-count", amount: 1, parts: 3, want: []int64{1, 0, 0}},
		{name: "negative-remainder", amount: -10, parts: 3, want: []int64{-4, -3, -3}},
		{name: "one-negative-unit", amount: -1, parts: 3, want: []int64{-1, 0, 0}},
		{name: "zero-amount", amount: 0, parts: 4, want: []int64{0, 0, 0, 0}},
		{name: "one-recipient-minimum", amount: math.MinInt64, parts: 1, want: []int64{math.MinInt64}},
		{name: "minimum-int64-with-remainder", amount: math.MinInt64, parts: 3, want: []int64{-3074457345618258603, -3074457345618258603, -3074457345618258602}},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got, err := Split(New(test.amount, "USD"), test.parts)
			if err != nil {
				t.Fatalf("Split() error = %v", err)
			}
			if len(got) != len(test.want) {
				t.Fatalf("Split() returned %d shares, want %d", len(got), len(test.want))
			}

			sum := new(big.Int)
			for index, share := range got {
				if share != New(test.want[index], "USD") {
					t.Errorf("share[%d] = %v, want %d USD", index, share, test.want[index])
				}
				sum.Add(sum, big.NewInt(share.Amount))
			}
			if sum.Cmp(big.NewInt(test.amount)) != 0 {
				t.Errorf("shares total = %s, want %d", sum, test.amount)
			}
			for index := 1; index < len(got); index++ {
				difference := new(big.Int).Sub(big.NewInt(got[index-1].Amount), big.NewInt(got[index].Amount))
				if difference.Abs(difference).Cmp(big.NewInt(1)) > 0 {
					t.Errorf("shares at %d and %d differ by more than one minor unit", index-1, index)
				}
			}
		})
	}
}

func TestSplitRejectsInvalidPartCount(t *testing.T) {
	for _, parts := range []int{0, -1} {
		t.Run(big.NewInt(int64(parts)).String(), func(t *testing.T) {
			got, err := Split(New(10, "USD"), parts)
			if !errors.Is(err, ErrInvalidPartCount) || got != nil {
				t.Fatalf("Split() = (%v, %v), want nil and ErrInvalidPartCount", got, err)
			}
		})
	}
}

func TestSplitRejectsInvalidCurrency(t *testing.T) {
	got, err := Split(New(10, " US"), 2)
	if !errors.Is(err, ErrInvalidCurrency) || got != nil {
		t.Fatalf("Split() = (%v, %v), want nil and ErrInvalidCurrency", got, err)
	}
}

func FuzzSplitPreservesAmountAndBalancedShares(f *testing.F) {
	f.Add(int64(10), uint8(3))
	f.Add(int64(-10), uint8(3))
	f.Add(int64(math.MinInt64), uint8(3))
	f.Fuzz(func(t *testing.T, amount int64, encodedParts uint8) {
		parts := int(encodedParts%32) + 1
		shares, err := Split(New(amount, "USD"), parts)
		if err != nil {
			t.Fatalf("Split() error = %v", err)
		}
		if len(shares) != parts {
			t.Fatalf("Split() returned %d shares, want %d", len(shares), parts)
		}

		total := new(big.Int)
		for index, share := range shares {
			if share.Currency != "USD" {
				t.Errorf("share[%d] currency = %q, want USD", index, share.Currency)
			}
			total.Add(total, big.NewInt(share.Amount))
			if index == 0 {
				continue
			}
			difference := new(big.Int).Sub(big.NewInt(shares[index-1].Amount), big.NewInt(share.Amount))
			if difference.Abs(difference).Cmp(big.NewInt(1)) > 0 {
				t.Errorf("shares at %d and %d differ by more than one minor unit", index-1, index)
			}
		}
		if total.Cmp(big.NewInt(amount)) != 0 {
			t.Errorf("shares total = %s, want %d", total, amount)
		}
	})
}
