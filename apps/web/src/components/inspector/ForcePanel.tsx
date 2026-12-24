import { useCallback, useEffect, useMemo, useState } from 'react';
import { ArrowUp, UserGroup } from '@neaticons/react';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import { Textarea } from '@/components/ui/textarea';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { ReportCard } from '@/components/canvas/ReportCard';
import { toast } from '@/components/ui/toast';
import {
  Alert,
  AlertAction,
  AlertContent,
  AlertDescription,
  AlertIcon,
} from '@/components/motion/alert';
import { cn, formatRelativeTime } from '@/lib/utils';
import type { ForceBoardEntryDto, ForceChannel, ForceMemberDto } from '@/lib/api';
import {
  FORCE_MESSAGE_MAX_CHARS,
  applyWorkerRows,
  filterBoardEntries,
  findWorkerDiff,
  forceBudgetPercent,
  forceBudgetWarning,
  forceElapsedSeconds,
  forceErrorMessage,
  forceMemberDotClass,
  forceMemberModelLabel,
  forceMemberRoleLabel,
  forceMemberStatusLabel,
  forceRunDotClass,
  forceRunStatusLabel,
  forceVerdictLabel,
  formatDuration,
  formatTimeUTC,
  formatTokens,
  isActiveForceStatus,
  isTerminalMemberStatus,
  mentionGraph,
  mentionSegments,
  workerDiffSummary,
} from '@/lib/force-ui';
import { useForceStore } from '@/store/force-store';

const CHANNELS: ForceChannel[] = ['ALL', 'DEFAULT', 'TOPIC'];

const FOCUS_RING =
  'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring';

const QUIET_BUTTON = cn(
  'rounded-md px-1.5 py-0.5 text-micro text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground disabled:cursor-not-allowed disabled:opacity-50',
  FOCUS_RING,
);

/** Tick once a second while a run is active so the elapsed budget stays live. */
function useNowMs(active: boolean): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!active) return;
    setNow(Date.now());
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [active]);
  return now;
}

/**
 * Inspector Force panel (DESIGN.md §5.5, §5.12, §6.4): run header with status,
 * the captain's verdict badge and `Stop force`, budgets readout, roster cards
 * (or the roster table above four privates) with `Message` / `Stop` per agent,
 * the board feed with channel filter tabs and mention graph, and the
 * per-private diffs. Active runs stream live from the Force store; a finished
 * run re-opens read-only (roster, board and diffs intact, no Message/Stop/apply
 * buttons) with a `Delete run` action (soft-delete + worktree cleanup, P5.8).
 */
export function ForcePanel() {
  const {
    run,
    board,
    diffs,
    diffsLoading,
    diffsError,
    report,
    reportLoading,
    reportError,
    streamState,
    loading,
    error,
    budget,
    refreshRuns,
    selectRun,
    selectedRunId,
    loadDiffs,
    sendMessage,
    stopMember,
    openStopDialog,
    deleteRun,
    continueRun,
    loadReport,
  } = useForceStore();

  const [channel, setChannel] = useState<ForceChannel>('ALL');
  const [messageFor, setMessageFor] = useState<string | null>(null);
  const [messageText, setMessageText] = useState('');
  const [messageSending, setMessageSending] = useState(false);
  const [messageError, setMessageError] = useState<string | null>(null);
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [deleteError, setDeleteError] = useState<string | null>(null);
  const [stoppingMember, setStoppingMember] = useState<string | null>(null);
  const [continuing, setContinuing] = useState(false);

  const runId = run?.id ?? null;
  const runStatus = run?.status ?? null;
  const active = runStatus !== null && isActiveForceStatus(runStatus);
  // P5.8: finished runs re-open read-only — no run-control actions in the panel.
  const readOnly = !active;
  const nowMs = useNowMs(active);

  // Reset the inline message input when the run changes.
  useEffect(() => {
    setMessageFor(null);
    setMessageText('');
    setMessageError(null);
    setMessageSending(false);
    setDeleteOpen(false);
    setDeleting(false);
    setDeleteError(null);
  }, [runId]);

  // Finished runs load their per-worker diffs for the roster summaries.
  useEffect(() => {
    if (!runId || runStatus === null || isActiveForceStatus(runStatus) || diffs || diffsLoading) {
      return;
    }
    void loadDiffs(runId);
  }, [runId, runStatus, diffs, diffsLoading, loadDiffs]);

  // Phase 9 MR-16: completed runs reopen their persisted final report; the
  // report stays separate from the Force timeline and review never applies.
  useEffect(() => {
    if (!runId || runStatus !== 'completed' || report || reportLoading) return;
    void loadReport(runId);
  }, [runId, runStatus, report, reportLoading, loadReport]);

  const visibleBoard = useMemo(() => filterBoardEntries(board, channel), [board, channel]);
  const graph = useMemo(() => mentionGraph(board), [board]);
  const workerRows = useMemo(() => applyWorkerRows(run, diffs), [run, diffs]);

  const openMessage = useCallback((member: ForceMemberDto) => {
    setMessageFor((current) => (current === member.name ? null : member.name));
    setMessageText('');
    setMessageError(null);
  }, []);

  const submitMessage = useCallback(async () => {
    if (!runId || !messageFor) return;
    const text = messageText.trim();
    if (text.length === 0 || messageSending) return;
    setMessageSending(true);
    setMessageError(null);
    try {
      await sendMessage(runId, messageFor, text);
      setMessageText('');
      setMessageFor(null);
    } catch (caught) {
      setMessageError(forceErrorMessage(caught, 'Could not send the message.'));
    } finally {
      setMessageSending(false);
    }
  }, [messageFor, messageSending, messageText, runId, sendMessage]);

  const confirmDelete = useCallback(async () => {
    if (!runId || deleting) return;
    setDeleting(true);
    setDeleteError(null);
    try {
      await deleteRun(runId);
      setDeleteOpen(false);
    } catch (caught) {
      setDeleteError(forceErrorMessage(caught, 'Could not delete the Force run.'));
    } finally {
      setDeleting(false);
    }
  }, [deleteRun, deleting, runId]);

  const stopOne = useCallback(
    async (member: ForceMemberDto) => {
      if (!runId || stoppingMember) return;
      setStoppingMember(member.id);
      try {
        await stopMember(runId, member.id);
      } catch (caught) {
        toast.error(forceErrorMessage(caught, `Could not stop ${member.name}.`));
      } finally {
        setStoppingMember(null);
      }
    },
    [runId, stopMember, stoppingMember],
  );

  if (loading && !run) {
    return (
      <div data-force-panel className="flex flex-col gap-3" aria-busy="true">
        <Skeleton className="h-6 w-2/3" />
        <Skeleton className="h-16 w-full" />
        <Skeleton className="h-24 w-full" />
      </div>
    );
  }

  if (error && !run) {
    return (
      <div data-force-panel className="flex flex-col gap-2 px-1 py-6">
        <Alert variant="destructive" role="alert" className="rounded-lg px-2.5 py-2 text-ui">
          <AlertIcon />
          <AlertContent>
            <AlertDescription className="break-words text-current">{error}</AlertDescription>
            <AlertAction className="pt-1.5">
              <button
                type="button"
                onClick={() => {
                  if (selectedRunId) void selectRun(selectedRunId);
                  else void refreshRuns();
                }}
                className={cn(
                  'rounded-md border border-error-border px-2 py-0.5 text-micro text-current hover:bg-card',
                  FOCUS_RING,
                )}
              >
                Retry
              </button>
            </AlertAction>
          </AlertContent>
        </Alert>
      </div>
    );
  }

  if (!run) {
    return (
      <div data-force-panel className="flex flex-col items-center gap-2 px-4 py-10 text-center">
        <span
          aria-hidden="true"
          className="grid h-10 w-10 place-items-center rounded-lg border border-border bg-muted text-muted-foreground"
        >
          <UserGroup className="h-4 w-4" />
        </span>
        <h2 className="text-display text-foreground">No Force run yet</h2>
        <p className="max-w-xs text-body text-muted-foreground">
          Force runs a major with a captain and parallel privates on separate branches. Launch one
          from the composer; its roster and board appear here.
        </p>
      </div>
    );
  }

  const members = run.members ?? [];
  const workerMembers = members.filter((member) => member.role === 'private');
  const useTable = workerMembers.length > 4;
  const elapsed = forceElapsedSeconds(run, nowMs);
  const budgetPercent = forceBudgetPercent(run);
  const warning = budget?.exceeded ? true : (budget?.warning ?? forceBudgetWarning(run));
  const budgetExceeded = budget?.exceeded === true || run.error_code === 'TOKEN_CEILING';
  const providerLimit = run.error_code === 'PROVIDER_LIMIT';
  const resumable = !active && (run.status === 'stopped' || run.status === 'failed');
  const submitContinue = useCallback(() => {
    setContinuing(true);
    void continueRun(run.id)
      .catch(() => undefined)
      .finally(() => setContinuing(false));
  }, [continueRun, run.id]);

  const renderMessageInput = (member: ForceMemberDto) => (
    <div className="mt-2 flex flex-col gap-1.5">
      <Textarea
        aria-label={`Message ${member.name}`}
        value={messageText}
        rows={2}
        maxLength={FORCE_MESSAGE_MAX_CHARS}
        disabled={messageSending}
        placeholder={`Message ${member.name}…`}
        onChange={(event) => setMessageText(event.target.value)}
        onKeyDown={(event) => {
          if (event.key === 'Enter' && !event.shiftKey) {
            event.preventDefault();
            void submitMessage();
          }
        }}
        className="min-h-14 resize-none font-mono text-code"
      />
      <div className="flex items-center justify-between gap-2">
        <span className="text-micro text-muted-foreground">Enter sends · Shift+Enter newline</span>
        <Button
          type="button"
          size="xs"
          disabled={messageSending || messageText.trim().length === 0}
          aria-busy={messageSending || undefined}
          onClick={() => void submitMessage()}
        >
          {messageSending ? (
            <Spinner aria-hidden="true" className="h-3 w-3 animate-spin" />
          ) : (
            <ArrowUp aria-hidden="true" />
          )}
          <span>Send</span>
        </Button>
      </div>
      {messageError ? (
        <Alert variant="destructive" role="alert" className="rounded-lg px-2.5 py-1.5 text-micro">
          <AlertIcon />
          <AlertContent>
            <AlertDescription className="text-current">{messageError}</AlertDescription>
          </AlertContent>
        </Alert>
      ) : null}
    </div>
  );

  return (
    <div data-force-panel className="@container/force flex flex-col gap-3">
      {/* Header */}
      <div className="flex flex-col gap-1.5">
        <div className="flex items-start gap-2">
          <span
            aria-hidden="true"
            className={cn('mt-1.5 h-2 w-2 shrink-0 rounded-full', forceRunDotClass(run.status))}
          />
          <div className="min-w-0 flex-1">
            <h2 className="break-words text-ui font-medium text-foreground">Force · {run.title}</h2>
            <p className="mt-0.5 flex flex-wrap items-center gap-1.5 text-micro text-muted-foreground">
              <span>{forceRunStatusLabel(run.status)}</span>
              {readOnly ? (
                <span className="font-mono" data-force-readonly>
                  · Read-only · finished {formatRelativeTime(run.finished_at ?? run.updated_at)}
                </span>
              ) : null}
              {run.verdict ? (
                <Badge
                  variant={run.verdict === 'pass' ? 'default' : 'destructive'}
                  className="font-mono text-micro"
                  data-force-verdict={run.verdict}
                >
                  Captain: {forceVerdictLabel(run.verdict)}
                </Badge>
              ) : null}
              {run.error_code ? (
                <Badge variant="destructive" className="font-mono text-micro">
                  {run.error_code}
                </Badge>
              ) : null}
            </p>
          </div>
          {active ? (
            <Button
              type="button"
              variant="destructive"
              size="xs"
              onClick={openStopDialog}
              className="shrink-0"
            >
              Stop force
            </Button>
          ) : (
            <>
              {resumable ? (
                <Button
                  type="button"
                  variant="outline"
                  size="xs"
                  aria-busy={continuing || undefined}
                  onClick={submitContinue}
                  className="shrink-0"
                  data-force-continue
                >
                  {continuing ? <Spinner aria-hidden="true" className="h-3 w-3 animate-spin" /> : null}
                  <span>Continue</span>
                </Button>
              ) : null}
              <Button
                type="button"
                variant="outline"
                size="xs"
                onClick={() => {
                  setDeleteError(null);
                  setDeleteOpen(true);
                }}
                className="shrink-0"
              >
                Delete run
              </Button>
            </>
          )}
        </div>

        {/* Budgets readout */}
        <div
          aria-label="Budgets"
          className="flex flex-wrap items-center gap-x-3 gap-y-0.5 rounded-md border border-border bg-card px-2.5 py-1.5 font-mono text-micro tabular-nums text-muted-foreground"
        >
          <span>
            {run.token_ceiling > 0
              ? `${formatTokens(run.tokens_used)} / ${formatTokens(run.token_ceiling)} tokens`
              : `${formatTokens(run.tokens_used)} tokens · unlimited`}
          </span>
          <span>
            {formatDuration(elapsed)} / {formatDuration(run.wall_clock_seconds)}
          </span>
          {providerLimit ? (
            <span role="status" className="text-error-text">
              Provider limit reached — continue when it resets
            </span>
          ) : budgetExceeded ? (
            <span role="status" className="text-error-text">
              Budget reached
            </span>
          ) : warning ? (
            <span role="status" className="text-warning-text">
              80% budget used
            </span>
          ) : null}
          {run.token_ceiling > 0 ? (
            <span className="sr-only">{Math.round(budgetPercent)}% of the token ceiling used</span>
          ) : null}
        </div>
      </div>

      {/* Final report (MR-16) — separate from the Force timeline. */}
      {runStatus === 'completed' || report || reportError ? (
        <section aria-label="Final report" className="flex flex-col gap-1.5">
          {report ? (
            <ReportCard report={report} />
          ) : reportLoading ? (
            <p role="status" className="text-micro text-muted-foreground">
              report loading…
            </p>
          ) : reportError ? (
            <Alert
              variant="destructive"
              role="alert"
              className="rounded-lg px-2.5 py-1.5 text-micro"
              contentClassName="items-center gap-2"
            >
              <AlertIcon className="mt-0" />
              <AlertContent className="flex items-center justify-between gap-2 space-y-0">
                <AlertDescription className="min-w-0 break-words text-current">
                  {reportError}
                </AlertDescription>
                <button
                  type="button"
                  onClick={() => void loadReport(run.id)}
                  className={cn(
                    'shrink-0 rounded-md border border-error-border px-2 py-0.5 text-current hover:bg-card',
                    FOCUS_RING,
                  )}
                >
                  Retry
                </button>
              </AlertContent>
            </Alert>
          ) : null}
        </section>
      ) : null}

      {streamState === 'error' ? (
        <Alert
          variant="destructive"
          role="alert"
          className="rounded-lg px-2.5 py-1.5 text-micro"
          contentClassName="items-center gap-2"
        >
          <AlertIcon className="mt-0" />
          <AlertContent className="flex items-center justify-between gap-2 space-y-0">
            <AlertDescription className="min-w-0 break-words text-current">
              {error ?? 'The live stream was interrupted.'}
            </AlertDescription>
            <button
              type="button"
              onClick={() => void selectRun(run.id)}
              className={cn(
                'shrink-0 rounded-md border border-error-border px-2 py-0.5 text-current hover:bg-card',
                FOCUS_RING,
              )}
            >
              Retry
            </button>
          </AlertContent>
        </Alert>
      ) : null}

      {/* Roster */}
      <section aria-label="Roster" aria-live="polite" className="flex flex-col gap-2">
        <h3 className="text-micro uppercase text-muted-foreground">
          Roster · {members.length} {members.length === 1 ? 'member' : 'members'}
        </h3>
        {useTable ? (
          <div className="overflow-x-auto rounded-lg border border-border bg-card">
            <table className="w-full border-collapse text-start text-ui">
              <thead>
                <tr className="border-b border-border text-micro uppercase text-muted-foreground">
                  <th scope="col" className="px-2.5 py-1.5 text-start font-medium">
                    Agent
                  </th>
                  <th scope="col" className="px-2.5 py-1.5 text-start font-medium">
                    Role
                  </th>
                  <th scope="col" className="px-2.5 py-1.5 text-start font-medium">
                    Status
                  </th>
                  <th scope="col" className="px-2.5 py-1.5 text-end font-medium">
                    Tokens
                  </th>
                  <th scope="col" className="px-2.5 py-1.5 text-end font-medium">
                    Files
                  </th>
                </tr>
              </thead>
              <tbody>
                {members.map((member) => {
                  const diff = findWorkerDiff(diffs, member.id);
                  return (
                    <tr
                      key={member.id}
                      data-force-member={member.name}
                      className="border-b border-border last:border-0"
                    >
                      <td className="px-2.5 py-1.5">
                        <span className="flex flex-col">
                          <span className="font-medium text-foreground">{member.name}</span>
                          {!readOnly ? (
                            <span className="flex gap-1.5">
                              <button
                                type="button"
                                className={QUIET_BUTTON}
                                disabled={isTerminalMemberStatus(member.status)}
                                onClick={() => openMessage(member)}
                              >
                                Message
                              </button>
                              {!isTerminalMemberStatus(member.status) ? (
                                <button
                                  type="button"
                                  className={QUIET_BUTTON}
                                  disabled={stoppingMember === member.id}
                                  onClick={() => void stopOne(member)}
                                >
                                  Stop
                                </button>
                              ) : null}
                            </span>
                          ) : null}
                        </span>
                      </td>
                      <td className="px-2.5 py-1.5">
                        <Badge
                          variant={
                            member.role === 'major'
                              ? 'default'
                              : member.role === 'captain'
                                ? 'outline'
                                : 'secondary'
                          }
                        >
                          {forceMemberRoleLabel(member.role)}
                        </Badge>
                        {member.model_id ? (
                          <span
                            data-force-member-model={member.model_id}
                            title={member.provider_id ? `Provider: ${member.provider_id}` : undefined}
                            className="mt-0.5 block font-mono text-micro text-muted-foreground"
                          >
                            {forceMemberModelLabel(member)}
                          </span>
                        ) : null}
                      </td>
                      <td className="px-2.5 py-1.5">
                        <span className="flex items-center gap-1.5">
                          <span
                            aria-hidden="true"
                            className={cn(
                              'h-1.5 w-1.5 rounded-full',
                              forceMemberDotClass(member.status),
                            )}
                          />
                          <span>{forceMemberStatusLabel(member.status)}</span>
                        </span>
                      </td>
                      <td className="px-2.5 py-1.5 text-end font-mono text-micro tabular-nums">
                        {formatTokens(member.tokens_used)}
                      </td>
                      <td className="px-2.5 py-1.5 text-end font-mono text-micro tabular-nums">
                        {member.role === 'private' ? (diff ? diff.files_changed : '—') : '—'}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        ) : (
          <ul className="flex flex-col gap-2">
            {members.map((member) => {
              const diff = findWorkerDiff(diffs, member.id);
              const selected = messageFor === member.name;
              const terminal = isTerminalMemberStatus(member.status);
              return (
                <li
                  key={member.id}
                  data-force-member={member.name}
                  className={cn(
                    'rounded-lg border bg-card p-3 shadow-highlight',
                    selected ? 'border-primary-border bg-primary-surface' : 'border-border',
                    member.status === 'failed' && 'border-error-border',
                  )}
                >
                  <div className="flex items-center gap-1.5">
                    <span
                      aria-hidden="true"
                      className={cn(
                        'h-1.5 w-1.5 shrink-0 rounded-full',
                        forceMemberDotClass(member.status),
                      )}
                    />
                    <span className="min-w-0 flex-1 truncate text-ui font-medium text-foreground">
                      {member.name}
                    </span>
                    <Badge
                      variant={
                        member.role === 'major'
                          ? 'default'
                          : member.role === 'captain'
                            ? 'outline'
                            : 'secondary'
                      }
                    >
                      {forceMemberRoleLabel(member.role)}
                    </Badge>
                  </div>
                  <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-micro">
                    <span className="text-muted-foreground">
                      {forceMemberStatusLabel(member.status)}
                    </span>
                    <span className="font-mono tabular-nums text-muted-foreground">
                      {formatTokens(member.tokens_used)} tokens
                    </span>
                    {member.role === 'private' ? (
                      <span className="font-mono tabular-nums text-muted-foreground">
                        {diff ? (
                          <>
                            <span>
                              {diff.files_changed} {diff.files_changed === 1 ? 'file' : 'files'}
                            </span>{' '}
                            <span className="text-success-text">+{diff.additions}</span>{' '}
                            <span className="text-error-text">−{diff.deletions}</span>
                          </>
                        ) : (
                          workerDiffSummary(undefined)
                        )}
                      </span>
                    ) : null}
                    {member.model_id ? (
                      <span
                        data-force-member-model={member.model_id}
                        title={member.provider_id ? `Provider: ${member.provider_id}` : undefined}
                        className="font-mono text-muted-foreground"
                      >
                        {forceMemberModelLabel(member)}
                      </span>
                    ) : null}
                    {member.error_code ? (
                      <Badge variant="destructive" className="font-mono text-micro">
                        {member.error_code}
                      </Badge>
                    ) : null}
                  </div>
                  {!readOnly ? (
                    <div className="mt-1.5 flex items-center gap-1">
                      <button
                        type="button"
                        className={QUIET_BUTTON}
                        aria-expanded={selected}
                        disabled={terminal}
                        onClick={() => openMessage(member)}
                      >
                        Message
                      </button>
                      {!terminal ? (
                        <button
                          type="button"
                          className={QUIET_BUTTON}
                          disabled={stoppingMember === member.id}
                          onClick={() => void stopOne(member)}
                        >
                          {stoppingMember === member.id ? 'Stopping…' : 'Stop'}
                        </button>
                      ) : null}
                    </div>
                  ) : null}
                  {!readOnly && selected ? renderMessageInput(member) : null}
                </li>
              );
            })}
          </ul>
        )}
      </section>

      {/* Board feed */}
      <section aria-label="Board" className="flex flex-col gap-1.5">
        <div className="flex items-center justify-between gap-2">
          <h3 className="text-micro uppercase text-muted-foreground">Board</h3>
          <div role="group" aria-label="Channel filter" className="flex items-center gap-0.5">
            {CHANNELS.map((option) => (
              <button
                key={option}
                type="button"
                aria-pressed={channel === option}
                onClick={() => setChannel(option)}
                className={cn(
                  'h-6 rounded-md px-1.5 font-mono text-micro transition-colors duration-150',
                  channel === option
                    ? 'bg-muted font-medium text-foreground'
                    : 'text-muted-foreground hover:bg-muted hover:text-foreground',
                  FOCUS_RING,
                )}
              >
                {option}
              </button>
            ))}
          </div>
        </div>
        {graph ? (
          <p
            aria-label="Mention graph"
            className="truncate font-mono text-micro text-muted-foreground"
            title={graph}
          >
            {graph}
          </p>
        ) : null}
        {visibleBoard.length === 0 ? (
          <p className="rounded-md border border-border bg-card px-2.5 py-2 text-micro text-muted-foreground">
            {board.length === 0 ? 'No board messages yet.' : `No ${channel} channel messages.`}
          </p>
        ) : (
          <ul
            aria-label="Board feed"
            className="overflow-hidden rounded-lg border border-border bg-card"
          >
            {visibleBoard.map((entry) => (
              <BoardItem key={entry.id} entry={entry} />
            ))}
          </ul>
        )}
      </section>

      {/* Private diffs (read-only history view; apply lives on the canvas card) */}
      {readOnly ? (
        <section aria-label="Private diffs" className="flex flex-col gap-1.5">
          <div className="flex items-center justify-between gap-2">
            <h3 className="text-micro uppercase text-muted-foreground">Private diffs</h3>
          </div>
          {diffsLoading && !diffs ? (
            <p role="status" className="text-micro text-muted-foreground">
              diff loading…
            </p>
          ) : diffsError && !diffs ? (
            <Alert
              variant="destructive"
              role="alert"
              className="rounded-lg px-2.5 py-1.5 text-micro"
              contentClassName="items-center gap-2"
            >
              <AlertIcon className="mt-0" />
              <AlertContent className="flex items-center justify-between gap-2 space-y-0">
                <AlertDescription className="min-w-0 break-words text-current">
                  {diffsError}
                </AlertDescription>
                <button
                  type="button"
                  onClick={() => void loadDiffs(run.id)}
                  className={cn(
                    'shrink-0 rounded-md border border-error-border px-2 py-0.5 text-current hover:bg-card',
                    FOCUS_RING,
                  )}
                >
                  Retry
                </button>
              </AlertContent>
            </Alert>
          ) : (
            <ul className="divide-y divide-border overflow-hidden rounded-lg border border-border bg-card">
              {workerRows.map((row) => (
                <li
                  key={row.workerId}
                  className="flex flex-wrap items-center gap-x-2 gap-y-0.5 px-2.5 py-1.5"
                >
                  <span className="text-ui font-medium text-foreground">{row.name}</span>
                  <span className="min-w-0 flex-1 truncate font-mono text-code text-muted-foreground">
                    {row.branchName ?? '—'}
                  </span>
                  <span className="font-mono text-micro tabular-nums text-muted-foreground">
                    {row.hasChanges ? (
                      <>
                        {row.filesChanged} {row.filesChanged === 1 ? 'file' : 'files'}{' '}
                        <span className="text-success-text">+{row.additions}</span>{' '}
                        <span className="text-error-text">−{row.deletions}</span>
                      </>
                    ) : (
                      'No commits'
                    )}
                  </span>
                </li>
              ))}
            </ul>
          )}
          {diffs?.merged?.conflicts?.length ? (
            <p className="text-micro text-warning-text">
              {diffs.merged.conflicts.length} conflicting{' '}
              {diffs.merged.conflicts.length === 1 ? 'path' : 'paths'}:{' '}
              <span className="font-mono">
                {diffs.merged.conflicts.map((conflict) => conflict.path).join(', ')}
              </span>
            </p>
          ) : null}
        </section>
      ) : null}

      <Dialog
        open={deleteOpen && readOnly}
        onOpenChange={(next) => {
          if (deleting) return;
          if (!next) {
            setDeleteOpen(false);
            setDeleteError(null);
          }
        }}
      >
        <DialogContent className="flex max-h-[90dvh] w-[calc(100%-2rem)] max-w-md flex-col gap-0 overflow-hidden rounded-2xl border border-border bg-popover p-0 sm:max-w-md">
          <DialogHeader className="border-b border-border px-4 py-3">
            <DialogTitle className="text-title">Delete Force run?</DialogTitle>
          </DialogHeader>
          <div className="min-h-0 flex-1 overflow-y-auto px-4 py-3">
            <p className="text-body text-muted-foreground">
              <span className="font-medium text-foreground">{run.title}</span> will be hidden from
              history and its worktrees removed. Private branches are kept, and the roster, board
              and transcripts stay in the database.
            </p>
            {deleteError ? (
              <Alert
                variant="destructive"
                role="alert"
                className="mt-3 rounded-lg px-2.5 py-2 text-ui"
              >
                <AlertIcon />
                <AlertContent>
                  <AlertDescription className="break-words text-current">
                    {deleteError}
                  </AlertDescription>
                </AlertContent>
              </Alert>
            ) : null}
          </div>
          <div className="flex justify-end gap-2 border-t border-border bg-sidebar px-4 py-3">
            <Button
              type="button"
              variant="outline"
              disabled={deleting}
              onClick={() => {
                setDeleteOpen(false);
                setDeleteError(null);
              }}
            >
              <span>Cancel</span>
            </Button>
            <Button
              type="button"
              variant="destructive"
              disabled={deleting}
              aria-busy={deleting || undefined}
              onClick={() => void confirmDelete()}
            >
              {deleting ? (
                <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
              ) : null}
              <span>{deleting ? 'Deleting…' : 'Delete run'}</span>
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}

function BoardItem({ entry }: { entry: ForceBoardEntryDto }) {
  const segments = mentionSegments(entry.text, entry.mentions);
  return (
    <li className="border-b border-border px-3 py-2 last:border-0">
      <div className="flex flex-wrap items-center gap-1.5">
        <span className="text-micro font-medium text-foreground">{entry.agent}</span>
        <span className="rounded-sm border border-border bg-muted px-1 font-mono text-micro text-muted-foreground">
          {entry.channel}
        </span>
        <span className="ms-auto font-mono text-micro tabular-nums text-muted-foreground">
          #{entry.seq} · {formatTimeUTC(entry.created_at)} UTC
        </span>
      </div>
      <p className="mt-1 whitespace-pre-wrap break-words font-mono text-code text-foreground">
        {segments.map((segment, index) =>
          segment.mention ? (
            <span key={index} className="rounded-sm bg-primary-surface px-0.5 text-primary-text">
              {segment.text}
            </span>
          ) : (
            <span key={index}>{segment.text}</span>
          ),
        )}
      </p>
    </li>
  );
}
