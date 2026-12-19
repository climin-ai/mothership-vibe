// vibe-server is the Go API sidecar for Mothership Vibe.
//
// It binds loopback only, opens the embedded SQLite database, applies
// idempotent migrations and serves /api/v1/*. The Rust shell spawns it with
// VIBE_* environment variables; it can also be run directly for development:
//
//	go run ./cmd/vibe-server
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/config"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/httpapi"
)

// version is overridden at build time with -ldflags "-X main.version=...".
var version = "0.1.0"

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "vibe-server: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load(os.LookupEnv)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}

	logger := newLogger(cfg.LogLevel)
	if cfg.Token == "" {
		logger.Warn("VIBE_API_TOKEN is empty — bearer auth disabled (direct dev run only)")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Stdin liveness pipe (set by the Rust supervisor): the parent keeps the
	// pipe open for the life of the app; EOF means the parent is gone, so the
	// sidecar shuts itself down instead of becoming an orphan.
	if os.Getenv("VIBE_STDIN_LIVENESS") == "1" {
		go func() {
			_, _ = io.Copy(io.Discard, os.Stdin)
			logger.Info("stdin closed — parent process gone, shutting down")
			stop()
		}()
	}

	conn, err := db.Open(ctx, cfg.DBPath())
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer func() { _ = conn.Close() }()

	if err := db.Run(ctx, conn, db.Migrations); err != nil {
		return fmt.Errorf("migrations: %w", err)
	}

	// Loopback bind only. config.Load already rejected non-loopback hosts;
	// this is the single place a listener is created.
	listener, err := net.Listen("tcp", cfg.ListenAddr())
	if err != nil {
		return fmt.Errorf("listen %s: %w", cfg.ListenAddr(), err)
	}
	addr := listener.Addr().String()
	logger.Info("vibe-server listening", "addr", addr, "db", cfg.DBPath(), "version", version)

	port := 0
	if tcpAddr, ok := listener.Addr().(*net.TCPAddr); ok {
		port = tcpAddr.Port
	}
	router := httpapi.NewRouter(httpapi.Deps{
		Version:      version,
		StartedAt:    time.Now(),
		Token:        cfg.Token,
		AllowedHosts: httpapi.AllowedHostsForPort(port),
	})
	server := &http.Server{
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		if serveErr := server.Serve(listener); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		logger.Info("shutting down")
	case serveErr := <-errCh:
		if serveErr != nil {
			return fmt.Errorf("serve: %w", serveErr)
		}
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return server.Shutdown(shutdownCtx)
}

func newLogger(level string) *slog.Logger {
	var lvl slog.Level
	switch level {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lvl}))
}
