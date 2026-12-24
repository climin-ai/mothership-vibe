package httpapi

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/automation"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/secrets"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

// Deps carries the dependencies the router needs. It grows as routes are added
// (db, services, policy, ...).
type Deps struct {
	// Version is reported by GET /api/v1/health and /api/v1/system.
	Version string
	// StartedAt is when the process started; used for uptime_seconds.
	StartedAt time.Time
	// Token is the per-launch bearer token. Empty disables the check (dev).
	Token string
	// AllowedHosts are the exact Host header values accepted (see
	// AllowedHostsForPort). Empty rejects every request (fail closed).
	AllowedHosts []string
	// DevOrigins enables the Vite dev-server origins in CORS (development
	// builds only; VIBE_DEV_ORIGINS=1). Packaged builds allow only the Tauri
	// custom protocol origins.
	DevOrigins bool
	// Secrets holds the keyring master key (may be unavailable: fail closed).
	Secrets *secrets.Store
	// DataDir and ConfigDir are reported by GET /api/v1/system.
	DataDir   string
	ConfigDir string
	// Providers is the provider service (nil disables the provider routes).
	Providers *services.ProviderService
	// Workspaces is the workspace service (nil disables the workspace routes).
	Workspaces *services.WorkspaceService
	// Sessions is the session service (nil disables the session routes).
	Sessions *services.SessionService
	// Chat is the POST /api/v1/chat streaming handler.
	Chat *ChatHandler
	// RunCommandEnabled mirrors VIBE_SHELL_ENABLED for GET /api/v1/system.
	RunCommandEnabled bool
	// ShellTimeoutSeconds mirrors VIBE_SHELL_TIMEOUT_SECONDS.
	ShellTimeoutSeconds int
	// SandboxMode mirrors VIBE_SANDBOX_MODE (auto | off | bwrap).
	SandboxMode string
	// SandboxLayers are the layers engaged for run_command on this host.
	SandboxLayers []string
	// SandboxAvailable are the sandbox capabilities detected on this host.
	SandboxAvailable []string
	// Settings is the live app-settings service (nil → the static shell fields
	// above are reported).
	Settings *services.SettingsService
	// Registry provides the live run_command sandbox plan for GET /system.
	Registry *tools.Registry
	// Snapshots serves GET /workspaces/{id}/diff and POST /workspaces/{id}/revert.
	Snapshots *services.SnapshotService
	// PRs serves POST /workspaces/{id}/pr and GET /workspaces/{id}/prs.
	PRs *services.PRService
	// Attachments serves the session attachment upload/list/raw/delete routes.
	Attachments *services.AttachmentsService
	// Automation is the loopback client for the Python automation sidecar
	// (nil → /automations/* and /workspaces/{id}/plan return 503).
	Automation *automation.Client
	// Force serves the Force routes (nil → /force/* return 503).
	Force *ForceHandler
	// Usage aggregates token usage (nil → /usage/* return 503).
	Usage *services.UsageService
	// Plans owns the Vibe plan proposals (nil → /sessions/{id}/plan/* return 503).
	Plans *services.PlansService
	// Questions owns ask_user question persistence and waiters (VB-11).
	Questions *services.QuestionsService
	// Preview runs and supervises app previews (VB-3; nil → preview routes 503).
	Preview *services.PreviewService
	// Safety scans diffs for secrets/dependencies and gates shipping (VB-5;
	// nil → ship-review routes 503).
	Safety *services.SafetyService
	// GitHubLogin drives the VB-7 GitHub device flow (nil → device routes 503).
	GitHubLogin *services.GitHubLoginService
	// Reports owns persisted final reports for human review (Phase 9 MR-16).
	Reports *services.ReportsService
}

// NewRouter builds the HTTP handler with every route mounted under /api/v1.
// Middleware: panic recovery, standard headers, loopback-peer + exact Host
// guard, CORS for webview origins and the bearer-token check (public:
// GET /api/v1/health).
func NewRouter(deps Deps) http.Handler {
	if deps.StartedAt.IsZero() {
		deps.StartedAt = time.Now()
	}
	if deps.Version == "" {
		deps.Version = "0.1.0"
	}

	r := chi.NewRouter()
	r.Use(recoverer)
	r.Use(standardHeaders)
	r.Use(loopbackGuardMiddleware(deps.AllowedHosts))
	r.Use(corsMiddleware(deps.DevOrigins))
	r.Use(bearerAuthMiddleware(deps.Token))

	r.Route("/api/v1", func(api chi.Router) {
		api.Get("/health", healthHandler(deps))
		api.Get("/system", systemHandler(deps))

		api.Get("/settings", getSettingsHandler(deps))
		api.Patch("/settings", patchSettingsHandler(deps))

		api.Get("/providers", listProvidersHandler(deps))
		api.Post("/providers", createProviderHandler(deps))
		api.Get("/providers/{id}", getProviderHandler(deps))
		api.Patch("/providers/{id}", updateProviderHandler(deps))
		api.Delete("/providers/{id}", deleteProviderHandler(deps))
		api.Get("/providers/{id}/models", providerModelsHandler(deps))

		api.Get("/workspaces", listWorkspacesHandler(deps))
		api.Post("/workspaces", createWorkspaceHandler(deps))
		api.Get("/workspaces/{id}", getWorkspaceHandler(deps))
		api.Patch("/workspaces/{id}", updateWorkspaceHandler(deps))
		api.Delete("/workspaces/{id}", deleteWorkspaceHandler(deps))
		api.Get("/workspaces/{id}/diff", workspaceDiffHandler(deps))
		api.Get("/workspaces/{id}/ship-review", shipReviewHandler(deps))
		api.Post("/workspaces/{id}/ship-review/audit", shipReviewAuditHandler(deps))
		api.Post("/workspaces/{id}/revert", revertWorkspaceHandler(deps))
		api.Get("/sessions/{id}/checkpoints", checkpointsHandler(deps))
		api.Post("/sessions/{id}/checkpoints", checkpointsHandler(deps))
		api.Post("/sessions/{id}/checkpoints/{checkpoint_id}/restore", checkpointsHandler(deps))
		api.Post("/workspaces/{id}/git/init", initWorkspaceGitHandler(deps))
		api.Post("/workspaces/{id}/github/device", githubDeviceStartHandler(deps))
		api.Post("/workspaces/{id}/github/device/poll", githubDevicePollHandler(deps))
		api.Post("/workspaces/{id}/export/zip", exportWorkspaceZipHandler(deps))
		api.Post("/workspaces/{id}/pr", createPRHandler(deps))
		api.Get("/workspaces/{id}/prs", listPRsHandler(deps))
		api.Get("/workspaces/{id}/plan", workspacePlanHandler(deps))
		api.Get("/workspaces/{id}/files", workspaceFilesHandler(deps))
		api.Get("/workspaces/{id}/file", workspaceFileHandler(deps))
		api.Post("/workspaces/{id}/preview/start", previewStartHandler(deps))
		api.Post("/workspaces/{id}/preview/stop", previewStopHandler(deps))
		api.Get("/workspaces/{id}/preview", previewStatusHandler(deps))

		api.Post("/automations/next", automationNextHandler(deps))
		api.Post("/automations/next/complete", automationNextCompleteHandler(deps))

		api.Get("/sessions", listSessionsHandler(deps))
		api.Post("/sessions", createSessionHandler(deps))
		api.Get("/sessions/{id}", getSessionHandler(deps))
		api.Patch("/sessions/{id}", updateSessionHandler(deps))
		api.Delete("/sessions/{id}", deleteSessionHandler(deps))
		api.Get("/sessions/{id}/messages", listSessionMessagesHandler(deps))
		api.Get("/sessions/{id}/runs", listSessionRunsHandler(deps))
		api.Get("/sessions/{id}/search", searchSessionMessagesHandler(deps))
		api.Get("/sessions/{id}/grants", listSessionGrantsHandler(deps))
		api.Get("/sessions/{id}/export", exportSessionHandler(deps))
		api.Post("/sessions/{id}/fork", forkSessionHandler(deps))
		api.Get("/sessions/{id}/plan", latestSessionPlanHandler(deps))
		api.Patch("/sessions/{id}/plan", editSessionPlanHandler(deps))
		api.Post("/sessions/{id}/plan/approve", approveSessionPlanHandler(deps))
		api.Post("/sessions/{id}/plan/reject", rejectSessionPlanHandler(deps))
		api.Post("/sessions/{id}/plan/progress", sessionPlanProgressHandler(deps))
		api.Get("/sessions/{id}/questions", listSessionQuestionsHandler(deps))
		api.Get("/sessions/{id}/reports", listSessionReportsHandler(deps))
		api.Get("/reports/{id}", getReportHandler(deps))
		api.Post("/reports/{id}/review", reviewReportHandler(deps))
		api.Post("/reports/{id}/lesson", proposeReportLessonHandler(deps))
		api.Post("/questions/{id}/answer", answerQuestionHandler(deps))
		api.Post("/sessions/{id}/convert", convertSessionHandler(deps))
		api.Post("/sessions/{id}/compact", func(w http.ResponseWriter, r *http.Request) {
			if deps.Chat == nil {
				writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Chat service unavailable", nil)
				return
			}
			deps.Chat.Compact(w, r)
		})
		api.Get("/sessions/{id}/attachments", listSessionAttachmentsHandler(deps))
		api.Post("/sessions/{id}/attachments", uploadSessionAttachmentHandler(deps))
		api.Get("/attachments/{id}", getAttachmentHandler(deps))
		api.Get("/attachments/{id}/raw", rawAttachmentHandler(deps))
		api.Delete("/attachments/{id}", deleteAttachmentHandler(deps))
		api.Delete("/sessions/{id}/grants/{grant_id}", deleteSessionGrantHandler(deps))
		api.Get("/search/messages", searchMessagesHandler(deps))

		api.Get("/usage/summary", usageSummaryHandler(deps))
		api.Delete("/usage", clearUsageHandler(deps))

		api.Post("/chat", func(w http.ResponseWriter, r *http.Request) {
			if deps.Chat == nil {
				writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Chat service unavailable", nil)
				return
			}
			deps.Chat.ServeHTTP(w, r)
		})
		api.Post("/runs/{id}/approvals", func(w http.ResponseWriter, r *http.Request) {
			if deps.Chat == nil {
				writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Chat service unavailable", nil)
				return
			}
			deps.Chat.ResolveApproval(w, r)
		})

		mountForceRoutes(api, deps)
	})

	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, CodeNotFound, "Route not found", nil)
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusMethodNotAllowed, CodeMethodNotAllowed, "Method not allowed", nil)
	})
	return r
}

// recoverer converts a panic into the standard 500 envelope instead of a
// dropped connection.
func recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				writeError(w, http.StatusInternalServerError, CodeInternalError, "Internal server error", nil)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func standardHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// mountForceRoutes registers the Force routes (docs/API.md §9) under /api/v1.
// When the Force handler is not configured every route answers 503.
func mountForceRoutes(api chi.Router, deps Deps) {
	if deps.Force == nil {
		unavailable := func(w http.ResponseWriter, _ *http.Request) {
			writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Force runtime unavailable", nil)
		}
		api.Post("/force", unavailable)
		api.Get("/force", unavailable)
		api.Get("/force/{id}", unavailable)
		api.Get("/force/{id}/stream", unavailable)
		api.Post("/force/{id}/message", unavailable)
		api.Post("/force/{id}/stop", unavailable)
		api.Post("/force/{id}/continue", unavailable)
		api.Get("/force/{id}/diffs", unavailable)
		api.Post("/force/{id}/apply", unavailable)
		api.Get("/force/{id}/board", unavailable)
		api.Get("/force/{id}/tasks", unavailable)
		api.Get("/force/{id}/report", unavailable)
		api.Post("/force/{id}/report", unavailable)
		api.Delete("/force/{id}", unavailable)
		return
	}
	api.Post("/force", deps.Force.Launch)
	api.Get("/force", deps.Force.List)
	api.Get("/force/{id}", deps.Force.Get)
	api.Get("/force/{id}/stream", deps.Force.Stream)
	api.Post("/force/{id}/message", deps.Force.Message)
	api.Post("/force/{id}/stop", deps.Force.Stop)
	api.Post("/force/{id}/continue", deps.Force.Continue)
	api.Get("/force/{id}/diffs", deps.Force.Diffs)
	api.Post("/force/{id}/apply", deps.Force.Apply)
	api.Get("/force/{id}/board", deps.Force.Board)
	api.Get("/force/{id}/tasks", deps.Force.Tasks)
	api.Get("/force/{id}/report", deps.Force.LatestReport)
	api.Post("/force/{id}/report", deps.Force.Report)
	api.Delete("/force/{id}", deps.Force.Delete)
}
