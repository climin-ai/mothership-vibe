import { useEffect, useId, useState, type FormEvent } from 'react';
import { Lock, Shield } from '@neaticons/react';
import { Spinner } from '@/components/ui/spinner';
import { PERMISSION_MODE_LABELS } from '@mothership/shared';
import { ApiClientError, api, type WorkspacePullRequest } from '@/lib/api';
import { formatShippedPrDate, safePullRequestUrl } from '@/lib/shipped-prs';
import { timelineWidthClass, usePreferences } from '@/lib/preferences';
import { cn } from '@/lib/utils';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent } from '@/components/ui/card';
import { RemoveWorkspaceDialog } from '@/components/modals/RemoveWorkspaceDialog';
import { useInspectorStore } from '@/store/inspector-store';
import { useWorkspaceStore } from '@/store/workspace-store';

/**
 * Repository summary shown when no session is selected (DESIGN.md §6.2).
 *
 * One card per fact, so the empty state still tells the operator what the
 * workspace is and whether `/next` is available. R2 adds an inline PAT form and
 * reads the live plan so `/next` is only advertised for runnable slices.
 */
export function WorkspaceDetails({ onOpenTour }: { onOpenTour?: (trigger?: HTMLElement) => void }) {
  const {
    workspaces,
    openWorkspaceIds,
    activeWorkspace,
    selectWorkspace,
    openCloneModal,
    refresh,
  } = useWorkspaceStore();
  const { plan } = useInspectorStore();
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

  const activeWorkspaceId = activeWorkspace?.id ?? null;

  useEffect(() => {
    setPatFormOpen(false);
    setPatValue('');
    setPatSaving(false);
    setPatError(null);
  }, [activeWorkspaceId]);

  // G1: load Shipped PRs for the active workspace, cancelling stale responses
  // when the operator switches workspaces or unmounts.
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
  }, [activeWorkspaceId, prsReload]);

  if (!activeWorkspace) {
    if (workspaces.length === 0) {
      return (
        <div className={cn('mx-auto w-full px-6 py-10 sm:px-8', timelineMaxWidth)}>
          <Card>
            <CardContent className="flex flex-col items-center gap-2 p-6 text-center">
              <h1 className="text-display text-foreground">No repositories yet</h1>
              <p className="max-w-sm text-body text-muted-foreground">
                Clone a GitHub repository onto this server to give the agent something to work on.
              </p>
              <div className="mt-2 flex flex-wrap items-center justify-center gap-2">
                <Button type="button" onClick={(event) => openCloneModal(event.currentTarget)}>
                  Clone Your First Repo
                </Button>
                {onOpenTour ? (
                  <Button
                    type="button"
                    variant="outline"
                    onClick={(event) => onOpenTour(event.currentTarget)}
                  >
                    Welcome Tour
                  </Button>
                ) : null}
              </div>
            </CardContent>
          </Card>
        </div>
      );
    }

    const openWorkspaces = openWorkspaceIds
      .map((id) => workspaces.find((workspace) => workspace.id === id))
      .filter((workspace): workspace is NonNullable<typeof workspace> => Boolean(workspace));

    // Invariant: open tabs should always have an active selection. If a render
    // ever observes open tabs without one, never claim all tabs are closed.
    if (openWorkspaces.length > 0) {
      return (
        <div className={cn('mx-auto w-full px-6 py-10 sm:px-8', timelineMaxWidth)}>
          <Card>
            <CardContent className="flex flex-col items-center gap-2 p-6 text-center">
              <h1 className="text-display text-foreground">Select an open repository</h1>
              <p className="max-w-sm text-body text-muted-foreground">
                An open repository tab is available. Choose it to continue.
              </p>
              <div className="mt-2 flex flex-wrap items-center justify-center gap-2">
                {openWorkspaces.map((workspace) => (
                  <Button
                    key={workspace.id}
                    type="button"
                    onClick={() => selectWorkspace(workspace.id)}
                    className="max-w-full truncate"
                  >
                    Open {workspace.name}
                  </Button>
                ))}
              </div>
            </CardContent>
          </Card>
        </div>
      );
    }

    return (
      <div className={cn('mx-auto w-full px-6 py-10 sm:px-8', timelineMaxWidth)}>
        <Card>
          <CardContent className="flex flex-col items-center gap-2 p-6 text-center">
            <h1 className="text-display text-foreground">No open workspace</h1>
            <p className="max-w-sm text-body text-muted-foreground">
              All repository tabs are closed. Choose a repository in the sidebar to reopen its tab.
            </p>
            <div className="mt-2 flex flex-wrap items-center justify-center gap-2">
              <Button
                type="button"
                onClick={() => selectWorkspace(workspaces[0]!.id)}
                className="max-w-full truncate"
              >
                Open {workspaces[0]!.name}
              </Button>
              {onOpenTour ? (
                <Button
                  type="button"
                  variant="outline"
                  onClick={(event) => onOpenTour(event.currentTarget)}
                >
                  Welcome Tour
                </Button>
              ) : null}
            </div>
          </CardContent>
        </Card>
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
          : 'Could not save the GitHub access token. Check the server and retry.',
      );
    } finally {
      setPatSaving(false);
    }
  }

  const hasRunnablePlan = plan?.has_plan_md === true;

  return (
    <section
      aria-label="Workspace details"
      className={cn('mx-auto flex w-full flex-col gap-3 px-6 py-6 sm:px-8', timelineMaxWidth)}
    >
      <Card>
        <CardContent className="p-4">
          <div className="flex flex-wrap items-start justify-between gap-2">
            <div className="min-w-0 flex-1">
              <p className="label-micro">Repository</p>
              <p
                className="mt-1 break-all font-mono text-code text-foreground"
                title={activeWorkspace.repo_url}
              >
                {activeWorkspace.repo_url}
              </p>
              <p
                className="mt-1 break-all font-mono text-code text-muted-foreground"
                title={activeWorkspace.local_path}
              >
                {activeWorkspace.local_path}
              </p>
            </div>
            <div className="flex shrink-0 flex-wrap items-center gap-2">
              {onOpenTour ? (
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={(event) => onOpenTour(event.currentTarget)}
                >
                  Welcome Tour
                </Button>
              ) : null}
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => setRemoveOpen(true)}
                className="border-error-border text-error-text hover:bg-error-bg"
              >
                Remove Repo
              </Button>
            </div>
          </div>
        </CardContent>
      </Card>

      <Card>
        <CardContent className="p-3">
          <div className="grid gap-3 sm:grid-cols-3">
            <div className="min-w-0">
              <p className="label-micro">Branch</p>
              <p className="mt-1 break-all font-mono text-code text-foreground">
                {activeWorkspace.default_branch}
              </p>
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
                <Badge variant={activeWorkspace.has_github_pat ? 'secondary' : 'outline'}>
                  {activeWorkspace.has_github_pat ? 'configured' : 'not configured'}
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
                  {activeWorkspace.has_github_pat ? 'Replace token' : 'Add token'}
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
                    Stored encrypted; never shown again.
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
        </CardContent>
      </Card>

      {hasRunnablePlan ? (
        <Card className="border-primary-border bg-primary-surface">
          <CardContent className="p-3">
            <p className="label-micro text-primary-text">PLAN.md detected</p>
            <p className="mt-1 text-ui text-primary-text">
              <code className="font-mono">/next</code> can run the next unchecked task in this
              repository.
            </p>
          </CardContent>
        </Card>
      ) : null}

      <Card>
        <CardContent className="p-3">
          <p className="label-micro">Pull Requests</p>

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
              No pull requests opened from this workspace yet.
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
        </CardContent>
      </Card>

      <RemoveWorkspaceDialog
        workspace={activeWorkspace}
        open={removeOpen}
        onOpenChange={setRemoveOpen}
      />
    </section>
  );
}
