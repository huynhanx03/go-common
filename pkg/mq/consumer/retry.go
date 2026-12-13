package consumer

import (
	"errors"
	"time"
)

type delayedRetryError struct {
	cause error
	delay time.Duration
}

func (err delayedRetryError) Error() string        { return err.cause.Error() }
func (err delayedRetryError) Unwrap() error        { return err.cause }
func (err delayedRetryError) RetryDelay() time.Duration { return err.delay }

// RetryIn carries a durable retry deadline to transports that support delayed
// redelivery. Other adapters can continue treating the error as an ordinary
// retry cause.
func RetryIn(cause error, delay time.Duration) error {
	if cause == nil || delay <= 0 {
		return ErrInvalidRetryDelay
	}
	return delayedRetryError{cause: cause, delay: delay}
}

// RetryDelay returns a handler-requested delay, when present.
func RetryDelay(err error) (time.Duration, bool) {
	var delayed interface{ RetryDelay() time.Duration }
	if !errors.As(err, &delayed) {
		return 0, false
	}
	delay := delayed.RetryDelay()
	return delay, delay > 0
}
