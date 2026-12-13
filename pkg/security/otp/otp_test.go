package otp_test

import (
	"bytes"
	"testing"

	"github.com/huynhanx03/go-common/pkg/security/otp"
)

func TestDeliveredCodeBoundToChallengeAndPurpose(t *testing.T) {
	client, err := otp.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	code, digest, err := client.Issue("user1/reset1", "password_reset")
	if err != nil {
		t.Fatal(err)
	}
	if !client.Verify("user1/reset1", "password_reset", code, digest) {
		t.Fatal("issued code rejected")
	}
	wrong := "0" + code[1:]
	if wrong == code {
		wrong = "1" + code[1:]
	}
	if client.Verify("user1/reset1", "password_reset", wrong, digest) ||
		client.Verify("user1/reset1", "login", code, digest) ||
		client.Verify("user1/reset2", "password_reset", code, digest) ||
		client.Verify("user1/reset", "1password_reset", code, digest) {
		t.Fatal("unrelated code or challenge accepted")
	}
}

func TestUnconfiguredClientCannotIssueOrVerify(t *testing.T) {
	if _, err := otp.New(nil); err == nil {
		t.Fatal("missing key accepted")
	}
	var client otp.Client
	if _, _, err := client.Issue("id", "reset"); err == nil {
		t.Fatal("issued code without key")
	}
	if client.Verify("id", "reset", "01234567", make([]byte, 32)) {
		t.Fatal("verified without key")
	}
}
