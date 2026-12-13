package lifecycle

import (
	"errors"
	"fmt"
)

var (
	ErrInvalidOptions        = errors.New("lifecycle: invalid options")
	ErrInvalidRegistration   = errors.New("lifecycle: invalid registration")
	ErrDuplicateRegistration = errors.New("lifecycle: duplicate registration")
	ErrInvalidState          = errors.New("lifecycle: invalid state")
	ErrUnexpectedExit        = errors.New("lifecycle: required component exited unexpectedly")
	ErrLifecyclePanic        = errors.New("lifecycle: lifecycle operation panic")
)

// RegistrationError identifies which lifecycle entry failed while preserving
// the original error for errors.Is/errors.As.
type RegistrationError struct {
	Name      string
	Operation string
	Err       error
}

func (err *RegistrationError) Error() string {
	if err == nil {
		return "lifecycle: registration error"
	}
	return fmt.Sprintf("lifecycle: registration %q %s: %v", err.Name, err.Operation, err.Err)
}

func (err *RegistrationError) Unwrap() error {
	if err == nil {
		return nil
	}
	return err.Err
}
