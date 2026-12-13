// Package totp provides enrollment and verification helpers for authenticator apps.
package totp

import (
	"bytes"
	"encoding/base32"
	"errors"
	"image/png"
	"strings"
	"time"

	"github.com/pquerna/otp"
	totplib "github.com/pquerna/otp/totp"
)

const (
	periodSeconds = 30
	secretBytes   = 20
	codeDigits    = 6
	qrSize        = 256
)

var ErrInvalidEnrollment = errors.New("totp: issuer, account, and valid secret are required")

// Enrollment contains the data needed to register one authenticator.
// Secret and QRPNG are sensitive and should only be returned during setup.
type Enrollment struct {
	Secret string
	URI    string
	QRPNG  []byte
}

// NewEnrollment creates a random 160-bit authenticator secret and its QR image.
func NewEnrollment(issuer, account string) (*Enrollment, error) {
	if strings.TrimSpace(issuer) == "" || strings.TrimSpace(account) == "" {
		return nil, ErrInvalidEnrollment
	}
	key, err := totplib.Generate(totplib.GenerateOpts{
		Issuer: issuer, AccountName: account,
		Period: periodSeconds, SecretSize: secretBytes,
		Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1,
	})
	if err != nil {
		return nil, err
	}
	return renderKey(key)
}

// RenderEnrollment recreates enrollment details from the same stored secret.
func RenderEnrollment(issuer, account, secret string) (*Enrollment, error) {
	if strings.TrimSpace(issuer) == "" || strings.TrimSpace(account) == "" || secret == "" {
		return nil, ErrInvalidEnrollment
	}
	decoded, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(secret))
	if err != nil || len(decoded) != secretBytes {
		return nil, ErrInvalidEnrollment
	}
	key, err := totplib.Generate(totplib.GenerateOpts{
		Issuer: issuer, AccountName: account, Secret: decoded,
		Period: periodSeconds, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1,
	})
	if err != nil {
		return nil, err
	}
	return renderKey(key)
}

// Verify accepts a code for the current 30-second step or one adjacent step.
// It returns the latest matching step start so callers can reject replay.
func Verify(secret, code string, at time.Time) (time.Time, bool) {
	if len(code) != codeDigits || at.Unix() < 0 {
		return time.Time{}, false
	}
	for i := range code {
		if code[i] < '0' || code[i] > '9' {
			return time.Time{}, false
		}
	}

	step := at.Unix() / periodSeconds
	opts := totplib.ValidateOpts{
		Period: periodSeconds, Skew: 0,
		Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1,
	}
	for candidate := step + 1; candidate >= step-1 && candidate >= 0; candidate-- {
		valid, err := totplib.ValidateCustom(code, secret, time.Unix(candidate*periodSeconds, 0), opts)
		if err == nil && valid {
			return time.Unix(candidate*periodSeconds, 0).UTC(), true
		}
	}
	return time.Time{}, false
}

func renderKey(key *otp.Key) (*Enrollment, error) {
	image, err := key.Image(qrSize, qrSize)
	if err != nil {
		return nil, err
	}
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image); err != nil {
		return nil, err
	}
	return &Enrollment{Secret: key.Secret(), URI: key.URL(), QRPNG: pngData.Bytes()}, nil
}
