package authx

import "errors"

var (
	// ErrInvalidToken indicates the token is invalid or failed validation.
	ErrInvalidToken = errors.New("authx: invalid token")
	// ErrMalformedToken indicates the token does not have the expected 3-part JWT structure or valid base64/JSON encoding.
	ErrMalformedToken = errors.New("authx: malformed token")
	// ErrUnsupportedAlgorithm indicates the signing or verification algorithm is not supported or does not match the key.
	ErrUnsupportedAlgorithm = errors.New("authx: unsupported or mismatched algorithm")
	// ErrUnknownKeyID indicates the token header specifies a kid that is not registered in the verifier key set.
	ErrUnknownKeyID = errors.New("authx: unknown key id")
	// ErrTokenExpired indicates the token exp claim is in the past beyond the allowed leeway.
	ErrTokenExpired = errors.New("authx: token expired")
	// ErrTokenNotYetValid indicates the token nbf claim is in the future beyond the allowed leeway.
	ErrTokenNotYetValid = errors.New("authx: token not yet valid")
	// ErrInvalidSignature indicates cryptographic signature verification failed.
	ErrInvalidSignature = errors.New("authx: invalid signature")
	// ErrInvalidIssuer indicates the token iss claim does not match the expected issuer.
	ErrInvalidIssuer = errors.New("authx: invalid issuer")
	// ErrInvalidAudience indicates the token aud claim does not contain the expected audience.
	ErrInvalidAudience = errors.New("authx: invalid audience")
	// ErrTokenRevoked indicates the token jti has been revoked.
	ErrTokenRevoked = errors.New("authx: token revoked")
	// ErrEmptySecret indicates a nil or empty signing/verification key was provided.
	ErrEmptySecret = errors.New("authx: empty key or secret")
	// ErrInvalidPasswordHash indicates the stored password hash string is malformed or uses an unsupported format.
	ErrInvalidPasswordHash = errors.New("authx: invalid password hash format")
	// ErrPasswordMismatch indicates the plaintext password does not match the stored hash.
	ErrPasswordMismatch = errors.New("authx: password mismatch")
	// ErrInvalidLength indicates an invalid length parameter (e.g. OTP digits or token byte count).
	ErrInvalidLength = errors.New("authx: invalid length")
	// ErrInvalidBearerToken indicates a missing or malformed Authorization header.
	ErrInvalidBearerToken = errors.New("authx: invalid or missing bearer token")
)
