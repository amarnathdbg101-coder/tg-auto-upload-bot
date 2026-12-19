package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// ErrorResponse API errors ka consistent JSON format represent karta hai.
type ErrorResponse struct {
	Error string `json:"error"`
}

// DecodeJSON request body ko safe size limit (MaxBytesReader) ke saath type T me decode karta hai.
// Yeh unknown JSON fields aur trailing garbage ko reject karta hai.
func DecodeJSON[T any](w http.ResponseWriter, r *http.Request, maxBytes int64) (T, error) {
	var zero T
	if maxBytes <= 0 {
		maxBytes = 1 << 20 // Default 1MB
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()

	var dst T
	if err := dec.Decode(&dst); err != nil {
		var maxErr *http.MaxBytesError
		var syntaxErr *json.SyntaxError
		var typeErr *json.UnmarshalTypeError

		switch {
		case errors.As(err, &maxErr):
			return zero, fmt.Errorf("request body too large (max %d bytes)", maxBytes)
		case errors.Is(err, io.EOF):
			return zero, errors.New("request body cannot be empty")
		case errors.As(err, &syntaxErr):
			return zero, fmt.Errorf("invalid JSON syntax at byte %d: %w", syntaxErr.Offset, err)
		case errors.As(err, &typeErr):
			return zero, fmt.Errorf("invalid JSON type for field %q (expected %s): %w", typeErr.Field, typeErr.Type, err)
		default:
			return zero, fmt.Errorf("invalid JSON: %w", err)
		}
	}

	// Ensure single JSON object only (no trailing extra tokens)
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return zero, errors.New("invalid JSON: unexpected trailing data")
	}

	return dst, nil
}

// WriteJSON data ko JSON me serialize karke clean status code aur Content-Type ke saath likhta hai.
func WriteJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if data != nil && status != http.StatusNoContent {
		_ = json.NewEncoder(w).Encode(data)
	}
}

// WriteError consistent JSON error response (`{"error": "..."}`) bhejta hai.
func WriteError(w http.ResponseWriter, status int, message string) {
	WriteJSON(w, status, ErrorResponse{Error: message})
}
