package money

import (
	"math"
	"testing"
)

func TestMoneyDecimalsByCurrency(t *testing.T) {
	t.Parallel()

	cases := []struct {
		currency string
		want     int
	}{
		{currency: "usd", want: 2},
		{currency: "USD", want: 2},
		{currency: "eur", want: 2},
		{currency: "vnd", want: 0},
		{currency: "jpy", want: 0},
		{currency: "krw", want: 0},
		{currency: " VND ", want: 0},
		{currency: "bhd", want: 3},
		{currency: "kwd", want: 3},
		{currency: "", want: 2},
		{currency: "zzz", want: 2},
	}

	for _, test := range cases {
		if got := New(0, test.currency).Decimals(); got != test.want {
			t.Errorf("Decimals(%q) = %d, want %d", test.currency, got, test.want)
		}
	}
}

func TestMoneyMajor(t *testing.T) {
	t.Parallel()

	cases := []struct {
		amount   int64
		currency string
		want     string
	}{
		{10000, "usd", "100.00"},
		{5, "usd", "0.05"},
		{-2599, "usd", "-25.99"},
		{10000, "vnd", "10000"}, // zero-decimal: already whole units
		{-200000, "vnd", "-200000"},
		{1000, "bhd", "1.000"}, // three-decimal
		{1, "bhd", "0.001"},
		{math.MinInt64, "usd", "-92233720368547758.08"},
		{0, "usd", "0.00"},
	}

	for _, c := range cases {
		if got := New(c.amount, c.currency).Major(); got != c.want {
			t.Errorf("New(%d, %q).Major() = %q, want %q", c.amount, c.currency, got, c.want)
		}
	}
}

func TestMoneyString(t *testing.T) {
	t.Parallel()

	if got := New(10000, "usd").String(); got != "100.00 USD" {
		t.Errorf("String() = %q, want %q", got, "100.00 USD")
	}

	if got := New(200000, "vnd").String(); got != "200000 VND" {
		t.Errorf("String() = %q, want %q", got, "200000 VND")
	}
}

func TestMoneySameCurrencyAndZero(t *testing.T) {
	t.Parallel()

	if !New(1, "USD").SameCurrency(New(2, "usd")) {
		t.Error("SameCurrency must be case-insensitive")
	}

	if New(1, "usd").SameCurrency(New(1, "vnd")) {
		t.Error("different currencies must not be equal")
	}

	if !New(0, "usd").IsZero() || New(1, "usd").IsZero() {
		t.Error("IsZero is wrong")
	}
}
