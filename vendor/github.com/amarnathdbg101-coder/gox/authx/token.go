package authx

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
)

// GenerateOTP generates a cryptographically secure numeric OTP of the requested length.
// Uses rejection sampling so every digit 0-9 has exact uniform probability (zero modulo bias).
func GenerateOTP(digits int) (string, error) {
	if digits <= 0 || digits > 18 {
		return "", ErrInvalidLength
	}

	out := make([]byte, digits)
	buf := make([]byte, digits*2)
	filled := 0

	// 250 is the largest multiple of 10 <= 256; bytes >= 250 are rejected to avoid modulo bias.
	const maxUnbiasedByte = 250

	for filled < digits {
		if _, err := io.ReadFull(rand.Reader, buf); err != nil {
			return "", fmt.Errorf("authx: otp random read failed: %w", err)
		}
		for _, b := range buf {
			if b >= maxUnbiasedByte {
				continue
			}
			out[filled] = '0' + (b % 10)
			filled++
			if filled == digits {
				break
			}
		}
	}

	return string(out), nil
}

// GenerateToken generates a URL-safe base64-encoded random token from numBytes of entropy.
// Suitable for refresh tokens, CSRF tokens, OAuth state, and session IDs.
func GenerateToken(numBytes int) (string, error) {
	if numBytes <= 0 {
		return "", ErrInvalidLength
	}
	b := make([]byte, numBytes)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return "", fmt.Errorf("authx: token random read failed: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// GenerateAPIKey generates a prefixed API key (returned once to the user) and its SHA-256 hex digest
// for safe database storage.
func GenerateAPIKey(prefix string, numBytes int) (rawKey, keyHash string, err error) {
	token, err := GenerateToken(numBytes)
	if err != nil {
		return "", "", err
	}
	rawKey = prefix + token
	return rawKey, HashToken(rawKey), nil
}

// HashToken returns the lowercase SHA-256 hex digest of a raw token or API key.
func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// ConstantTimeEqual compares two strings in constant time to prevent timing side-channel leaks.
func ConstantTimeEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// GeneratePKCE creates a RFC 7636 S256 code_verifier and code_challenge pair for OAuth2 flows.
func GeneratePKCE() (verifier, challenge string, err error) {
	verifier, err = GenerateToken(32)
	if err != nil {
		return "", "", err
	}
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge, nil
}

// VerifyPKCE validates an OAuth2 code_verifier against an S256 code_challenge in constant time.
func VerifyPKCE(verifier, challenge string) bool {
	if verifier == "" || challenge == "" {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	computed := base64.RawURLEncoding.EncodeToString(sum[:])
	return ConstantTimeEqual(computed, challenge)
}
