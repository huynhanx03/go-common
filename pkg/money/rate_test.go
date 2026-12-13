package money

import (
	"errors"
	"math"
	"testing"
)

func TestApplyRateCalculatesInvoiceFeeAndTotal(t *testing.T) {
	fee, err := ApplyRate(New(125_000, "VND"), 25, 1000, HalfEven)
	if err != nil || fee != New(3_125, "VND") {
		t.Fatalf("ApplyRate() = (%v, %v), want (3125 VND, nil)", fee, err)
	}

	total, err := Add(New(125_000, "VND"), fee)
	if err != nil || total != New(128_125, "VND") {
		t.Fatalf("Add() = (%v, %v), want (128125 VND, nil)", total, err)
	}
}

func TestApplyRateRoundsSignedTies(t *testing.T) {
	cases := []struct {
		name      string
		amount    int64
		numerator int64
		mode      RoundingMode
		want      int64
	}{
		{name: "half-even-positive-odd-tie", amount: 5, numerator: 1, mode: HalfEven, want: 2},
		{name: "half-even-positive-even-tie", amount: 7, numerator: 1, mode: HalfEven, want: 4},
		{name: "half-even-negative-odd-tie", amount: -5, numerator: 1, mode: HalfEven, want: -2},
		{name: "half-even-negative-even-tie", amount: -7, numerator: 1, mode: HalfEven, want: -4},
		{name: "half-away-positive-tie", amount: 5, numerator: 1, mode: HalfAwayFromZero, want: 3},
		{name: "half-away-negative-tie", amount: -5, numerator: 1, mode: HalfAwayFromZero, want: -3},
		{name: "negative-rate", amount: 5, numerator: -1, mode: HalfAwayFromZero, want: -3},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got, err := ApplyRate(New(test.amount, "USD"), test.numerator, 2, test.mode)
			if err != nil || got != New(test.want, "USD") {
				t.Fatalf("ApplyRate() = (%v, %v), want (%d USD, nil)", got, err, test.want)
			}
		})
	}
}

func TestApplyRateRoundsNonTiesAndZero(t *testing.T) {
	cases := []struct {
		name      string
		amount    int64
		numerator int64
		want      int64
	}{
		{name: "below-positive-half", amount: 24, numerator: 1, want: 2},
		{name: "above-positive-half", amount: 26, numerator: 1, want: 3},
		{name: "below-negative-half", amount: -24, numerator: 1, want: -2},
		{name: "above-negative-half", amount: -26, numerator: 1, want: -3},
		{name: "zero-rate", amount: 99, numerator: 0, want: 0},
		{name: "zero-amount", amount: 0, numerator: 25, want: 0},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got, err := ApplyRate(New(test.amount, "USD"), test.numerator, 10, HalfEven)
			if err != nil || got != New(test.want, "USD") {
				t.Fatalf("ApplyRate() = (%v, %v), want (%d USD, nil)", got, err, test.want)
			}
		})
	}
}

func TestApplyRateUsesWideIntermediateAndChecksRoundedRange(t *testing.T) {
	got, err := ApplyRate(New(math.MaxInt64, "USD"), 2, 2, HalfEven)
	if err != nil || got != New(math.MaxInt64, "USD") {
		t.Fatalf("ApplyRate(MaxInt64, 2/2) = (%v, %v), want MaxInt64 USD", got, err)
	}

	got, err = ApplyRate(New(math.MinInt64, "USD"), 2, 2, HalfEven)
	if err != nil || got != New(math.MinInt64, "USD") {
		t.Fatalf("ApplyRate(MinInt64, 2/2) = (%v, %v), want MinInt64 USD", got, err)
	}

	got, err = ApplyRate(New(math.MaxInt64, "USD"), 2, 1, HalfEven)
	if !errors.Is(err, ErrOverflow) || got != (Money{}) {
		t.Fatalf("ApplyRate(overflow) = (%v, %v), want zero and ErrOverflow", got, err)
	}

	got, err = ApplyRate(New(math.MinInt64, "USD"), 2, 1, HalfEven)
	if !errors.Is(err, ErrOverflow) || got != (Money{}) {
		t.Fatalf("ApplyRate(underflow) = (%v, %v), want zero and ErrOverflow", got, err)
	}
}

func TestApplyRateRejectsInvalidInputs(t *testing.T) {
	cases := []struct {
		name string
		call func() (Money, error)
		want error
	}{
		{name: "zero-denominator", call: func() (Money, error) { return ApplyRate(New(1, "USD"), 1, 0, HalfEven) }, want: ErrInvalidDenominator},
		{name: "negative-denominator", call: func() (Money, error) { return ApplyRate(New(1, "USD"), 1, -1, HalfEven) }, want: ErrInvalidDenominator},
		{name: "empty-currency", call: func() (Money, error) { return ApplyRate(New(1, ""), 1, 1, HalfEven) }, want: ErrInvalidCurrency},
		{name: "zero-rounding-mode", call: func() (Money, error) { return ApplyRate(New(1, "USD"), 1, 1, 0) }, want: ErrInvalidRoundingMode},
		{name: "unknown-rounding-mode", call: func() (Money, error) { return ApplyRate(New(1, "USD"), 1, 1, RoundingMode(3)) }, want: ErrInvalidRoundingMode},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got, err := test.call()
			if !errors.Is(err, test.want) || got != (Money{}) {
				t.Fatalf("ApplyRate() = (%v, %v), want zero and %v", got, err, test.want)
			}
		})
	}
}
