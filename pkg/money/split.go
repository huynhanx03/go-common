package money

import "errors"

// ErrInvalidPartCount indicates Split received no positive recipient count.
var ErrInvalidPartCount = errors.New("money: invalid part count")

// Split divides an amount into nearly equal shares. Any remainder is assigned
// one minor unit at a time to the earliest shares. Callers should bound parts
// before passing values supplied by external clients.
func Split(amount Money, parts int) ([]Money, error) {
	if err := validateCurrency(amount.Currency); err != nil {
		return nil, err
	}
	if parts <= 0 {
		return nil, ErrInvalidPartCount
	}

	divisor := int64(parts)
	shareAmount := amount.Amount / divisor
	remainder := amount.Amount % divisor
	shares := make([]Money, parts)
	for index := range shares {
		shares[index] = New(shareAmount, amount.Currency)
	}

	extraShares := remainder
	if extraShares < 0 {
		extraShares = -extraShares
	}
	for index := int64(0); index < extraShares; index++ {
		if remainder > 0 {
			shares[index].Amount++
		} else {
			shares[index].Amount--
		}
	}

	return shares, nil
}
