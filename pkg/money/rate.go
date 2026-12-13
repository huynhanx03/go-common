package money

import (
	"errors"
	"math/big"
)

var (
	// ErrInvalidDenominator indicates the rate denominator is not positive.
	ErrInvalidDenominator = errors.New("money: invalid rate denominator")
	// ErrInvalidRoundingMode indicates ApplyRate received an unsupported mode.
	ErrInvalidRoundingMode = errors.New("money: invalid rounding mode")
)

// RoundingMode selects how ApplyRate resolves exact half-unit ties.
type RoundingMode uint8

const (
	// HalfEven rounds an exact tie to the nearest even minor unit.
	HalfEven RoundingMode = iota + 1
	// HalfAwayFromZero rounds exact ties away from zero.
	HalfAwayFromZero
)

// ApplyRate multiplies an amount by numerator/denominator and rounds once to
// the nearest minor unit. The denominator must be positive.
func ApplyRate(amount Money, numerator, denominator int64, rounding RoundingMode) (Money, error) {
	if err := validateCurrency(amount.Currency); err != nil {
		return Money{}, err
	}
	if denominator <= 0 {
		return Money{}, ErrInvalidDenominator
	}
	if rounding != HalfEven && rounding != HalfAwayFromZero {
		return Money{}, ErrInvalidRoundingMode
	}

	product := new(big.Int).Mul(
		big.NewInt(amount.Amount),
		big.NewInt(numerator),
	)
	divisor := big.NewInt(denominator)
	quotient := new(big.Int)
	remainder := new(big.Int)
	quotient.QuoRem(product, divisor, remainder)

	twiceRemainder := new(big.Int).Abs(remainder)
	twiceRemainder.Lsh(twiceRemainder, 1)
	comparison := twiceRemainder.Cmp(divisor)
	if comparison > 0 || (comparison == 0 && shouldRoundTie(quotient, rounding)) {
		if product.Sign() < 0 {
			quotient.Sub(quotient, big.NewInt(1))
		} else {
			quotient.Add(quotient, big.NewInt(1))
		}
	}
	if !quotient.IsInt64() {
		return Money{}, ErrOverflow
	}

	return New(quotient.Int64(), amount.Currency), nil
}

func shouldRoundTie(quotient *big.Int, rounding RoundingMode) bool {
	return rounding == HalfAwayFromZero || quotient.Bit(0) == 1
}
