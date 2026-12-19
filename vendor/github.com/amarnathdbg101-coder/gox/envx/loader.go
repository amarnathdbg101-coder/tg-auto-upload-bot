package envx

import (
	"errors"
	"fmt"
	"os"
)

// loadOptions Load aur LoadFile ke behavior ko configure karta hai.
type loadOptions struct {
	files        []string
	requiredFile bool
	overload     bool
	prefix       string
}

// Option functional option type hai jo Load behavior customize karta hai.
type Option func(*loadOptions)

// WithFile batata hai ki kaunsi .env file(s) load karni hain (default: ".env").
func WithFile(paths ...string) Option {
	return func(o *loadOptions) {
		o.files = append(o.files, paths...)
	}
}

// WithRequiredFile enable karne par agar .env file missing ho toh error return hota hai.
// Default me missing .env file skip hoti hai (Docker/Production friendly).
func WithRequiredFile() Option {
	return func(o *loadOptions) {
		o.requiredFile = true
	}
}

// WithOverload enable karne par .env file existing OS environment variables ko overwrite kar deti hai.
// Default me OS environment variables ki priority zyada hoti hai.
func WithOverload() Option {
	return func(o *loadOptions) {
		o.overload = true
	}
}

// WithPrefix saare struct fields ke env keys ke aage ek common prefix (e.g. "APP_") jodta hai.
func WithPrefix(prefix string) Option {
	return func(o *loadOptions) {
		o.prefix = prefix
	}
}

// ParseFile ek .env file ko parse karke map[string]string return karta hai,
// bina global OS environment variables ko change kiye (Python ke dotenv_values jaisa).
func ParseFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("envx: open %q: %w", path, err)
	}
	defer func() { _ = f.Close() }()

	parsed, err := Parse(f)
	if err != nil {
		return nil, fmt.Errorf("envx: parse %q: %w", path, err)
	}
	return parsed, nil
}

// LoadFile .env file(s) ko parse karke OS environment me load karta hai.
func LoadFile(opts ...Option) error {
	cfg := buildOptions(opts...)
	return applyFiles(cfg)
}

// Load .env file(s) ko load karta hai aur agar target non-nil struct pointer ho toh use bind + validate karta hai.
// Python-style easy usage: envx.Load(&cfg) ya sirf envx.Load(nil).
func Load(target any, opts ...Option) error {
	cfg := buildOptions(opts...)
	if err := applyFiles(cfg); err != nil {
		return err
	}
	if target == nil {
		return nil
	}
	return bindStruct(target, cfg.prefix)
}

// MustLoad Load() jaisa hi hai, lekin error aane par startup par hi panic karta hai.
func MustLoad(target any, opts ...Option) {
	if err := Load(target, opts...); err != nil {
		panic(err)
	}
}

func buildOptions(opts ...Option) loadOptions {
	cfg := loadOptions{}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if len(cfg.files) == 0 {
		cfg.files = []string{".env"}
	}
	return cfg
}

func applyFiles(cfg loadOptions) error {
	// Pehle saari files ko order me merge karein (e.g., .env phir .env.local),
	// taaki baad wali file pehli file ko override kar sake jabki real OS env sabse upar rahe.
	merged := make(map[string]string)

	for _, path := range cfg.files {
		parsed, err := ParseFile(path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) && !cfg.requiredFile {
				continue
			}
			return err
		}

		for k, v := range parsed {
			merged[k] = v
		}
	}

	for k, v := range merged {
		// Default rule: OS Env > .env files (unless WithOverload() is set).
		if !cfg.overload {
			if _, exists := os.LookupEnv(k); exists {
				continue
			}
		}
		if err := os.Setenv(k, v); err != nil {
			return fmt.Errorf("envx: setenv %q: %w", k, err)
		}
	}
	return nil
}
