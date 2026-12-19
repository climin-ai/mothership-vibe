import { useEffect, useId, useState, type FormEvent } from 'react';
import { FolderOpen, GitBranch, Lock, Shield } from '@neaticons/react';
import { Spinner } from '@/components/ui/spinner';
import { PERMISSION_MODE_LABELS } from '@mothership/shared';
import { ApiClientError, api, type WorkspacePullRequest } from '@/lib/api';
import { formatShippedPrDate, safePullRequestUrl } from '@/lib/shipped-prs';
import { pullRequestHistoryLabel } from '@/lib/diff-review';
import { timelineWidthClass, usePreferences } from '@/lib/preferences';
import { cn } from '@/lib/utils';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { RemoveWorkspaceDialog } from '@/components/modals/RemoveWorkspaceDialog';
import { useOpenFolder } from '@/hooks/use-open-folder';
import { useInspectorStore } from '@/store/inspector-store';
import { useSessionStore } from '@/store/session-store';
import { useWorkspaceStore } from '@/store/workspace-store';

const PRIMARY_BUTTON =
  'inline-flex h-8 items-center justify-center gap-1.5 rounded-md bg-primary px-3 text-ui font-medium text-primary-foreground shadow-highlight transition-colors duration-150 hover:bg-primary-hover focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:bg-muted disabled:text-muted-foreground';

const SECONDARY_BUTTON =
  'inline-flex h-8 items-center justify-center gap-1.5 rounded-md border border-border bg-muted px-3 text-ui text-foreground transition-colors duration-150 hover:border-border-strong hover:bg-accent focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring';

/**
 * Canvas empty states and the workspace overview (DESIGN.md §5.13 / §6.1):
 * `No workspaces yet` → `Open Folder`; `No open workspace`; or, with an open
 * workspace and no session, its local-folder facts, PAT form, PLAN.md hint
 * and pull requests.
 */
export function WorkspaceDetails({ onOpenTour }: { onOpenTour?: (trigger?: HTMLElement) => void }) {
  const { workspaces, openWorkspaceIds, activeWorkspace, selectWorkspace, refresh } =
    useWorkspaceStore();
  const { plan, prsVersion } = useInspectorStore();
  const { selectedProvider, createSession } = useSessionStore();
  const openFolder = useOpenFolder();
  const preferences = usePreferences();
  const timelineMaxWidth = timelineWidthClass(preferences.timelineWidth);

  const patInputId = useId();
  const [patFormOpen, setPatFormOpen] = useState(false);
  const [patValue, setPatValue] = useState('');
  const [patSaving, setPatSaving] = useState(false);
  const [patError, setPatError] = useState<string | null>(null);
  const [prs, setPrs] = useState<WorkspacePullRequest[]>([]);
  const [prsLoading, setPrsLoading] = useState(false);
  const [prsError, setPrsError] = useState<string | null>(null);
  const [prsReload, setPrsReload] = useState(0);
  const [removeOpen, setRemoveOpen] = useState(false);
  const [creating, setCreating] = useState(false);

  const activeWorkspaceId = activeWorkspace?.id ?? null;

  useEffect(() => {
    setPatFormOpen(false);
    setPatValue('');
    setPatSaving(false);
    setPatError(null);
  }, [activeWorkspaceId]);

  // Load Shipped PRs for the active workspace, cancelling stale responses.
  useEffect(() => {
    if (!activeWorkspaceId) {
      setPrs([]);
      setPrsLoading(false);
      setPrsError(null);
      return;
    }

    let cancelled = false;
    setPrs([]);
    setPrsLoading(true);
    setPrsError(null);

    void (async () => {
      try {
        const result = await api.workspaces.prs(activeWorkspaceId);
        if (!cancelled) setPrs(result.items);
        let all = result.items;
        let cursor = result.next_cursor;
        while (!cancelled && result.has_more && cursor) {
          const page = await api.workspaces.prs(activeWorkspaceId, { limit: 100, cursor });
          if (page.items.length === 0) break;
          all = [...all, ...page.items];
          cursor = page.next_cursor;
          if (!page.has_more) break;
        }
        if (!cancelled) setPrs(all);
      } catch (caught) {
        if (!cancelled) {
          setPrs([]);
          setPrsError(
            caught instanceof ApiClientError ? caught.message : 'Could not load pull requests.',
          );
        }
      } finally {
        if (!cancelled) setPrsLoading(false);
      }
    })();

    return () => {
      cancelled = true;
    };
  }, [activeWorkspaceId, prsReload, prsVersion]);

  if (!activeWorkspace) {
    const openWorkspaces = openWorkspaceIds
      .map((id) => workspaces.find((workspace) => workspace.id === id))
      .filter((workspace): workspace is NonNullable<typeof workspace> => Boolean(workspace));

    if (workspaces.length > 0 && openWorkspaces.length > 0) {
      return (
        <div
          className={cn(
            'flex flex-1 flex-col items-center justify-center px-6 py-10 text-center',
            timelineMaxWidth,
            'mx-auto w-full',
          )}
        >
          <h1 className="text-display text-foreground">Select an open workspace</h1>
          <p className="mt-1 max-w-sm text-body text-muted-foreground">
            An open workspace tab is available. Choose it to continue.
          </p>
          <div className="mt-4 flex flex-wrap items-center justify-center gap-2">
            {openWorkspaces.map((workspace) => (
              <button
                key={workspace.id}
                type="button"
                onClick={() => selectWorkspace(workspace.id)}
                className={cn(PRIMARY_BUTTON, 'max-w-full truncate')}
              >
                Open {workspace.name}
              </button>
            ))}
          </div>
        </div>
      );
    }

    const firstRun = workspaces.length === 0;
    return (
      <div className="flex min-h-0 flex-1 flex-col items-center justify-center overflow-y-auto px-6 py-10">
        <div className="flex max-w-md flex-col items-center gap-2 text-center">
          <span
            aria-hidden="true"
            className="grid h-10 w-10 place-items-center rounded-lg border border-border bg-muted text-muted-foreground"
          >
            <FolderOpen className="h-4 w-4" />
          </span>
          <h1 className="text-display text-foreground">
            {firstRun ? 'No workspaces yet' : 'No open workspace'}
          </h1>
          <p className="text-body text-muted-foreground">
            Open a folder to start. Mothership Vibe works on local folders — nothing is uploaded
            until you ask the agent to act.
          </p>
          <div className="mt-3 flex flex-wrap items-center justify-center gap-2">
            <button type="button" onClick={() => void openFolder()} className={PRIMARY_BUTTON}>
              <FolderOpen aria-hidden="true" className="h-3.5 w-3.5" />
              <span>Open Folder</span>
            </button>
            {!firstRun ? (
              <button
                type="button"
                onClick={() => selectWorkspace(workspaces[0]!.id)}
                className={cn(SECONDARY_BUTTON, 'max-w-full truncate')}
              >
                Open {workspaces[0]!.name}
              </button>
            ) : null}
            {onOpenTour ? (
              <button
                type="button"
                onClick={(event) => onOpenTour(event.currentTarget)}
                className={SECONDARY_BUTTON}
              >
                Welcome Tour
              </button>
            ) : null}
          </div>
        </div>
      </div>
    );
  }

  async function handleSavePat(event: FormEvent<HTMLFormElement>): Promise<void> {
    event.preventDefault();
    if (!activeWorkspace || patSaving) return;

    const trimmed = patValue.trim();
    if (trimmed.length === 0) return;

    setPatSaving(true);
    setPatError(null);

    try {
      await api.workspaces.update(activeWorkspace.id, { github_pat: trimmed });
      setPatValue('');
      setPatFormOpen(false);
      await refresh();
    } catch (caught) {
      setPatError(
        caught instanceof ApiClientError
          ? caught.message
          : 'Could not save the GitHub access token. Check that the sidecar is running and retry.',
      );
    } finally {
      setPatSaving(false);
    }
  }

  async function handleNewSession(): Promise<void> {
    if (creating || !selectedProvider) return;
    setCreating(true);
    await createSession();
    setCreating(false);
  }

  const hasRunnablePlan = plan?.has_plan_md === true;

  return (
    <div className="min-h-0 flex-1 overflow-y-auto">
      <section
        aria-label="Workspace details"
        className={cn('mx-auto flex w-full flex-col gap-3 px-6 py-6 sm:px-8', timelineMaxWidth)}
      >
        <div className="rounded-lg border border-border bg-card p-4 shadow-highlight">
          <div className="flex flex-wrap items-start justify-between gap-2">
            <div className="min-w-0 flex-1">
              <p className="label-micro">Workspace</p>
              <p className="mt-1 truncate text-display text-foreground">{activeWorkspace.name}</p>
              <p
                className="mt-1 break-all font-mono text-code text-muted-foreground"
                title={activeWorkspace.local_path}
              >
                {activeWorkspace.local_path}
              </p>
            </div>
            <div className="flex shrink-0 flex-wrap items-center gap-2">
              {onOpenTour ? (
                <button
                  type="button"
                  onClick={(event) => onOpenTour(event.currentTarget)}
                  className={SECONDARY_BUTTON}
                >
                  Welcome Tour
                </button>
              ) : null}
              <button
                type="button"
                onClick={() => setRemoveOpen(true)}
                className="inline-flex h-8 items-center justify-center rounded-md border border-error-border bg-error-bg px-3 text-ui text-error-text transition-colors duration-150 hover:bg-error-border hover:text-error-text focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
              >
                Remove workspace
              </button>
            </div>
          </div>

          {selectedProvider ? (
            <div className="mt-4 flex flex-wrap items-center gap-2">
              <Button type="button" onClick={() => void handleNewSession()} disabled={creating}>
                {creating ? (
                  <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
                ) : null}
                <span>{creating ? 'Starting…' : 'New session'}</span>
              </Button>
              <span className="text-ui text-muted-foreground">
                Start a Code session in this folder to prompt the agent.
              </span>
            </div>
          ) : (
            <p className="mt-4 text-ui text-warning-text">
              Connect an AI provider in Settings to start a session in this workspace.
            </p>
          )}
        </div>

        <div className="rounded-lg border border-border bg-card p-3 shadow-highlight">
          <div className="grid gap-3 sm:grid-cols-3">
            <div className="min-w-0">
              <p className="label-micro">Git</p>
              {activeWorkspace.is_git_repo ? (
                <p className="mt-1 flex items-center gap-1.5 font-mono text-code text-foreground">
                  <GitBranch aria-hidden="true" className="h-3 w-3 shrink-0 text-success-text" />
                  {activeWorkspace.default_branch}
                </p>
              ) : (
                <p className="mt-1 text-ui text-muted-foreground">
                  Not a git repository. Force mode and PR shipping need git; the folder still works
                  as a workspace.
                </p>
              )}
            </div>

            <div className="min-w-0">
              <p className="label-micro">Permission</p>
              <p className="mt-1 flex items-center gap-1.5 text-code text-foreground">
                <Shield aria-hidden="true" className="h-3 w-3 shrink-0 text-muted-foreground" />
                {PERMISSION_MODE_LABELS[activeWorkspace.default_permission_mode]}
              </p>
            </div>

            <div className="min-w-0">
              <p className="label-micro">GitHub access token</p>
              <div className="mt-1 flex flex-wrap items-center gap-1.5">
                <Lock aria-hidden="true" className="h-3 w-3 shrink-0 text-muted-foreground" />
                <Badge variant={activeWorkspace.has_pat ? 'secondary' : 'outline'}>
                  {activeWorkspace.has_pat ? 'configured' : 'not configured'}
                </Badge>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={patSaving}
                  onClick={() => {
                    setPatFormOpen((open) => !open);
                    setPatError(null);
                  }}
                >
                  {activeWorkspace.has_pat ? 'Replace token' : 'Add token'}
                </Button>
              </div>

              {patFormOpen ? (
                <form
                  onSubmit={(event) => void handleSavePat(event)}
                  className="mt-2 flex flex-col gap-1.5"
                >
                  <label htmlFor={patInputId} className="sr-only">
                    GitHub access token
                  </label>
                  <input
                    id={patInputId}
                    type="password"
                    autoComplete="off"
                    value={patValue}
                    disabled={patSaving}
                    onChange={(event) => setPatValue(event.target.value)}
                    placeholder="Paste a GitHub access token"
                    className="min-w-0 rounded-md border border-border-strong bg-background px-2 py-1 font-mono text-code text-foreground placeholder:text-muted-foreground transition-colors duration-150 hover:border-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:bg-sidebar"
                  />
                  <div className="flex flex-wrap items-center gap-1.5">
                    <Button
                      type="submit"
                      size="sm"
                      disabled={patSaving || patValue.trim().length === 0}
                    >
                      {patSaving ? (
                        <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
                      ) : null}
                      <span>{patSaving ? 'Saving…' : 'Save token'}</span>
                    </Button>
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      disabled={patSaving}
                      onClick={() => {
                        setPatFormOpen(false);
                        setPatValue('');
                        setPatError(null);
                      }}
                    >
                      Cancel
                    </Button>
                  </div>
                  <p className="text-micro text-muted-foreground">
                    Stored encrypted in the system keyring; never shown again.
                  </p>
                </form>
              ) : null}

              {patError ? (
                <p role="alert" className="mt-1.5 text-micro text-error-text">
                  {patError}
                </p>
              ) : null}
            </div>
          </div>
        </div>

        {hasRunnablePlan ? (
          <div className="rounded-lg border border-primary-border bg-primary-surface p-3">
            <p className="label-micro text-primary-text">PLAN.md detected</p>
            <p className="mt-1 text-ui text-primary-text">
              <code className="font-mono">/next</code> can run the next unchecked task in this
              workspace.
            </p>
          </div>
        ) : null}

        <div className="rounded-lg border border-border bg-card p-3 shadow-highlight">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <p className="label-micro">
              Pull Requests
              {prs.length > 0 ? (
                <span className="ms-2 font-mono normal-case tracking-normal text-muted-foreground">
                  {pullRequestHistoryLabel(prs)}
                </span>
              ) : null}
            </p>
            <Button
              type="button"
              variant="ghost"
              size="sm"
              disabled={prsLoading}
              onClick={() => setPrsReload((current) => current + 1)}
            >
              Refresh
            </Button>
          </div>

          {prsLoading ? (
            <p className="mt-1.5 flex items-center gap-1.5 text-ui text-muted-foreground">
              <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
              Loading pull requests…
            </p>
          ) : prsError ? (
            <div
              role="alert"
              className="mt-1.5 flex flex-wrap items-center gap-2 text-ui text-error-text"
            >
              <span>{prsError}</span>
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => setPrsReload((current) => current + 1)}
              >
                Retry
              </Button>
            </div>
          ) : prs.length === 0 ? (
            <p className="mt-1.5 text-ui text-muted-foreground">
              No pull requests yet. Open a PR from a diff card.
            </p>
          ) : (
            <ul className="mt-2 flex flex-col gap-1.5">
              {prs.map((pr) => {
                const safeUrl = safePullRequestUrl(pr.pr_url);
                return (
                  <li
                    key={pr.id}
                    className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border bg-card px-2 py-1.5"
                  >
                    <span className="min-w-0 flex-1">
                      <span className="block truncate text-ui text-foreground">
                        {pr.pr_number !== null ? `PR #${pr.pr_number}` : 'Pull request pending'} ·{' '}
                        {pr.title}
                      </span>
                      <span className="block text-micro text-muted-foreground">
                        {pr.branch_name ? (
                          <>
                            <span className="font-mono">{pr.branch_name}</span> ·{' '}
                          </>
                        ) : null}
                        {pr.status} · {formatShippedPrDate(pr.created_at)}
                      </span>
                    </span>
                    {safeUrl ? (
                      <a
                        href={safeUrl}
                        target="_blank"
                        rel="noreferrer"
                        className="shrink-0 text-ui font-semibold text-success-text underline-offset-2 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                      >
                        Open pull request
                      </a>
                    ) : null}
                  </li>
                );
              })}
            </ul>
          )}
        </div>

        <RemoveWorkspaceDialog
          workspace={activeWorkspace}
          open={removeOpen}
          onOpenChange={setRemoveOpen}
        />
      </section>
    </div>
  );
}
