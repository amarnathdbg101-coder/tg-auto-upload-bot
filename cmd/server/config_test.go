package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestLoadConfigReadsEnvFile(t *testing.T) {
	for _, key := range []string{"HOST", "PORT", "READ_TIMEOUT", "SHUTDOWN_TIMEOUT", "CORS_ALLOWED_ORIGINS"} {
		value, exists := os.LookupEnv(key)
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("Unsetenv(%q) error = %v", key, err)
		}
		t.Cleanup(func() {
			if exists {
				if err := os.Setenv(key, value); err != nil {
					t.Errorf("restore environment variable %q: %v", key, err)
				}
				return
			}
			if err := os.Unsetenv(key); err != nil {
				t.Errorf("unset environment variable %q: %v", key, err)
			}
		})
	}

	envFile := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(envFile, []byte("PORT=8124\nREAD_TIMEOUT=25s\n"), 0600); err != nil {
		t.Fatalf("write .env file: %v", err)
	}

	cfg, err := loadConfigFrom(envFile)
	if err != nil {
		t.Fatalf("loadConfigFrom() error = %v", err)
	}
	if cfg.Port != "8124" || cfg.ReadTimeout != 25*time.Second {
		t.Fatalf("config = port %q, read timeout %s; want 8124 and 25s", cfg.Port, cfg.ReadTimeout)
	}
}

func TestLoadConfigReadsEnvironmentOverrides(t *testing.T) {
	t.Setenv("HOST", "127.0.0.1")
	t.Setenv("PORT", "8123")
	t.Setenv("READ_TIMEOUT", "20s")
	t.Setenv("SHUTDOWN_TIMEOUT", "5s")
	t.Setenv("CORS_ALLOWED_ORIGINS", "https://example.com,https://admin.example.com")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig() error = %v", err)
	}

	if cfg.Host != "127.0.0.1" || cfg.Port != "8123" {
		t.Fatalf("address = %q:%q, want 127.0.0.1:8123", cfg.Host, cfg.Port)
	}
	if cfg.ReadTimeout != 20*time.Second || cfg.ShutdownTimeout != 5*time.Second {
		t.Fatalf("timeouts = %s/%s, want 20s/5s", cfg.ReadTimeout, cfg.ShutdownTimeout)
	}
	wantOrigins := []string{"https://example.com", "https://admin.example.com"}
	if !reflect.DeepEqual(cfg.CORSAllowedOrigins, wantOrigins) {
		t.Fatalf("CORSAllowedOrigins = %#v, want %#v", cfg.CORSAllowedOrigins, wantOrigins)
	}
}

func TestLoadConfigRejectsInvalidTimeout(t *testing.T) {
	t.Setenv("READ_TIMEOUT", "not-a-duration")

	if _, err := loadConfig(); err == nil {
		t.Fatal("loadConfig() error = nil, want invalid timeout error")
	}
}
