# `httpx` — Resilient HTTP Client & Hardened Server Toolkit

A zero-dependency Go package that fixes the dangerous defaults of `net/http` on both the **client** and **server** sides (`github.com/amarnathdbg101-coder/gox/httpx`).

---

## Features

- **Tuned HTTP Client (`NewClient`):** Configures `http.Transport` pooling (`100` max idle, `10` per host, `3s` dial timeout), `10MB` max response size limit, and safe idempotent retries with exponential backoff + jitter + `Retry-After`.
- **Structured Error Handling (`HTTPError`):** Non-2xx responses return `&HTTPError{StatusCode, Message, Method, URL}` allowing clean status checks with `errors.As(err, &httpErr)`.
- **Full REST Helper Methods:** `GetJSON[T]`, `PostJSON[Req, Res]`, `PutJSON[Req, Res]`, `PatchJSON[Req, Res]`, `DeleteJSON[Res]`, and `DoJSON[T]`.
- **1-Line Shorthands:** `httpx.Get[T](url)` and `httpx.Post[Req, Res](url, payload)` using the default shared hardened client.
- **204 No Content Safety:** `DoJSON` handles empty response bodies and `204 No Content` gracefully without `io.EOF` decoding errors.
- **Safe Server JSON (`DecodeJSON[T]` / `WriteJSON` / `WriteError`):** Enforces `MaxBytesReader`, `DisallowUnknownFields`, rejects trailing garbage, and provides exact syntax/type/size error messages.
- **Production Security Middlewares:** `SecurityHeaders()` (`nosniff`, `DENY`, `XSS`, `Referrer-Policy`), `RequestID()` (sanitizes CRLF/log injection), `Recover()`, and `Logger()`.
- **Hardened Server (`NewServer` + `ListenAndServeGraceful`):** Sets `ReadHeaderTimeout: 5s`, `ReadTimeout: 15s`, `WriteTimeout: 30s`, `IdleTimeout: 60s` (protects against Slowloris), and drains active requests on `SIGINT`/`SIGTERM`.

---

## Quick Start

### 1. Resilient REST Client & Structured Errors

```go
client := httpx.NewClient(
	httpx.WithTimeout(5*time.Second),
	httpx.WithRetries(3),
	httpx.WithMaxBodyBytes(2<<20), // 2 MB limit
)

// GET, POST, PUT, PATCH, DELETE
user, err := httpx.GetJSON[User](ctx, client, "https://api.example.com/users/1")
if err != nil {
	var httpErr *httpx.HTTPError
	if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound {
		// Handle 404 cleanly
	}
}

updated, err := httpx.PutJSON[UpdateUser, User](ctx, client, "https://api.example.com/users/1", updatePayload)
```

### 2. 1-Line Shorthands

```go
// Direct 1-liner GET and POST
data, err := httpx.Get[MyType]("https://api.example.com/data")
res, err := httpx.Post[CreateReq, CreateRes]("https://api.example.com/users", payload)
```

### 3. Hardened Server & Middlewares

```go
mux := http.NewServeMux()
mux.HandleFunc("POST /users", func(w http.ResponseWriter, r *http.Request) {
	req, err := httpx.DecodeJSON[CreateUser](w, r, 1<<20) // 1 MB max limit
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, req)
})

handler := httpx.Chain(
	mux,
	httpx.SecurityHeaders(), // Sets OWASP security headers
	httpx.RequestID(),       // Generates or sanitizes X-Request-ID
	httpx.Logger(logger),    // Logs method, path, status, duration_ms, request_id
	httpx.Recover(logger),   // Catches panics -> returns 500 JSON safely
)

srv := httpx.NewServer(":8080", handler)
if err := httpx.ListenAndServeGraceful(ctx, srv, 10*time.Second); err != nil {
	logger.Error("server stopped", "err", err)
}
```
