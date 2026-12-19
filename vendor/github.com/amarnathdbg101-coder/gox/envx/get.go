package envx

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// ErrNotFound tab return hota hai jab environment variable set na ho.
var ErrNotFound = errors.New("envx: environment variable not set")

// EnvValue un saare types ka constraint hai jo Get, GetE, aur Must support karte hain.
// Note: ~int64 me time.Duration automatically include hota hai kyunki uska underlying type int64 hai.
type EnvValue interface {
	~string | ~int | ~int32 | ~int64 | ~uint | ~uint16 | ~uint32 | ~uint64 | ~float32 | ~float64 | ~bool | []string | []int | []int64 | []float64 | []bool | Secret
}

// Get environment variable read karta hai aur type-safe value return karta hai.
// Agar variable missing ya invalid ho, toh safely fallback return karta hai.
func Get[T EnvValue](key string, fallback T) T {
	val, err := GetE[T](key)
	if err != nil {
		return fallback
	}
	return val
}

// GetE environment variable ko parse karke (value, error) return karta hai.
// Production code me explicit error handling ke liye useful hai.
func GetE[T EnvValue](key string) (T, error) {
	var zero T
	raw, ok := os.LookupEnv(key)
	if !ok {
		return zero, fmt.Errorf("%w: %s", ErrNotFound, key)
	}
	val, err := parseAs[T](raw)
	if err != nil {
		return zero, fmt.Errorf("envx: invalid value for %s: %w", key, err)
	}
	return val, nil
}

// Must environment variable read karta hai aur missing/invalid hone par clear message ke saath panic karta hai.
// Startup par required variables ke liye best hai.
func Must[T EnvValue](key string) T {
	val, err := GetE[T](key)
	if err != nil {
		panic(err)
	}
	return val
}

// parseAs raw string ko target generic type T me convert karta hai.
func parseAs[T EnvValue](raw string) (T, error) {
	var zero T
	switch any(zero).(type) {
	case string:
		return any(raw).(T), nil
	case Secret:
		return any(NewSecret(raw)).(T), nil
	case int:
		v, err := strconv.Atoi(strings.TrimSpace(raw))
		return any(v).(T), err
	case int64:
		v, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		return any(v).(T), err
	case float64:
		v, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
		return any(v).(T), err
	case bool:
		v, err := strconv.ParseBool(strings.TrimSpace(raw))
		return any(v).(T), err
	case time.Duration:
		v, err := time.ParseDuration(strings.TrimSpace(raw))
		return any(v).(T), err
	case []string:
		return any(splitCSV(raw)).(T), nil
	case []int:
		parts := splitCSV(raw)
		out := make([]int, 0, len(parts))
		for _, p := range parts {
			v, err := strconv.Atoi(p)
			if err != nil {
				return zero, err
			}
			out = append(out, v)
		}
		return any(out).(T), nil
	case []int64:
		parts := splitCSV(raw)
		out := make([]int64, 0, len(parts))
		for _, p := range parts {
			v, err := strconv.ParseInt(p, 10, 64)
			if err != nil {
				return zero, err
			}
			out = append(out, v)
		}
		return any(out).(T), nil
	case []float64:
		parts := splitCSV(raw)
		out := make([]float64, 0, len(parts))
		for _, p := range parts {
			v, err := strconv.ParseFloat(p, 64)
			if err != nil {
				return zero, err
			}
			out = append(out, v)
		}
		return any(out).(T), nil
	case []bool:
		parts := splitCSV(raw)
		out := make([]bool, 0, len(parts))
		for _, p := range parts {
			v, err := strconv.ParseBool(p)
			if err != nil {
				return zero, err
			}
			out = append(out, v)
		}
		return any(out).(T), nil
	default:
		var target T
		if err := setField(reflect.ValueOf(&target).Elem(), raw); err != nil {
			return zero, err
		}
		return target, nil
	}
}

// splitCSV comma-separated string ko trimmed []string me convert karta hai.
func splitCSV(raw string) []string {
	return splitBy(raw, ",")
}

func splitBy(raw string, sep string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, sep)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
