import { PERMISSION_MODE_LABELS } from '@mothership/shared';
import { shellState, shellStatusLabel } from '@/lib/capabilities';
import { cn, formatTokensPerSecond } from '@/lib/utils';
import { useInspectorStore } from '@/store/inspector-store';
import { useSessionStore } from '@/store/session-store';
import { useForceStore } from '@/store/force-store';
import { forceStatusLine } from '@/lib/force-ui';
import { useWorkspaceStore } from '@/store/workspace-store';

const QUIET_BUTTON =
  'shrink-0 rounded px-1 text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring';

/**
 * Status strip (DESIGN.md §5.6 / §6.2): `h-6`, mono micro text.
 *
 * Left: `● live` / `● ready`, `workspace@branch`, `N changed`. Right: shell
 * status from the effective composer mode + confirmed permission, permission
 * label, Force status, `tok/s`, API health and `Settings / About`. Status is
 * text plus a 6px dot, never a filled chip.
 */
export function StatusStrip() {
  const {
    activeWorkspace,
    appMode,
    system,
    healthy,
    healthLoading,
    inspectorOpen,
    inspectorTab,
    openInspector,
    openSettings,
  } = useWorkspaceStore();
  const { activeSession, streaming, tokensPerSecond, liveMode, livePermissionMode } =
    useSessionStore();
  const { diff, diffLoaded, diffLoading, diffError } = useInspectorStore();

  const isChatMode = appMode === 'chat';
  const effectiveMode = liveMode ?? activeSession?.mode ?? null;
  const effectivePermission = livePermissionMode ?? activeSession?.permission_mode ?? null;
  const shell = shellState(system, effectiveMode, effectivePermission);
  const shellLabel = isChatMode ? null : shellStatusLabel(shell);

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

  // P5.7: the Force readout comes from the live run in the Force store.
  const { run: forceRun, activeRun: activeForceRun } = useForceStore();
  const forceLine = forceStatusLine(activeForceRun ?? forceRun);
  const forceActive = forceLine !== null;

  const apiLabel = healthLoading ? 'API checking…' : healthy ? 'API OK' : 'API DOWN';
  const apiDotClass = healthLoading
    ? 'bg-muted-foreground'
    : healthy
      ? 'bg-success-text'
      : 'bg-error-text';

  const filesActive = inspectorOpen && inspectorTab === 'files';

  return (
    <footer
      aria-label="Status strip"
      className="flex h-6 shrink-0 items-center justify-between gap-2 overflow-hidden border-t border-border px-2.5 font-mono text-micro leading-4 text-muted-foreground"
    >
      <div className="flex min-w-0 flex-1 items-center gap-2 overflow-hidden">
        <span className="flex shrink-0 items-center gap-1.5">
          <span
            aria-hidden="true"
            className={cn(
              'h-1.5 w-1.5 rounded-full',
              streaming ? 'bg-primary' : 'bg-muted-foreground',
            )}
          />
          <span className={streaming ? 'text-primary-text' : 'text-muted-foreground'}>
            {streaming ? 'live' : 'ready'}
          </span>
        </span>

        <span className="min-w-0 truncate" title={activeWorkspace?.local_path}>
          {isChatMode
            ? 'Chat Mode (no repo)'
            : activeWorkspace
              ? activeWorkspace.is_git_repo
                ? `${activeWorkspace.slug}@${activeWorkspace.default_branch}`
                : `${activeWorkspace.slug} (no git)`
              : 'No open workspace'}
        </span>

        {!isChatMode ? (
          <button
            type="button"
            onClick={() => openInspector('files')}
            aria-pressed={filesActive}
            aria-label={
              !activeWorkspace
                ? 'Open Files panel'
                : diffError
                  ? 'Open Files panel (changes unavailable)'
                  : diffReady && diff
                    ? `Open Files panel (${diff.files_changed} changed files)`
                    : 'Open Files panel (loading changes)'
            }
            title={diffError ? diffError : 'Open Files panel'}
            className={QUIET_BUTTON}
          >
            {changedLabel}
          </button>
        ) : null}
      </div>

      <div className="flex min-w-0 shrink-0 items-center gap-2">
        {shellLabel ? (
          <span className="hidden shrink-0 sm:inline" title={shell.title}>
            {shellLabel}
          </span>
        ) : null}
        {!isChatMode && effectivePermission ? (
          <span className="hidden shrink-0 md:inline">
            {PERMISSION_MODE_LABELS[effectivePermission]}
          </span>
        ) : null}
        {forceActive ? <span className="hidden shrink-0 lg:inline">{forceLine}</span> : null}
        <span className="hidden shrink-0 sm:inline">{formatTokensPerSecond(tokensPerSecond)}</span>
        <span className="flex shrink-0 items-center gap-1.5">
          <span aria-hidden="true" className={cn('h-1.5 w-1.5 rounded-full', apiDotClass)} />
          <span>{apiLabel}</span>
        </span>
        <button
          type="button"
          onClick={(event) => openSettings(event.currentTarget)}
          className={QUIET_BUTTON}
        >
          Settings / About
        </button>
      </div>
    </footer>
  );
}
