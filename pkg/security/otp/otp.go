// Package otp issues random eight-digit codes for delivery to a verified contact.
// Store the digest with the challenge. The caller enforces expiry and atomically
// consumes the challenge on success; Verify alone only compares the code.
package otp

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
)

// Client uses a dedicated secret key held separately from challenge records.
type Client struct {
	key []byte
}

// New accepts a randomly generated key of at least 32 bytes.
func New(key []byte) (*Client, error) {
	if len(key) < 32 {
		return nil, errors.New("otp: key must be at least 32 bytes")
	}
	return &Client{key: bytes.Clone(key)}, nil
}

// Issue returns a code for delivery and its digest for storage. The service
// supplies a unique challenge ID bound to the intended user and destination.
func (c *Client) Issue(challengeID, purpose string) (code string, digest []byte, err error) {
	if c == nil || len(c.key) == 0 || challengeID == "" || purpose == "" {
		return "", nil, errors.New("otp: initialized client, challenge ID and purpose required")
	}
	n, err := rand.Int(rand.Reader, big.NewInt(100_000_000))
	if err != nil {
		return "", nil, err
	}
	code = fmt.Sprintf("%08d", n.Int64())
	return code, c.digest(challengeID, purpose, code), nil
}

// Verify checks the supplied code against the stored digest for this challenge.
func (c *Client) Verify(challengeID, purpose, code string, digest []byte) bool {
	if c == nil || len(c.key) == 0 || challengeID == "" || purpose == "" || len(code) != 8 || len(digest) != sha256.Size {
		return false
	}
	for i := range len(code) {
		if code[i] < '0' || code[i] > '9' {
			return false
		}
	}
	return hmac.Equal(c.digest(challengeID, purpose, code), digest)
}

func (c *Client) digest(challengeID, purpose, code string) []byte {
	mac := hmac.New(sha256.New, c.key)
	mac.Write([]byte("go-common/otp/v1"))
	// Length-prefix fields so distinct (ID, purpose) pairs cannot collide by concatenation.
	for _, value := range []string{challengeID, purpose, code} {
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(len(value)))
		mac.Write(size[:])
		mac.Write([]byte(value))
	}
	return mac.Sum(nil)
}
