package i18n

import (
	"errors"
	"math"
	"testing"
)

func TestMoneyFormattingRejectsInvalidLocaleAndCurrencyCodes(t *testing.T) {
	for _, test := range []struct {
		locale   string
		currency string
	}{
		{locale: "en_US", currency: "USD"},
		{locale: "en", currency: ""},
		{locale: "en", currency: "XXX"},
	} {
		if _, err := FormatMoney(test.locale, Money{MinorUnits: 100, Currency: test.currency}); !errors.Is(err, ErrInvalidParams) {
			t.Errorf("locale=%q currency=%q error=%v", test.locale, test.currency, err)
		}
	}
}

func TestFormatMoneyUsesCurrencyScaleAndGrouping(t *testing.T) {
	tests := []struct {
		name   string
		amount Money
		want   string
	}{
		{name: "two decimal currency", amount: Money{MinorUnits: 123456, Currency: "USD"}, want: "1,234.56 USD"},
		{name: "zero decimal currency", amount: Money{MinorUnits: 1234, Currency: "JPY"}, want: "1,234 JPY"},
		{name: "three decimal currency", amount: Money{MinorUnits: 12345, Currency: "BHD"}, want: "12.345 BHD"},
		{name: "negative amount", amount: Money{MinorUnits: -1, Currency: "USD"}, want: "-0.01 USD"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := FormatMoney("en", test.amount)
			if err != nil || got != test.want {
				t.Fatalf("FormatMoney() = %q, %v; want %q", got, err, test.want)
			}
		})
	}
}

func TestFormatMoneyHandlesMinimumInt64WithoutOverflow(t *testing.T) {
	got, err := FormatMoney("en", Money{MinorUnits: math.MinInt64, Currency: "USD"})
	want := "-92,233,720,368,547,758.08 USD"
	if err != nil || got != want {
		t.Fatalf("FormatMoney(MinInt64) = %q, %v; want %q", got, err, want)
	}
}
