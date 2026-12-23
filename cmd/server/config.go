package main

import (
	"fmt"
	"time"

	"github.com/amarnathdbg101-coder/gox/envx"
)

type serverConfig struct {
	Host               string        `env:"HOST" default:""`
	Port               string        `env:"PORT" default:"8090"`
	ReadTimeout        time.Duration `env:"READ_TIMEOUT" default:"15s"`
	ShutdownTimeout    time.Duration `env:"SHUTDOWN_TIMEOUT" default:"10s"`
	CORSAllowedOrigins []string      `env:"CORS_ALLOWED_ORIGINS" default:"*"`
	TelegramAPIBase    string        `env:"TELEGRAM_API_BASE" default:"https://api.telegram.org"`
	TelegramLocalFiles bool          `env:"TELEGRAM_LOCAL_FILES" default:"false"`
}

func loadConfig() (serverConfig, error) {
	return loadConfigFrom(".env")
}

func loadConfigFrom(path string) (serverConfig, error) {
	var cfg serverConfig
	if err := envx.Load(&cfg, envx.WithFile(path)); err != nil {
		return serverConfig{}, fmt.Errorf("load .env configuration: %w", err)
	}
	return cfg, nil
}
