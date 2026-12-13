package money

import (
	"errors"
	"math"
	"testing"
)

func TestAddAndSubAcceptCaseInsensitiveMatchingCurrencies(t *testing.T) {
	got, err := Add(New(100, "usd"), New(25, "USD"))
	if err != nil || got != New(125, "usd") {
		t.Fatalf("Add() = (%v, %v), want (125 usd, nil)", got, err)
	}

	got, err = Sub(New(25, "EUR"), New(100, "eur"))
	if err != nil || got != New(-75, "EUR") {
		t.Fatalf("Sub() = (%v, %v), want (-75 EUR, nil)", got, err)
	}
}

func TestArithmeticRejectsMismatchedCurrencies(t *testing.T) {
	for _, operation := range []struct {
		name string
		call func(Money, Money) (Money, error)
	}{
		{name: "add", call: Add},
		{name: "subtract", call: Sub},
	} {
		t.Run(operation.name, func(t *testing.T) {
			got, err := operation.call(New(1, "EUR"), New(1, "USD"))
			if !errors.Is(err, ErrCurrencyMismatch) || got != (Money{}) {
				t.Fatalf("operation() = (%v, %v), want zero and ErrCurrencyMismatch", got, err)
			}
		})
	}
}

func TestAddAndSubAcceptWellFormedCurrencyCodes(t *testing.T) {
	for _, operation := range []struct {
		name string
		call func(Money, Money) (Money, error)
		want int64
	}{
		{name: "add", call: Add, want: 3},
		{name: "subtract", call: Sub, want: -1},
	} {
		t.Run(operation.name, func(t *testing.T) {
			got, err := operation.call(New(1, "ABC"), New(2, "abc"))
			if err != nil || got != New(operation.want, "ABC") {
				t.Fatalf("operation() = (%v, %v), want (%d ABC, nil)", got, err, operation.want)
			}
		})
	}
}

func TestAddAndSubRejectMalformedCurrencyCodes(t *testing.T) {
	invalid := []string{"", " USD", "us d", "US1", "éU"}
	for _, currency := range invalid {
		t.Run(currency, func(t *testing.T) {
			for _, operation := range []struct {
				name string
				call func(Money, Money) (Money, error)
			}{
				{name: "add-left", call: Add},
				{name: "add-right", call: func(a, b Money) (Money, error) { return Add(b, a) }},
				{name: "sub-left", call: Sub},
				{name: "sub-right", call: func(a, b Money) (Money, error) { return Sub(b, a) }},
			} {
				t.Run(operation.name, func(t *testing.T) {
					got, err := operation.call(New(1, currency), New(2, "USD"))
					if !errors.Is(err, ErrInvalidCurrency) || got != (Money{}) {
						t.Fatalf("operation() = (%v, %v), want zero and ErrInvalidCurrency", got, err)
					}
				})
			}
		})
	}
}

func TestAddAndSubDetectInt64Overflow(t *testing.T) {
	for _, operation := range []struct {
		name string
		call func() (Money, error)
	}{
		{name: "add-positive-overflow", call: func() (Money, error) { return Add(New(math.MaxInt64, "USD"), New(1, "USD")) }},
		{name: "add-negative-overflow", call: func() (Money, error) { return Add(New(math.MinInt64, "USD"), New(-1, "USD")) }},
		{name: "sub-negative-overflow", call: func() (Money, error) { return Sub(New(math.MinInt64, "USD"), New(1, "USD")) }},
		{name: "sub-positive-overflow", call: func() (Money, error) { return Sub(New(0, "USD"), New(math.MinInt64, "USD")) }},
	} {
		t.Run(operation.name, func(t *testing.T) {
			got, err := operation.call()
			if !errors.Is(err, ErrOverflow) || got != (Money{}) {
				t.Fatalf("operation() = (%v, %v), want zero and ErrOverflow", got, err)
			}
		})
	}
}

func TestSubMinInt64FromItself(t *testing.T) {
	got, err := Sub(New(math.MinInt64, "USD"), New(math.MinInt64, "USD"))
	if err != nil || got != New(0, "USD") {
		t.Fatalf("Sub(MinInt64, MinInt64) = (%v, %v), want (0 USD, nil)", got, err)
	}
}
