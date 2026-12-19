package authx

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"io"
	"strconv"
	"strings"
)

const (
	// DefaultPasswordIterations follows OWASP guidance for PBKDF2-HMAC-SHA256.
	DefaultPasswordIterations = 310000
	minPasswordIterations     = 1000
	passwordSaltBytes         = 16
	passwordHashBytes         = 32
	passwordFormatPrefix      = "$pbkdf2-sha256$"
)

type passwordConfig struct {
	iterations int
	saltBytes  int
	hashBytes  int
}

// PasswordOption configures password hashing parameters.
type PasswordOption func(*passwordConfig)

// WithPasswordIterations sets a custom PBKDF2 iteration count (minimum 1000).
func WithPasswordIterations(iterations int) PasswordOption {
	return func(c *passwordConfig) {
		if iterations >= minPasswordIterations {
			c.iterations = iterations
		}
	}
}

// WithPasswordSaltBytes sets a custom salt length in bytes (minimum 8 bytes).
func WithPasswordSaltBytes(n int) PasswordOption {
	return func(c *passwordConfig) {
		if n >= 8 {
			c.saltBytes = n
		}
	}
}

// WithPasswordHashBytes sets a custom output hash length in bytes (minimum 16 bytes).
func WithPasswordHashBytes(n int) PasswordOption {
	return func(c *passwordConfig) {
		if n >= 16 {
			c.hashBytes = n
		}
	}
}

// HashPassword hashes a plaintext password using PBKDF2-HMAC-SHA256 with a random salt
// and returns a self-describing PHC string: $pbkdf2-sha256$i=<iter>$<salt>$<hash>.
func HashPassword(password string, opts ...PasswordOption) (string, error) {
	if password == "" {
		return "", ErrInvalidLength
	}
	cfg := passwordConfig{
		iterations: DefaultPasswordIterations,
		saltBytes:  passwordSaltBytes,
		hashBytes:  passwordHashBytes,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	salt := make([]byte, cfg.saltBytes)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return "", fmt.Errorf("authx: salt generation failed: %w", err)
	}

	derived, err := pbkdf2.Key(sha256.New, password, salt, cfg.iterations, cfg.hashBytes)
	if err != nil {
		return "", fmt.Errorf("authx: pbkdf2 failed: %w", err)
	}

	return passwordFormatPrefix +
		"i=" + strconv.Itoa(cfg.iterations) + "$" +
		base64.RawStdEncoding.EncodeToString(salt) + "$" +
		base64.RawStdEncoding.EncodeToString(derived), nil
}

// VerifyPassword compares a plaintext password against a PHC-formatted PBKDF2-SHA256 hash
// using constant-time comparison.
func VerifyPassword(password, encodedHash string) error {
	if password == "" {
		return ErrPasswordMismatch
	}
	iterations, salt, expected, err := parsePHCHash(encodedHash)
	if err != nil {
		return err
	}

	derived, err := pbkdf2.Key(sha256.New, password, salt, iterations, len(expected))
	if err != nil {
		return fmt.Errorf("authx: pbkdf2 verify failed: %w", err)
	}

	if subtle.ConstantTimeCompare(derived, expected) != 1 {
		return ErrPasswordMismatch
	}
	return nil
}

// NeedsRehash reports whether an encoded password hash has fewer iterations than targetIterations
// (or is malformed) and should be transparently re-hashed on next login.
func NeedsRehash(encodedHash string, targetIterations int) bool {
	if targetIterations < minPasswordIterations {
		targetIterations = DefaultPasswordIterations
	}
	iterations, _, _, err := parsePHCHash(encodedHash)
	if err != nil {
		return true
	}
	return iterations < targetIterations
}

func parsePHCHash(encoded string) (iterations int, salt, expected []byte, err error) {
	if !strings.HasPrefix(encoded, passwordFormatPrefix) {
		return 0, nil, nil, ErrInvalidPasswordHash
	}
	rest := strings.TrimPrefix(encoded, passwordFormatPrefix)
	parts := strings.Split(rest, "$")
	if len(parts) != 3 || !strings.HasPrefix(parts[0], "i=") {
		return 0, nil, nil, ErrInvalidPasswordHash
	}

	iter, err := strconv.Atoi(strings.TrimPrefix(parts[0], "i="))
	if err != nil || iter < minPasswordIterations {
		return 0, nil, nil, ErrInvalidPasswordHash
	}

	salt, err = base64.RawStdEncoding.DecodeString(parts[1])
	if err != nil || len(salt) == 0 {
		return 0, nil, nil, ErrInvalidPasswordHash
	}

	expected, err = base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil || len(expected) == 0 {
		return 0, nil, nil, ErrInvalidPasswordHash
	}

	return iter, salt, expected, nil
}
