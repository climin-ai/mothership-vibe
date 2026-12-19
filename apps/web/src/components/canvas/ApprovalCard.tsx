import { useState } from 'react';
import { Check, Close, Shield } from '@neaticons/react';
import { ApiClientError, api } from '@/lib/api';
import { cn } from '@/lib/utils';
import { Spinner } from '@/components/ui/spinner';
import {
  approvalDecisionInput,
  approvalToolLabel,
  describeApprovalTarget,
  type ApprovalRequestData,
} from '@/lib/approval-cards';

/**
 * P2.7 — Approval card (DESIGN.md §5.5).
 *
 * Shown inline in the feed for a `data-approval` part: the stream is paused
 * server-side until the operator answers POST /runs/{id}/approvals. Approve
 * resumes the stream; Deny makes the tool result a BLOCKED card
 * (`approval_required`). "Remember for session" persists a session-scoped
 * approval grant (the pattern is chosen by the server).
 *
 * States: pending, submitting (disabled + spinner on the chosen button),
 * approved / denied (compact resolved row), and an inline role="alert" error
 * if the decision request fails (buttons return to pending so it can be
 * retried).
 */
type Phase = 'pending' | 'approving' | 'denying' | 'approved' | 'denied';

const denyClass =
  'flex items-center justify-center gap-1.5 rounded-md border border-error-border bg-card px-2.5 py-1.5 text-ui text-error-text transition-colors duration-150 hover:bg-error-bg focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-60';

const approveClass =
  'flex items-center justify-center gap-1.5 rounded-md border border-muted-foreground bg-primary px-2.5 py-1.5 text-ui font-semibold text-primary-foreground transition-colors duration-150 hover:bg-primary-hover focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:border-border disabled:bg-border disabled:text-muted-foreground';

export function ApprovalCard({ approval }: { approval: ApprovalRequestData }) {
  const [phase, setPhase] = useState<Phase>('pending');
  const [remember, setRemember] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const submitting = phase === 'approving' || phase === 'denying';
  const resolved = phase === 'approved' || phase === 'denied';
  const label = approvalToolLabel(approval.tool_name);
  const target = describeApprovalTarget(approval);

  async function decide(decision: 'approve' | 'deny'): Promise<void> {
    if (submitting || resolved) return;
    setError(null);
    setPhase(decision === 'approve' ? 'approving' : 'denying');
    try {
      await api.runs.approve(approval.run_id, approvalDecisionInput(approval, decision, remember));
      setPhase(decision === 'approve' ? 'approved' : 'denied');
    } catch (caught) {
      setPhase('pending');
      setError(
        caught instanceof ApiClientError
          ? caught.message
          : 'Could not send the decision. Check the connection and try again.',
      );
    }
  }

  if (resolved) {
    const approved = phase === 'approved';
    return (
      <section
        aria-label={`Approval ${approved ? 'approved' : 'denied'}: ${label}`}
        className={cn(
          'rounded-lg border bg-card px-3 py-2 shadow-highlight',
          approved ? 'border-success-border' : 'border-error-border',
        )}
      >
        <p
          className={cn(
            'flex items-center gap-1.5 text-ui',
            approved ? 'text-success-text' : 'text-error-text',
          )}
        >
          {approved ? (
            <Check aria-hidden="true" className="h-3.5 w-3.5" />
          ) : (
            <Close aria-hidden="true" className="h-3.5 w-3.5" />
          )}
          <span>
            {approved ? 'Approved' : 'Denied'} — {label}
          </span>
        </p>
        {target.length > 0 ? (
          <p className="mt-1 truncate font-mono text-code text-muted-foreground">{target}</p>
        ) : null}
      </section>
    );
  }

  return (
    <section
      aria-label={`Approval needed: ${label}`}
      className="overflow-hidden rounded-lg border border-warning-border bg-card shadow-highlight"
    >
      <header className="flex flex-wrap items-center gap-2 border-b border-border px-3 py-2">
        <Shield aria-hidden="true" className="h-3.5 w-3.5 shrink-0 text-warning-text" />
        <span className="text-ui font-medium text-foreground">{label}</span>
        <span className="rounded-full border border-warning-border bg-warning-bg px-2 py-0.5 text-micro font-medium text-warning-text">
          NEEDS APPROVAL
        </span>
      </header>

      <div className="space-y-1.5 px-3 py-2.5">
        {target.length > 0 ? (
          <p className="break-words font-mono text-code text-foreground">{target}</p>
        ) : null}
        {approval.reason.length > 0 ? (
          <p className="text-ui text-muted-foreground">{approval.reason}</p>
        ) : null}
        {approval.resource_pattern ? (
          <p className="font-mono text-micro text-muted-foreground">
            Remember pattern: {approval.resource_pattern}
          </p>
        ) : null}
      </div>

      <footer className="flex flex-wrap items-center gap-2 border-t border-border px-3 py-2">
        <button
          type="button"
          onClick={() => void decide('deny')}
          disabled={submitting}
          className={denyClass}
        >
          {phase === 'denying' ? (
            <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
          ) : (
            <Close aria-hidden="true" className="h-3.5 w-3.5" />
          )}
          <span>Deny</span>
        </button>
        <button
          type="button"
          onClick={() => void decide('approve')}
          disabled={submitting}
          className={approveClass}
        >
          {phase === 'approving' ? (
            <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
          ) : (
            <Check aria-hidden="true" className="h-3.5 w-3.5" />
          )}
          <span>Approve</span>
        </button>
        <label className="ms-auto flex items-center gap-1.5 text-ui text-muted-foreground">
          <input
            type="checkbox"
            checked={remember}
            onChange={(event) => setRemember(event.target.checked)}
            disabled={submitting}
            className="h-3.5 w-3.5 accent-[var(--primary)]"
          />
          <span>Remember for session</span>
        </label>
      </footer>

      {error ? (
        <p
          role="alert"
          className="border-t border-error-border bg-error-bg px-3 py-2 text-ui text-error-text"
        >
          {error}
        </p>
      ) : null}
    </section>
  );
}
