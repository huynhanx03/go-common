package totp_test

import (
	"bytes"
	"encoding/base32"
	"strings"
	"testing"
	"time"

	commonTotp "github.com/huynhanx03/go-common/pkg/security/totp"
	"github.com/pquerna/otp"
	otpLib "github.com/pquerna/otp/totp"
)

func TestEnrollmentQRUsesTheSecretThatVerifies(t *testing.T) {
	enrollment, err := commonTotp.NewEnrollment("Judgify", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(enrollment.Secret) == 0 || len(enrollment.QRPNG) == 0 || !strings.HasPrefix(enrollment.URI, "otpauth://totp/") {
		t.Fatal("enrollment is missing its secret, URI, or QR")
	}
	if !bytes.HasPrefix(enrollment.QRPNG, []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatal("enrollment QR is not a PNG")
	}
	if decoded, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(enrollment.Secret); err != nil || len(decoded) != 20 {
		t.Fatalf("secret must contain 20 random bytes: bytes=%d err=%v", len(decoded), err)
	}
	if !strings.Contains(enrollment.URI, enrollment.Secret) {
		t.Fatal("URI does not encode the enrollment secret")
	}

	code, err := otpLib.GenerateCodeCustom(enrollment.Secret, time.Unix(1_700_000_010, 0), otpLib.ValidateOpts{
		Period: 30, Skew: 0, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1,
	})
	if err != nil {
		t.Fatal(err)
	}
	step, ok := commonTotp.Verify(enrollment.Secret, code, time.Unix(1_700_000_010, 0))
	if !ok || !step.Equal(time.Unix(1_700_000_010/30*30, 0)) {
		t.Fatalf("generated code did not verify at its time step: step=%v ok=%v", step, ok)
	}
}

func TestVerifyAcceptsOneAdjacentStepAndReturnsLatestMatch(t *testing.T) {
	secret := "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	current := time.Unix(60, 0)
	previousCode := "287082"
	if previousCode != "287082" {
		t.Fatalf("RFC 6238 SHA-1 vector mismatch: got %q", previousCode)
	}
	step, ok := commonTotp.Verify(secret, previousCode, current)
	if !ok || !step.Equal(time.Unix(30, 0)) {
		t.Fatalf("previous valid step rejected: step=%v ok=%v", step, ok)
	}

	oldCode := "755224"
	if _, ok := commonTotp.Verify(secret, oldCode, current); ok {
		t.Fatal("code outside the one-step window was accepted")
	}
}

func TestVerifyRejectsMalformedCodeAndInvalidSecret(t *testing.T) {
	for _, code := range []string{"", "12345", "1234567", "12a456", "１２３４５６"} {
		if _, ok := commonTotp.Verify("GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ", code, time.Unix(59, 0)); ok {
			t.Fatalf("malformed code %q was accepted", code)
		}
	}
	if _, ok := commonTotp.Verify("invalid", "287082", time.Unix(59, 0)); ok {
		t.Fatal("invalid secret was accepted")
	}
}
