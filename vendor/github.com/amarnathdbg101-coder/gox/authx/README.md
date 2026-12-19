# authx

Zero-dependency, security-hardened authentication, JWT, ECDSA/HMAC/EdDSA, password hashing, OTP, API key, PKCE, and token revocation library for Go (`github.com/amarnathdbg101-coder/gox/authx`).

## Features & Highlights

- **Zero External Dependencies:** Pure standard library implementation (`crypto/hmac`, `crypto/ecdsa`, `crypto/ed25519`, `crypto/pbkdf2`, `crypto/rand`, `crypto/subtle`).
- **Full JWT Algorithm Support:** HMAC (`HS256`, `HS384`, `HS512`), ECDSA (`ES256`, `ES384`, `ES512`), and EdDSA (`Ed25519`) with strict algorithm pinning, `kid` key rotation, and clock leeway.
- **RFC 7519 Audience Flexibility:** Smart `Audience` handling supports both single string `"aud": "api"` and array `"aud": ["api", "web"]` without JSON unmarshaling errors.
- **1-Line Bearer & Token Helpers:** `ExtractBearerToken(header)`, `mgr.VerifyBearer(header)`, `SignToken(secret, claims)`, and `VerifyToken(secret, token)`.
- **64-Shard `O(1)` Revocation Store:** `RevocationStore` with FNV-1a sharding, automatic TTL expiry, and per-shard capacity limits.
- **PHC-Formatted Password Hashing:** `PBKDF2-HMAC-SHA256` (`310,000` iterations by default) with customizable salt/hash lengths, constant-time comparison, and `NeedsRehash`.
- **Crypto Security Helpers:** Rejection-sampled `GenerateOTP` (zero modulo bias), `GenerateToken`, `GenerateAPIKey`, `HashToken`, `ConstantTimeEqual`, and RFC 7636 `GeneratePKCE` / `VerifyPKCE`.

## Quick Start

### 1. 1-Line JWT Signing & Bearer Extraction

```go
// Direct 1-liner token signing & verification
token, err := authx.SignToken(secret, authx.Claims{
    Subject:   "user-123",
    ExpiresAt: time.Now().Add(15 * time.Minute).Unix(),
})

// Extract & verify Authorization: Bearer <token>
claims, err := mgr.VerifyBearer(r.Header.Get("Authorization"))
```

### 2. ECDSA / HMAC / Ed25519 Key Rotation

```go
// ECDSA P-256 (ES256)
mgr, err := authx.NewECDSAManager(
    authx.AlgES256,
    privateKey,
    publicKey,
    authx.WithKeyID("es256-v2"),
    authx.WithVerifyECDSAKey("es256-v1", authx.AlgES256, oldPublicKey),
)

claims, err := mgr.Verify(token)
```

### 3. Password Hashing & Transparent Rehash

```go
hash, err := authx.HashPassword("my-strong-password", authx.WithPasswordIterations(310000))

if err := authx.VerifyPassword("my-strong-password", hash); err != nil {
    // Handle authx.ErrPasswordMismatch
}

if authx.NeedsRehash(hash, 350000) {
    // Re-hash and update DB on next login
}
```

### 4. OTP, API Keys & OAuth2 PKCE

```go
otp, _ := authx.GenerateOTP(6) // e.g. "482910" (zero modulo bias)

rawKey, keyHash, _ := authx.GenerateAPIKey("sk_live_", 24)
// Store keyHash in DB; return rawKey once to caller.

verifier, challenge, _ := authx.GeneratePKCE()
ok := authx.VerifyPKCE(verifier, challenge)
```

## Typed Errors

Exposes explicit sentinel errors for `errors.Is`:
- `ErrMalformedToken`, `ErrUnsupportedAlgorithm`, `ErrUnknownKeyID`, `ErrInvalidSignature`
- `ErrTokenExpired`, `ErrTokenNotYetValid`, `ErrInvalidIssuer`, `ErrInvalidAudience`, `ErrTokenRevoked`, `ErrInvalidBearerToken`
- `ErrEmptySecret`, `ErrInvalidPasswordHash`, `ErrPasswordMismatch`, `ErrInvalidLength`
