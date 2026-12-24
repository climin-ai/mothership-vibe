// vibe-server is the Go API sidecar for Mothership Vibe.
//
// It binds loopback only, opens the embedded SQLite database, applies
// idempotent migrations and serves /api/v1/*. The Rust shell spawns it with
// VIBE_* environment variables; it can also be run directly for development:
//
//	go run ./cmd/vibe-server
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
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

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/automation"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/config"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/force"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/httpapi"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/policy"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/secrets"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

// stdinBootstrap is the single JSON line the Rust supervisor writes to stdin
// at spawn: the bearer token, the hex master key from the OS keyring (empty
// when unavailable) and its creation timestamp, plus the per-launch token for
// the Python automation sidecar (so neither token has to sit in the process
// environment). The pipe then stays open as the liveness signal (EOF = parent
// gone).
type stdinBootstrap struct {
	Token              string `json:"token"`
	MasterKey          string `json:"master_key"`
	MasterKeyCreatedAt string `json:"master_key_created_at"`
	AutomationToken    string `json:"automation_token,omitempty"`
}

// version is overridden at build time with -ldflags "-X main.version=...".
var version = "0.3.4"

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
	stdinLiveness := os.Getenv("VIBE_STDIN_LIVENESS") == "1"
	if cfg.Token == "" && !stdinLiveness {
		logger.Warn("VIBE_API_TOKEN is empty — bearer auth disabled (direct dev run only)")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Stdin bootstrap + liveness pipe (set by the Rust supervisor): the first
	// line is a JSON bootstrap (token + master key), the pipe then stays open
	// for the life of the app; EOF means the parent is gone, so the sidecar
	// shuts itself down instead of becoming an orphan. When VIBE_STDIN_LIVENESS
	// is set the bootstrap is mandatory: a missing, malformed or timed-out
	// bootstrap fails closed instead of starting an unauthenticated API.
	var boot stdinBootstrap
	if stdinLiveness {
		bootCh := make(chan stdinBootstrap, 1)
		errCh := make(chan error, 1)
		go func() {
			r := bufio.NewReader(os.Stdin)
			line, _ := r.ReadBytes('\n')
			var b stdinBootstrap
			if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
				if err := json.Unmarshal(trimmed, &b); err != nil {
					errCh <- fmt.Errorf("stdin bootstrap is not valid JSON: %w", err)
					return
				}
			}
			bootCh <- b
			_, _ = io.Copy(io.Discard, r)
			logger.Info("stdin closed — parent process gone, shutting down")
			stop()
		}()
		select {
		case boot = <-bootCh:
		case err := <-errCh:
			return err
		case <-time.After(2 * time.Second):
			return fmt.Errorf("stdin bootstrap timed out — refusing to start without a bearer token")
		}
		if err := applyStdinBootstrap(cfg, boot); err != nil {
			return err
		}
	}

	secretStore, err := secrets.NewStore(boot.MasterKey, boot.MasterKeyCreatedAt)
	if err != nil {
		return fmt.Errorf("master key: %w", err)
	}
	if secretStore.Available() {
		logger.Info("master key loaded from keyring (via stdin)")
	} else {
		logger.Warn("master key unavailable — encrypted secrets are disabled (fail closed)")
	}

	conn, err := db.Open(ctx, cfg.DBPath())
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer func() { _ = conn.Close() }()

	if err := db.Run(ctx, conn, db.Migrations); err != nil {
		return fmt.Errorf("migrations: %w", err)
	}

	queries := db.NewQueries(conn)
	secretStore.SetSecretCounter(func() int {
		n, err := queries.CountEncryptedSecrets(context.Background())
		if err != nil {
			return 0
		}
		return n
	})
	providerSvc := services.NewProviderService(queries, secretStore, nil)
	workspaceSvc := services.NewWorkspaceService(queries, secretStore)
	sessionSvc := services.NewSessionService(queries)
	plansSvc := services.NewPlansService(queries, sessionSvc)
	sandboxCaps := tools.DetectSandboxCapabilities()
	sandboxPlan := tools.ResolveSandboxPlan(cfg.SandboxMode, sandboxCaps)
	logger.Info("sandbox",
		"mode", cfg.SandboxMode,
		"layers", sandboxPlan.Layers,
		"available", sandboxCaps.Names(),
	)
	registry := tools.NewRegistryWithOptions(tools.Options{
		ShellEnabled: cfg.ShellEnabled,
		ShellTimeout: time.Duration(cfg.ShellTimeoutSeconds) * time.Second,
		SandboxMode:  cfg.SandboxMode,
		SandboxCaps:  &sandboxCaps,
	})
	orchestrator := agent.NewOrchestrator(
		agent.NewRoutingClient(agent.NewOpenAIClient(), agent.NewMessagesClient()),
		registry,
	)
	// App settings: env values seed app_settings on first boot; PATCH /settings
	// persists to SQLite and applies the shell policy live.
	settingsSvc, err := services.NewSettingsService(ctx, queries, services.Settings{
		ShellEnabled:          cfg.ShellEnabled,
		ShellTimeoutSeconds:   cfg.ShellTimeoutSeconds,
		SandboxMode:           cfg.SandboxMode,
		ForceMaxWorkers:       8,
		ForceDefaultWorkers:   3,
		ForceWallClockSeconds: 1800,
		DefaultProviderID:     "prov_climin",
	}, func(current services.Settings) {
		plan := registry.UpdateShellPolicy(current.ShellEnabled, time.Duration(current.ShellTimeoutSeconds)*time.Second, current.SandboxMode)
		logger.Info("shell policy applied", "enabled", current.ShellEnabled, "timeout_seconds", current.ShellTimeoutSeconds, "sandbox_mode", current.SandboxMode, "layers", plan.Layers)
	})
	if err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	// Default provider: the providers table (is_default) is the source of
	// truth; app_settings.default_provider_id mirrors it both ways so Settings
	// → Providers and /settings stay consistent.
	providerSvc.SetOnDefaultChange(func(providerID string) {
		if err := settingsSvc.SetDefaultProvider(context.Background(), providerID); err != nil {
			logger.Warn("default provider setting not synced", "provider", providerID, "error", err)
		}
	})
	settingsSvc.SetDefaultProviderHook(func(ctx context.Context, providerID string) error {
		_, err := providerSvc.SetDefault(ctx, providerID)
		return err
	})

	approvals := policy.NewApprovalManager(policy.DefaultApprovalTimeout)
	questionsSvc := services.NewQuestionsService(queries)
	snapshotSvc := services.NewSnapshotService(queries)
	reportSvc := services.NewReportsService(queries, snapshotSvc)
	reportSvc.ConfigureLessons(services.LessonRuntime{
		Orchestrator: orchestrator,
		Secrets:      secretStore,
		Providers:    providerSvc,
	})
	previewSvc := services.NewPreviewService(queries, settingsSvc, registry)
	plansSvc.SetSnapshots(snapshotSvc)
	safetySvc := services.NewSafetyService(queries, snapshotSvc)
	githubLoginSvc := services.NewGitHubLoginService(queries, workspaceSvc)
	githubLoginSvc.ClientID = cfg.GitHubClientID
	prSvc := services.NewPRService(queries, secretStore, snapshotSvc)
	prSvc.Safety = safetySvc
	prSvc.GitHubAPIBase = cfg.GitHubAPIBase
	prSvc.PushURL = cfg.GitHubPushURL
	attachmentSvc := services.NewAttachmentsService(queries, cfg.DataDir)
	// Boot recovery: interrupted uploads become failed and abandoned uploads
	// older than 24 h are swept; the sweep then runs hourly.
	if failed, swept, recErr := attachmentSvc.Recover(ctx); recErr != nil {
		logger.Warn("attachment recovery failed", "error", recErr)
	} else if failed > 0 || swept > 0 {
		logger.Info("attachment recovery", "failed", failed, "swept", swept)
	}
	go func() {
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if swept, serr := attachmentSvc.SweepAbandoned(ctx); serr != nil {
					logger.Warn("attachment sweep failed", "error", serr)
				} else if swept > 0 {
					logger.Info("attachment sweep", "swept", swept)
				}
			}
		}
	}()
	// Python automation sidecar client (/next, PLAN.md slice queue). When
	// VIBE_AUTOMATION_URL is unset the routes report 503.
	var automationClient *automation.Client
	if cfg.AutomationURL != "" {
		automationClient = automation.NewClient(cfg.AutomationURL, cfg.AutomationToken)
		logger.Info("automation sidecar configured", "url", cfg.AutomationURL)
	} else {
		logger.Warn("automation sidecar not configured — /next and PLAN.md routes are unavailable")
	}

	// Force runtime: worktrees, shared board, major + captain + private loops and
	// budgets (docs/API.md §9). The HTTP handler installs the live-event sink
	// for the SSE stream.
	forceBoard := force.NewBoardService(queries, cfg.DataDir)
	forceWorktrees := force.NewWorktreeManager(cfg.DataDir)
	// Startup GC: reconcile orphaned Force worktrees left by crashes while
	// preserving every non-deleted run recorded in SQLite.
	knownRuns := make(map[string]bool)
	if runs, _, rerr := queries.ListForceRuns(ctx, db.ListParams{Limit: 1000}, db.ForceRunFilter{}); rerr == nil {
		for _, r := range runs {
			knownRuns[r.ID] = true
		}
	}
	if report, gerr := forceWorktrees.ReconcileOrphans(ctx, knownRuns); gerr != nil {
		logger.Warn("force orphan worktree GC failed", "error", gerr)
	} else if report.Removed > 0 || len(report.Kept) > 0 {
		logger.Info("force orphan worktree GC", "removed", report.Removed, "kept", len(report.Kept))
	}
	forceRuntime := force.NewRuntime(force.RuntimeDeps{
		Queries:      queries,
		Board:        forceBoard,
		Worktrees:    forceWorktrees,
		Orchestrator: orchestrator,
		Secrets:      secretStore,
		Settings:     settingsSvc,
		Policy:       policy.Config{ShellEnabled: cfg.ShellEnabled},
		Registry:     registry,
		Providers:    providerSvc,
		Snapshots:    snapshotSvc,
		Reports:      reportSvc,
	})
	forceHandler := httpapi.NewForceHandler(forceRuntime, forceBoard)

	chatHandler := httpapi.NewChatHandler(httpapi.ChatDeps{
		Queries:      queries,
		Secrets:      secretStore,
		Providers:    providerSvc,
		Orchestrator: orchestrator,
		Registry:     registry,
		Approvals:    approvals,
		Policy:       policy.Config{ShellEnabled: cfg.ShellEnabled},
		Settings:     settingsSvc,
		Snapshots:    snapshotSvc,
		Attachments:  attachmentSvc,
		Sessions:     sessionSvc,
		Plans:        plansSvc,
		Questions:    questionsSvc,
		Safety:       safetySvc,
		Reports:      reportSvc,
	})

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
		Version:             version,
		StartedAt:           time.Now(),
		Token:               cfg.Token,
		AllowedHosts:        httpapi.AllowedHostsForPort(port),
		DevOrigins:          os.Getenv("VIBE_DEV_ORIGINS") == "1",
		Secrets:             secretStore,
		DataDir:             cfg.DataDir,
		ConfigDir:           cfg.ConfigDir,
		Providers:           providerSvc,
		Workspaces:          workspaceSvc,
		Sessions:            sessionSvc,
		Chat:                chatHandler,
		RunCommandEnabled:   cfg.ShellEnabled,
		ShellTimeoutSeconds: cfg.ShellTimeoutSeconds,
		SandboxMode:         cfg.SandboxMode,
		SandboxLayers:       sandboxPlan.Layers,
		SandboxAvailable:    sandboxCaps.Names(),
		Settings:            settingsSvc,
		Registry:            registry,
		Snapshots:           snapshotSvc,
		PRs:                 prSvc,
		Attachments:         attachmentSvc,
		Automation:          automationClient,
		Force:               forceHandler,
		Usage:               services.NewUsageService(queries),
		Plans:               plansSvc,
		Questions:           questionsSvc,
		Preview:             previewSvc,
		Safety:              safetySvc,
		GitHubLogin:         githubLoginSvc,
		Reports:             reportSvc,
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

	// Stop any active Force runs and app previews before closing the HTTP
	// server so their goroutines, worktrees and process groups settle.
	forceRuntime.Shutdown()
	previewShutdownCtx, previewCancel := context.WithTimeout(context.Background(), 5*time.Second)
	previewSvc.Shutdown(previewShutdownCtx)
	previewCancel()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return server.Shutdown(shutdownCtx)
}

// applyStdinBootstrap merges the supervisor's stdin bootstrap into cfg and
// enforces the fail-closed contract: a launch through the liveness pipe must
// carry a valid bearer token, and a configured automation sidecar must carry
// its token too (env or stdin).
func applyStdinBootstrap(cfg *config.Config, boot stdinBootstrap) error {
	// The stdin bootstrap is authoritative under VIBE_STDIN_LIVENESS; never let
	// an inherited environment token disagree with the supervisor token.
	cfg.Token = boot.Token
	if len(cfg.Token) < config.MinTokenLength {
		return fmt.Errorf("stdin bootstrap: bearer token missing or shorter than %d characters (fail closed)", config.MinTokenLength)
	}
	if cfg.AutomationURL != "" {
		cfg.AutomationToken = boot.AutomationToken
		if cfg.AutomationToken == "" {
			return fmt.Errorf("VIBE_AUTOMATION_TOKEN: required when VIBE_AUTOMATION_URL is set")
		}
	}
	return nil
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
