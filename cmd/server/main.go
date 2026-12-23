package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/amarnathdbg101-coder/gox/concx"
	"github.com/amarnathdbg101-coder/gox/httpx"
	"github.com/amarnathdbg101-coder/gox/mwx"

	"telegram_uploader_backend/internal/engine"
	"telegram_uploader_backend/internal/server"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	cfg, err := loadConfig()
	if err != nil {
		logger.Error("invalid server configuration", "err", err)
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	engine.SetTelegramAPIBase(cfg.TelegramAPIBase)
	engine.SetTelegramLocalFiles(cfg.TelegramLocalFiles)
	eng := engine.NewEngine(logger)
	pipeline := engine.NewUploadPipeline(logger, 8)
	srv := server.NewServer(eng)
	srv.SetPipeline(pipeline)

	mux := http.NewServeMux()
	srv.RegisterRoutes(mux)

	// Attach Middlewares (CORS for Mobile/Web, Recover, SecurityHeaders)
	handler := mwx.Chain(
		mux,
		mwx.Recover(mwx.WithRecoverLogger(logger)),
		mwx.CORS(
			mwx.WithAllowedOrigins(cfg.CORSAllowedOrigins...),
			mwx.WithAllowedMethods("GET", "POST", "PUT", "DELETE", "OPTIONS"),
			mwx.WithAllowedHeaders("Content-Type", "Authorization"),
		),
		mwx.SecurityHeaders(),
	)

	httpServer := httpx.NewServer(net.JoinHostPort(cfg.Host, cfg.Port), handler,
		httpx.WithReadTimeout(0),  // Unlimited body read for large mobile video uploads
		httpx.WithWriteTimeout(0), // Unlimited for SSE streaming
	)
	httpServer.ReadHeaderTimeout = cfg.ReadTimeout

	sd := concx.NewShutdown()
	sd.Register("http_server", func(sCtx context.Context) error {
		return httpServer.Shutdown(sCtx)
	})
	sd.Register("upload_pipeline", func(sCtx context.Context) error {
		return pipeline.Shutdown(sCtx)
	})

	listener, err := net.Listen("tcp", httpServer.Addr)
	if err != nil {
		logger.Error("http server failed to start", "err", err)
		return
	}

	baseURLs, err := serverBaseURLs(listener.Addr())
	if err != nil {
		logger.Warn("could not determine network base URLs", "err", err)
	}
	logger.Info("Telegram Bulk Uploader Backend started",
		"base_urls", baseURLs,
		"telegram_api_base", engine.GetTelegramAPIBase(),
		"telegram_local_files", engine.GetTelegramLocalFiles(),
	)

	go func() {
		if err := httpServer.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server failed", "err", err)
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down server gracefully...")

	if err := sd.Run(cfg.ShutdownTimeout); err != nil {
		logger.Error("graceful shutdown failed", "err", err)
	} else {
		logger.Info("server stopped cleanly")
	}
}

func serverBaseURLs(addr net.Addr) ([]string, error) {
	_, port, err := net.SplitHostPort(addr.String())
	if err != nil {
		return nil, err
	}

	baseURLs := []string{":" + port}
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		return baseURLs, err
	}

	for _, address := range addresses {
		ipNet, ok := address.(*net.IPNet)
		if !ok || ipNet.IP.IsLoopback() || ipNet.IP.IsUnspecified() {
			continue
		}
		baseURLs = append(baseURLs, "http://"+net.JoinHostPort(ipNet.IP.String(), port))
	}

	return baseURLs, nil
}
