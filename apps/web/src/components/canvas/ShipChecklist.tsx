import { useEffect, useMemo, useState } from 'react';
import { AlertTriangle, Check, FileText, Refresh, Shield } from '@neaticons/react';
import {
  SAFETY_OVERRIDE_PHRASE,
  type SafetyFinding,
  type SafetySeverity,
  type ShipReview,
} from '@mothership/shared';
import { ApiClientError, api } from '@/lib/api';
import {
  SAFETY_SEVERITY_ORDER,
  addedDependencies,
  buildSafetyFixPrompt,
  groupSafetyFindings,
  mergeSafetyFindings,
  overrideMatches,
} from '@/lib/safety-review';
import { cn } from '@/lib/utils';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { ConnectGitHubDialog } from '@/components/modals/ConnectGitHubDialog';
import { Spinner } from '@/components/ui/spinner';

export interface ShipChecklistProps {
  workspaceId: string | null;
  /** Changes when the reviewed diff changes (VB-5 refresh on new edits). */
  refreshKey?: string | number | null;
  disabled?: boolean;
  /** Sends a "Fix it" prompt to the active agent session. */
  onFixIt?: (prompt: string, finding: SafetyFinding) => void;
  /** Commit/ship action; Go decides the block, this receives the typed override. */
  onCommit?: (overrideConfirmation?: string) => Promise<void> | void;
  /** Optional initial state for tests/server rendering. */
  initialReview?: ShipReview | null;
  /** VB-7: workspace name shown in the connect dialog. */
  workspaceName?: string;
  /** VB-7: false when no GitHub token is stored yet (offers Connect GitHub). */
  hasGitHubToken?: boolean;
  /** VB-7: called after the device flow or PAT saves a token. */
  onGitHubConnected?: () => void | Promise<void>;
  className?: string;
}

const SEVERITY_LABEL: Record<SafetySeverity, string> = {
  high: 'High',
  medium: 'Medium',
  low: 'Low',
};

const SEVERITY_BADGE: Record<SafetySeverity, string> = {
  high: 'border-error-border bg-error-bg text-error-text',
  medium: 'border-warning-border bg-warning-bg text-warning-text',
  low: 'border-border bg-muted text-muted-foreground',
};

const KIND_LABEL: Record<SafetyFinding['kind'], string> = {
  secret: 'Secret',
  dependency: 'Dependency',
  audit: 'Review',
};

function downloadBlobFile(filename: string, blob: Blob): void {
  if (typeof document === 'undefined' || typeof URL === 'undefined') return;
  const url = URL.createObjectURL(blob);
  const anchor = document.createElement('a');
  anchor.href = url;
  anchor.download = filename;
  anchor.rel = 'noopener';
  anchor.style.display = 'none';
  document.body.appendChild(anchor);
  anchor.click();
  anchor.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 0);
}

function errorText(caught: unknown, fallback: string): string {
  return caught instanceof ApiClientError
    ? caught.message
    : caught instanceof Error && caught.message.trim().length > 0
      ? caught.message
      : fallback;
}

/**
 * VB-5 "Ready to ship?" checklist: findings grouped by severity, new
 * dependencies, a read-only security-audit turn, "Fix it" actions and the
 * typed override for high-severity secrets. Go sets `blocked`; the UI only
 * renders that decision and disables Commit until fixed or overridden.
 */
export function ShipChecklist({
  workspaceId,
  refreshKey = null,
  disabled = false,
  onFixIt,
  onCommit,
  initialReview = null,
  workspaceName,
  hasGitHubToken,
  onGitHubConnected,
  className,
}: ShipChecklistProps) {
  const [review, setReview] = useState<ShipReview | null>(initialReview);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [reload, setReload] = useState(0);
  const [auditFindings, setAuditFindings] = useState<SafetyFinding[]>([]);
  const [auditBusy, setAuditBusy] = useState(false);
  const [auditRan, setAuditRan] = useState(false);
  const [auditError, setAuditError] = useState<string | null>(null);
  const [overrideText, setOverrideText] = useState('');
  const [depsConfirmed, setDepsConfirmed] = useState(false);
  const [commitBusy, setCommitBusy] = useState(false);
  const [commitError, setCommitError] = useState<string | null>(null);
  const [connectOpen, setConnectOpen] = useState(false);
  const [zipBusy, setZipBusy] = useState(false);
  const [zipError, setZipError] = useState<string | null>(null);

  useEffect(() => {
    if (!workspaceId) {
      setReview(null);
      setError(null);
      return;
    }
    let cancelled = false;
    setLoading(true);
    setError(null);
    setAuditFindings([]);
    setAuditRan(false);
    setAuditError(null);
    setOverrideText('');
    setDepsConfirmed(false);
    setCommitError(null);
    void (async () => {
      try {
        const next = await api.workspaces.shipReview(workspaceId);
        if (cancelled) return;
        setReview(next);
      } catch (caught) {
        if (cancelled) return;
        setError(errorText(caught, 'Could not run the ship review.'));
      } finally {
        if (!cancelled) setLoading(false);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [workspaceId, refreshKey, reload]);

  const findings = useMemo(
    () => mergeSafetyFindings(review?.findings ?? [], auditFindings),
    [review, auditFindings],
  );
  const grouped = useMemo(() => groupSafetyFindings(findings), [findings]);
  const deps = review?.dependencies ?? [];
  const newDeps = addedDependencies(deps);
  const needsDepsConfirm = newDeps.length > 0 && !depsConfirmed;
  const overrideOk = !review?.blocked || overrideMatches(overrideText);
  const canCommit =
    Boolean(onCommit) &&
    Boolean(review) &&
    !disabled &&
    !loading &&
    !commitBusy &&
    overrideOk &&
    !needsDepsConfirm;

  async function runAudit(): Promise<void> {
    if (!workspaceId || auditBusy || disabled) return;
    setAuditBusy(true);
    setAuditError(null);
    try {
      const result = await api.workspaces.shipAudit(workspaceId, {});
      setAuditFindings(result.findings);
      setAuditRan(true);
    } catch (caught) {
      setAuditError(errorText(caught, 'The security audit could not run.'));
    } finally {
      setAuditBusy(false);
    }
  }

  async function exportZip(): Promise<void> {
    if (!workspaceId || zipBusy) return;
    setZipBusy(true);
    setZipError(null);
    try {
      const file = await api.workspaces.exportZip(workspaceId);
      downloadBlobFile(file.filename, file.blob);
    } catch (caught) {
      setZipError(errorText(caught, 'Could not export the zip.'));
    } finally {
      setZipBusy(false);
    }
  }

  async function commit(): Promise<void> {
    if (!onCommit || !canCommit) return;
    if (hasGitHubToken === false) {
      setConnectOpen(true);
      return;
    }
    setCommitBusy(true);
    setCommitError(null);
    try {
      await onCommit(review?.blocked ? SAFETY_OVERRIDE_PHRASE : undefined);
      setOverrideText('');
    } catch (caught) {
      setCommitError(errorText(caught, 'Could not commit the changes.'));
    } finally {
      setCommitBusy(false);
    }
  }

  if (!workspaceId) return null;

  return (
    <section
      data-ship-checklist
      aria-label="Ready to ship?"
      className={cn('flex flex-col gap-2 text-ui', className)}
    >
      <div className="flex items-center justify-between gap-2">
        <p className="flex items-center gap-1.5 label-micro">
          <Shield aria-hidden="true" className="size-3.5 text-muted-foreground" />
          <span>Ready to ship?</span>
        </p>
        <button
          type="button"
          data-ship-refresh
          aria-label="Check changes again"
          title="Check changes again"
          disabled={loading || disabled}
          onClick={() => setReload((current) => current + 1)}
          className="grid size-6 shrink-0 place-items-center rounded-md text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:opacity-50"
        >
          {loading ? (
            <Spinner aria-hidden="true" className="size-3.5" />
          ) : (
            <Refresh aria-hidden="true" className="size-3.5" />
          )}
        </button>
      </div>

      {loading && !review ? (
        <p role="status" className="flex items-center gap-2 text-micro text-muted-foreground">
          <Spinner aria-hidden="true" className="size-3.5" />
          <span>Checking changes…</span>
        </p>
      ) : null}

      {error ? (
        <div
          role="alert"
          className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-error-border bg-error-bg px-2.5 py-2 text-micro text-error-text"
        >
          <span className="min-w-0 break-words">{error}</span>
          <Button
            type="button"
            variant="outline"
            size="xs"
            onClick={() => setReload((current) => current + 1)}
          >
            Retry
          </Button>
        </div>
      ) : null}

      {review ? (
        <>
          {review.blocked ? (
            <div
              data-ship-blocked
              role="alert"
              className="rounded-md border border-error-border bg-error-bg px-2.5 py-2 text-micro text-error-text"
            >
              <p className="flex items-start gap-1.5">
                <AlertTriangle aria-hidden="true" className="mt-0.5 size-3.5 shrink-0" />
                <span className="min-w-0 flex-1">
                  High-severity secrets block shipping. Fix them, or type{' '}
                  <span className="font-mono font-medium">{SAFETY_OVERRIDE_PHRASE}</span> to
                  override.
                </span>
              </p>
            </div>
          ) : findings.length === 0 && deps.length === 0 ? (
            <p
              data-ship-clear
              className="rounded-md border border-success-border bg-success-bg px-2.5 py-2 text-micro text-success-text"
            >
              No problems found. Ready to ship.
            </p>
          ) : null}

          {SAFETY_SEVERITY_ORDER.map((severity) => {
            const list = grouped[severity];
            if (list.length === 0) return null;
            return (
              <div
                key={severity}
                data-ship-severity-group={severity}
                className="flex flex-col gap-1.5"
              >
                <p className="flex items-center gap-1.5 text-micro text-muted-foreground">
                  <span
                    className={cn(
                      'rounded border px-1.5 py-px text-micro font-medium',
                      SEVERITY_BADGE[severity],
                    )}
                  >
                    {SEVERITY_LABEL[severity]}
                  </span>
                  <span>
                    {list.length} {list.length === 1 ? 'finding' : 'findings'}
                  </span>
                </p>
                {list.map((finding, index) => (
                  <article
                    key={`${finding.kind}-${finding.file}-${finding.line}-${finding.title}-${index}`}
                    data-ship-finding
                    data-severity={finding.severity}
                    data-finding-kind={finding.kind}
                    className="rounded-md border border-border bg-background px-2.5 py-2"
                  >
                    <p className="break-words text-ui font-medium text-foreground">
                      {finding.title}
                    </p>
                    <p className="mt-0.5 break-all font-mono text-micro text-muted-foreground">
                      {finding.file || 'changes'}
                      {finding.line > 0 ? `:${finding.line}` : ''} · {KIND_LABEL[finding.kind]}
                    </p>
                    {finding.plain_explanation ? (
                      <p className="mt-1 break-words text-micro text-muted-foreground">
                        {finding.plain_explanation}
                      </p>
                    ) : null}
                    {finding.suggested_fix ? (
                      <p className="mt-1 break-words text-micro text-foreground">
                        Fix: {finding.suggested_fix}
                      </p>
                    ) : null}
                    {onFixIt ? (
                      <Button
                        type="button"
                        variant="outline"
                        size="xs"
                        data-fix-finding
                        className="mt-1.5"
                        disabled={disabled}
                        onClick={() => onFixIt(buildSafetyFixPrompt(finding), finding)}
                      >
                        Fix it
                      </Button>
                    ) : null}
                  </article>
                ))}
              </div>
            );
          })}

          {deps.length > 0 ? (
            <div data-ship-dependencies className="flex flex-col gap-1.5">
              <p className="label-micro">Dependencies changed</p>
              <ul className="flex flex-col gap-1">
                {deps.map((dep) => (
                  <li
                    key={`${dep.name}-${dep.change}`}
                    className="flex items-center justify-between gap-2 text-micro"
                  >
                    <span className="min-w-0 break-all font-mono text-foreground">{dep.name}</span>
                    <span
                      className={cn(
                        'shrink-0 rounded border px-1.5 py-px text-micro',
                        dep.change === 'added'
                          ? 'border-warning-border bg-warning-bg text-warning-text'
                          : 'border-border bg-muted text-muted-foreground',
                      )}
                    >
                      {dep.change}
                    </span>
                  </li>
                ))}
              </ul>
              {review.dependencies_truncated ? (
                <p className="text-micro text-muted-foreground">
                  More dependency changes are not listed.
                </p>
              ) : null}
              {newDeps.length > 0 ? (
                <label className="mt-0.5 flex items-start gap-1.5 text-micro text-muted-foreground">
                  <input
                    type="checkbox"
                    data-confirm-dependencies
                    className="mt-0.5"
                    checked={depsConfirmed}
                    disabled={disabled || commitBusy}
                    onChange={(event) => setDepsConfirmed(event.target.checked)}
                  />
                  <span>I expected these new packages and trust where they come from.</span>
                </label>
              ) : null}
            </div>
          ) : null}

          <div className="flex flex-wrap items-center gap-1.5">
            <Button
              type="button"
              variant="outline"
              size="xs"
              data-run-security-audit
              disabled={disabled || auditBusy || loading}
              onClick={() => void runAudit()}
            >
              {auditBusy ? (
                <Spinner aria-hidden="true" className="size-3" />
              ) : (
                <Shield aria-hidden="true" className="size-3" />
              )}
              <span>{auditBusy ? 'Reviewing…' : 'Run security audit'}</span>
            </Button>
            {auditRan && auditFindings.length === 0 && !auditError ? (
              <span
                data-audit-clear
                className="flex items-center gap-1 text-micro text-success-text"
              >
                <Check aria-hidden="true" className="size-3" />
                <span>No issues found by the audit.</span>
              </span>
            ) : null}
          </div>
          {auditError ? (
            <p role="alert" className="break-words text-micro text-error-text">
              {auditError}
            </p>
          ) : null}

          {review.blocked ? (
            <label className="flex flex-col gap-1 text-micro text-muted-foreground">
              <span>
                Typed confirmation to override (<span className="font-mono">{SAFETY_OVERRIDE_PHRASE}</span>)
              </span>
              <Input
                data-ship-override-input
                aria-label="Typed confirmation to ship anyway"
                placeholder={SAFETY_OVERRIDE_PHRASE}
                value={overrideText}
                maxLength={40}
                disabled={disabled || commitBusy}
                onChange={(event) => setOverrideText(event.target.value)}
                className="h-7 text-ui"
              />
            </label>
          ) : null}

          {hasGitHubToken === false ? (
            <div
              data-github-connect-prompt
              className="flex flex-col items-start gap-2 rounded-md border border-border bg-background px-2.5 py-2 text-micro text-muted-foreground"
            >
              <span className="min-w-0 max-w-full">
                GitHub isn't connected yet. Connect once to save and share — or export a zip.
              </span>
              <Button
                type="button"
                variant="outline"
                size="xs"
                data-connect-github
                disabled={disabled}
                onClick={() => setConnectOpen(true)}
              >
                Connect GitHub
              </Button>
            </div>
          ) : null}

          {commitError ? (
            <p
              role="alert"
              data-ship-commit-error
              className="break-words rounded-md border border-error-border bg-error-bg px-2.5 py-2 text-micro text-error-text"
            >
              {commitError}
            </p>
          ) : null}

          {zipError ? (
            <p
              role="alert"
              data-export-zip-error
              className="break-words text-micro text-error-text"
            >
              {zipError}
            </p>
          ) : null}

          <div className="flex flex-wrap items-center gap-1.5">
            <Button
              type="button"
              size="sm"
              data-ship-commit
              disabled={!canCommit}
              title={
                hasGitHubToken === false
                  ? 'Connect GitHub to save and share'
                  : review.blocked && !overrideOk
                    ? 'Fix the secret or type the confirmation phrase to override.'
                    : needsDepsConfirm
                      ? 'Confirm the new dependencies before saving.'
                      : 'Save changes and open a pull request'
              }
              onClick={() => void commit()}
            >
              {commitBusy ? (
                <Spinner aria-hidden="true" className="size-3.5" />
              ) : (
                <Check aria-hidden="true" className="size-3.5" />
              )}
              <span>{commitBusy ? 'Saving…' : 'Save and share'}</span>
            </Button>
            <Button
              type="button"
              variant="outline"
              size="sm"
              data-export-zip
              disabled={disabled || zipBusy}
              onClick={() => void exportZip()}
            >
              {zipBusy ? (
                <Spinner aria-hidden="true" className="size-3.5" />
              ) : (
                <FileText aria-hidden="true" className="size-3.5" />
              )}
              <span>{zipBusy ? 'Exporting…' : 'Export as zip'}</span>
            </Button>
            {review.blocked && !overrideOk ? (
              <span className="text-micro text-muted-foreground">Blocked until fixed or overridden</span>
            ) : null}
          </div>
        </>
      ) : null}

      <ConnectGitHubDialog
        open={connectOpen}
        onOpenChange={setConnectOpen}
        workspaceId={workspaceId}
        workspaceName={workspaceName}
        onConnected={async () => {
          await onGitHubConnected?.();
        }}
      />
    </section>
  );
}
