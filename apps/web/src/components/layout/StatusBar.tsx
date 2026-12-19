import { PERMISSION_MODE_LABELS } from '@mothership/shared';
import { shellState } from '@/lib/capabilities';
import { cn, formatTokensPerSecond } from '@/lib/utils';
import { useInspectorStore } from '@/store/inspector-store';
import { useSessionStore } from '@/store/session-store';
import { useWorkspaceStore } from '@/store/workspace-store';

/**
 * G5 — 28px bottom IDE status bar (DESIGN.md §5.6).
 *
 * Shows the live/idle dot, workspace@branch, changed-files shortcut, production
 * shell policy, permission, throughput and a quick Settings/About trigger.
 * Toggleable from Settings → Preferences.
 */
export function StatusBar() {
  const {
    activeWorkspace,
    appMode,
    system,
    healthy,
    healthLoading,
    drawer,
    setDrawer,
    openSettings,
  } = useWorkspaceStore();
  const { activeSession, streaming, tokensPerSecond, liveMode, livePermissionMode } =
    useSessionStore();
  const { diff, diffLoaded, diffLoading, diffError } = useInspectorStore();
  const isChatMode = appMode === 'chat';
  const codeStatusLabel = streaming ? 'session streaming' : 'ready';

  const effectiveMode = liveMode ?? activeSession?.mode ?? null;
  const effectivePermission = livePermissionMode ?? activeSession?.permission_mode ?? null;
  // Command status labels come from shellState: Commands off, Commands unavailable,
  // Commands off in Plan/Ask, Commands read-only.
  const shell = shellState(system, effectiveMode, effectivePermission);
  const shellLabel = shell.available ? null : shell.label;
  const shellTitle = shell.title;
  const diffReady = Boolean(
    activeWorkspace &&
    diffLoaded &&
    diff &&
    !diffLoading &&
    !diffError &&
    diff.workspace_id === activeWorkspace.id,
  );
  const changedLabel = !activeWorkspace
    ? '—'
    : diffReady && diff
      ? `${diff.files_changed} changed`
      : diffError
        ? 'changes unavailable'
        : 'loading changes…';

  return (
    <footer
      aria-label="Status bar"
      className="flex h-7 shrink-0 items-center justify-between gap-2 overflow-hidden border-t border-border bg-sidebar px-2.5 py-0.5 font-mono text-micro leading-4 text-muted-foreground"
    >
      <div className="flex min-w-0 flex-1 items-center gap-2 overflow-hidden">
        <span className="flex shrink-0 items-center gap-1.5">
          <span
            aria-hidden="true"
            className={cn(
              'h-1.5 w-1.5 rounded-full',
              streaming ? 'bg-success-text' : 'bg-muted-foreground',
            )}
          />
          <span className="text-muted-foreground">
            {isChatMode ? (streaming ? 'live' : 'ready') : codeStatusLabel}
          </span>
        </span>

        <span className="min-w-0 truncate" title={activeWorkspace?.repo_url}>
          {isChatMode
            ? 'Chat Mode (no repository)'
            : activeWorkspace
              ? `${activeWorkspace.slug}@${activeWorkspace.default_branch}`
              : 'No open workspace'}
        </span>

        {!isChatMode ? (
          <button
            type="button"
            onClick={() => setDrawer(drawer === 'files' ? null : 'files')}
            aria-label={
              !activeWorkspace
                ? 'Open server files'
                : diffError
                  ? 'Open server files (changes unavailable)'
                  : diffReady && diff
                    ? `Open server files (${diff.files_changed} changed files)`
                    : 'Open server files (loading changes)'
            }
            title={diffError ? diffError : undefined}
            className="shrink-0 rounded px-1 text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
          >
            {changedLabel}
          </button>
        ) : null}
      </div>

      <div className="flex min-w-0 shrink-0 items-center gap-2">
        {!isChatMode && shellLabel ? (
          <span className="hidden shrink-0 items-center gap-1.5 sm:inline-flex" title={shellTitle}>
            <span aria-hidden="true" className="h-1.5 w-1.5 rounded-full bg-warning-text" />
            <span className="text-muted-foreground">{shellLabel}</span>
          </span>
        ) : null}
        {!isChatMode && effectivePermission ? (
          <span className="hidden shrink-0 text-muted-foreground md:inline">
            {PERMISSION_MODE_LABELS[effectivePermission]}
          </span>
        ) : null}
        <span className="hidden shrink-0 text-muted-foreground sm:inline">
          {formatTokensPerSecond(tokensPerSecond)}
        </span>
        <span
          className="hidden shrink-0 items-center gap-1.5 sm:inline-flex"
          title={
            healthLoading
              ? 'Checking server health'
              : healthy
                ? 'Server is healthy'
                : 'Server is unavailable'
          }
        >
          <span
            aria-hidden="true"
            className={cn(
              'h-1.5 w-1.5 rounded-full',
              healthLoading ? 'bg-muted-foreground' : healthy ? 'bg-success-text' : 'bg-error-text',
            )}
          />
          <span className="text-muted-foreground">
            {healthLoading ? 'Server checking…' : healthy ? 'Server OK' : 'Server down'}
          </span>
        </span>
        <button
          type="button"
          onClick={(event) => openSettings(event.currentTarget)}
          className="shrink-0 rounded px-1 text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
        >
          Settings / About
        </button>
      </div>
    </footer>
  );
}
