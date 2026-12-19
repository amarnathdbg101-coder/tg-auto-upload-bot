package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/amarnathdbg101-coder/gox/concx"
	"github.com/amarnathdbg101-coder/gox/httpx"
	"github.com/amarnathdbg101-coder/gox/mwx"

	"telegram_uploader_backend/internal/engine"
	"telegram_uploader_backend/internal/server"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	eng := engine.NewEngine(logger)
	srv := server.NewServer(eng)

	mux := http.NewServeMux()
	srv.RegisterRoutes(mux)

	// Attach Middlewares (CORS for Mobile/Web, Recover, SecurityHeaders)
	handler := mwx.Chain(
		mux,
		mwx.Recover(mwx.WithRecoverLogger(logger)),
		mwx.CORS(
			mwx.WithAllowedOrigins("*"),
			mwx.WithAllowedMethods("GET", "POST", "PUT", "DELETE", "OPTIONS"),
			mwx.WithAllowedHeaders("Content-Type", "Authorization"),
		),
		mwx.SecurityHeaders(),
	)

	httpServer := httpx.NewServer(":8090", handler,
		httpx.WithReadTimeout(15*time.Second),
		httpx.WithWriteTimeout(0), // Unlimited for SSE streaming
	)

	sd := concx.NewShutdown()
	sd.Register("http_server", func(sCtx context.Context) error {
		return httpServer.Shutdown(sCtx)
	})

	logger.Info("Telegram Bulk Uploader Backend started")

	go func() {
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server failed", "err", err)
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down server gracefully...")

	if err := sd.Run(10 * time.Second); err != nil {
		logger.Error("graceful shutdown failed", "err", err)
	} else {
		logger.Info("server stopped cleanly")
	}
}
