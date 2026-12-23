import { useState } from 'react';
import { AlertTriangle, Check, Close, Shield } from '@neaticons/react';
import { ApiClientError, api } from '@/lib/api';
import { cn } from '@/lib/utils';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Spinner } from '@/components/ui/spinner';
import { Alert, AlertContent, AlertDescription, AlertIcon } from '@/components/motion/alert';
import { AnimatedBadge } from '@/components/motion/animated-badge';
import { Checkbox } from '@/components/motion/checkbox';
import {
  approvalDecisionInput,
  approvalToolLabel,
  describeApprovalTarget,
  doomLoopDecisionInput,
  type ApprovalRequestData,
  type DoomLoopAction,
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

export function ApprovalCard({ approval }: { approval: ApprovalRequestData }) {
  const [phase, setPhase] = useState<Phase>('pending');
  const [remember, setRemember] = useState(false);
  const [error, setError] = useState<string | null>(null);
  // VB-8 doom-loop choices (plain message with try another / hint / stop).
  const [hintOpen, setHintOpen] = useState(false);
  const [hint, setHint] = useState('');
  const [doomAction, setDoomAction] = useState<DoomLoopAction | null>(null);
  const [pendingAction, setPendingAction] = useState<DoomLoopAction | null>(null);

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

  async function decideDoom(action: DoomLoopAction): Promise<void> {
    if (submitting || resolved) return;
    if (action === 'hint' && hint.trim().length === 0) return;
    setError(null);
    setPendingAction(action);
    setPhase(action === 'stop' ? 'denying' : 'approving');
    try {
      await api.runs.approve(approval.run_id, doomLoopDecisionInput(approval, action, hint));
      setDoomAction(action);
      setPhase(action === 'stop' ? 'denied' : 'approved');
    } catch (caught) {
      setPhase('pending');
      setError(
        caught instanceof ApiClientError
          ? caught.message
          : 'Could not send your choice. Check the connection and try again.',
      );
    } finally {
      setPendingAction(null);
    }
  }

  if (resolved && approval.kind === 'doom_loop') {
    const stopped = doomAction === 'stop';
    const copy =
      doomAction === 'stop'
        ? 'Stopped — the run was ended.'
        : doomAction === 'hint'
          ? 'Hint sent — the agent will try again with your hint.'
          : 'Trying another approach.';
    return (
      <section
        data-doom-loop-resolved
        aria-label={copy}
        className={cn(
          'rounded-lg border bg-card px-3 py-2 shadow-highlight',
          stopped ? 'border-error-border' : 'border-success-border',
        )}
      >
        <p
          className={cn(
            'flex items-center gap-1.5 text-ui',
            stopped ? 'text-error-text' : 'text-success-text',
          )}
        >
          {stopped ? (
            <Close aria-hidden="true" className="h-3.5 w-3.5" />
          ) : (
            <Check aria-hidden="true" className="h-3.5 w-3.5" />
          )}
          <span>{copy}</span>
        </p>
      </section>
    );
  }

  if (approval.kind === 'doom_loop') {
    return (
      <section
        data-doom-loop-card
        aria-label="The agent seems stuck"
        className="overflow-hidden rounded-lg border border-warning-border bg-card shadow-highlight"
      >
        <header className="flex flex-wrap items-center gap-2 border-b border-border px-3 py-2">
          <AlertTriangle aria-hidden="true" className="h-3.5 w-3.5 shrink-0 text-warning-text" />
          <span className="text-ui font-medium text-foreground">Agent seems stuck</span>
          <AnimatedBadge
            status="warning"
            size="sm"
            showIcon={false}
            className="h-5 px-2 text-micro font-medium"
          >
            TRY ANOTHER WAY?
          </AnimatedBadge>
        </header>
        <div className="space-y-1.5 px-3 py-2.5">
          <p className="text-ui text-foreground">
            {approval.message || 'The agent seems stuck. Try a different approach?'}
          </p>
          <p className="text-micro text-muted-foreground">
            {label}
            {target.length > 0 ? ` · ${target}` : ''}
            {approval.attempts ? ` · failed ${approval.attempts} times` : ''}
          </p>
          {hintOpen ? (
            <Input
              aria-label="Hint for the agent"
              placeholder="A short hint or direction for the agent"
              maxLength={2000}
              value={hint}
              disabled={submitting}
              onChange={(event) => setHint(event.target.value)}
            />
          ) : null}
        </div>
        <footer className="flex flex-wrap items-center gap-2 border-t border-border px-3 py-2">
          <Button
            type="button"
            size="sm"
            data-doom-try-another
            disabled={submitting}
            onClick={() => void decideDoom('try_another')}
          >
            {pendingAction === 'try_another' ? (
              <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
            ) : null}
            <span>Try another approach</span>
          </Button>
          {hintOpen ? (
            <Button
              type="button"
              variant="outline"
              size="sm"
              data-doom-send-hint
              disabled={submitting || hint.trim().length === 0}
              onClick={() => void decideDoom('hint')}
            >
              {pendingAction === 'hint' ? (
                <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
              ) : null}
              <span>Send hint</span>
            </Button>
          ) : (
            <Button
              type="button"
              variant="outline"
              size="sm"
              data-doom-give-hint
              disabled={submitting}
              onClick={() => setHintOpen(true)}
            >
              <span>Give a hint</span>
            </Button>
          )}
          <Button
            type="button"
            variant="outline"
            size="sm"
            data-doom-stop
            disabled={submitting}
            onClick={() => void decideDoom('stop')}
            className="border-error-border text-error-text hover:bg-error-bg hover:text-error-text"
          >
            {pendingAction === 'stop' ? (
              <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
            ) : null}
            <span>Stop</span>
          </Button>
        </footer>
        {error ? (
          <Alert
            variant="destructive"
            role="alert"
            className="rounded-none border-t border-destructive/20 px-3 py-2 text-ui"
          >
            <AlertIcon />
            <AlertContent>
              <AlertDescription className="text-current">{error}</AlertDescription>
            </AlertContent>
          </Alert>
        ) : null}
      </section>
    );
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
        <AnimatedBadge
          status="warning"
          size="sm"
          showIcon={false}
          className="h-5 px-2 text-micro font-medium"
        >
          NEEDS APPROVAL
        </AnimatedBadge>
      </header>

      <div className="space-y-1.5 px-3 py-2.5">
        {target.length > 0 ? (
          <p className="break-words font-mono text-code text-foreground">{target}</p>
        ) : null}
        {approval.risk ? (
          <p className="flex items-center gap-2">
            <span
              data-risk={approval.risk}
              className={cn(
                'rounded-full border px-2 py-0.5 text-micro font-medium',
                approval.risk === 'high'
                  ? 'border-error-border bg-error-bg text-error-text'
                  : approval.risk === 'medium'
                    ? 'border-warning-border bg-warning-bg text-warning-text'
                    : 'border-success-border bg-success-bg text-success-text',
              )}
            >
              Risk: {approval.risk}
            </span>
            {approval.plain_reason?.length ? (
              <span className="min-w-0 flex-1 text-ui text-muted-foreground">
                {approval.plain_reason}
              </span>
            ) : null}
          </p>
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
        <Button
          type="button"
          variant="outline"
          size="sm"
          onClick={() => void decide('deny')}
          disabled={submitting}
          className="border-error-border text-error-text hover:bg-error-bg hover:text-error-text"
        >
          {phase === 'denying' ? (
            <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
          ) : (
            <Close aria-hidden="true" className="h-3.5 w-3.5" />
          )}
          <span>Deny</span>
        </Button>
        <Button
          type="button"
          size="sm"
          onClick={() => void decide('approve')}
          disabled={submitting}
        >
          {phase === 'approving' ? (
            <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
          ) : (
            <Check aria-hidden="true" className="h-3.5 w-3.5" />
          )}
          <span>Approve</span>
        </Button>
        <Checkbox
          checked={remember}
          onCheckedChange={setRemember}
          disabled={submitting}
          label="Remember for session"
          className="ms-auto gap-2 text-ui text-muted-foreground"
        />
      </footer>

      {error ? (
        <Alert
          variant="destructive"
          role="alert"
          className="rounded-none border-t border-destructive/20 px-3 py-2 text-ui"
        >
          <AlertIcon />
          <AlertContent>
            <AlertDescription className="text-current">{error}</AlertDescription>
          </AlertContent>
        </Alert>
      ) : null}
    </section>
  );
}
