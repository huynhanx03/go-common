package money

import (
	"errors"
	"strings"
)

var (
	// ErrInvalidCurrency indicates a currency code is not three ASCII letters.
	ErrInvalidCurrency = errors.New("money: invalid currency")
	// ErrCurrencyMismatch indicates an operation received different currencies.
	ErrCurrencyMismatch = errors.New("money: currency mismatch")
	// ErrOverflow indicates an arithmetic result does not fit in int64.
	ErrOverflow = errors.New("money: amount overflow")
)

// Add returns the sum of two amounts in the same currency.
func Add(a, b Money) (Money, error) {
	if err := validateCurrency(a.Currency); err != nil {
		return Money{}, err
	}
	if err := validateCurrency(b.Currency); err != nil {
		return Money{}, err
	}
	if !strings.EqualFold(a.Currency, b.Currency) {
		return Money{}, ErrCurrencyMismatch
	}
	if (b.Amount > 0 && a.Amount > int64Max-b.Amount) ||
		(b.Amount < 0 && a.Amount < int64Min-b.Amount) {
		return Money{}, ErrOverflow
	}

	return New(a.Amount+b.Amount, a.Currency), nil
}

// Sub returns a minus b in the same currency.
func Sub(a, b Money) (Money, error) {
	if err := validateCurrency(a.Currency); err != nil {
		return Money{}, err
	}
	if err := validateCurrency(b.Currency); err != nil {
		return Money{}, err
	}
	if !strings.EqualFold(a.Currency, b.Currency) {
		return Money{}, ErrCurrencyMismatch
	}
	if (b.Amount < 0 && a.Amount > int64Max+b.Amount) ||
		(b.Amount > 0 && a.Amount < int64Min+b.Amount) {
		return Money{}, ErrOverflow
	}

	return New(a.Amount-b.Amount, a.Currency), nil
}

func validateCurrency(currency string) error {
	if len(currency) != 3 {
		return ErrInvalidCurrency
	}
	for i := 0; i < len(currency); i++ {
		character := currency[i]
		if (character < 'A' || character > 'Z') && (character < 'a' || character > 'z') {
			return ErrInvalidCurrency
		}
	}
	return nil
}

const (
	int64Max = int64(^uint64(0) >> 1)
	int64Min = -int64Max - 1
)
