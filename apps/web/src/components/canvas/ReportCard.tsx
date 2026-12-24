import { useEffect, useState } from 'react';
import { ChevronRight } from '@neaticons/react';
import type { LessonProposal, ReviewReport } from '@mothership/shared';
import { AnimatedBadge } from '@/components/motion/animated-badge';
import { Button } from '@/components/ui/button';
import { Spinner } from '@/components/ui/spinner';
import { Textarea } from '@/components/ui/textarea';
import { ApiClientError, api } from '@/lib/api';
import {
  formatReportCost,
  formatReportTokens,
  reportCheckStatusLabel,
  reportCorrectionReasonLabel,
  reportFindingLabel,
  reportOutcomeExplanation,
  reportReviewLabel,
  reportStatusLabel,
  reportStatusTone,
  reportUnresolvedCount,
} from '@/lib/report-ui';
import { cn } from '@/lib/utils';

/**
 * Phase 9 MR-16 — one collapsible final report for human review.
 *
 * Leads with the outcome and unresolved checks, then exposes evidence,
 * criteria, Judge findings, corrections, fallback calls, usage and the
 * candidate diff. Accept / request changes record a review decision only:
 * they never commit, push or apply. Force Apply stays a separate action.
 */
export function ReportCard({
  report: initialReport,
  defaultOpen = false,
  onReviewed,
}: {
  report: ReviewReport;
  defaultOpen?: boolean;
  onReviewed?: (report: ReviewReport) => void;
}) {
  const [report, setReport] = useState<ReviewReport>(initialReport);
  const [expanded, setExpanded] = useState(defaultOpen);
  const [note, setNote] = useState('');
  const [busy, setBusy] = useState<'accept' | 'request_changes' | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [lesson, setLesson] = useState<LessonProposal | null>(null);
  const [lessonBusy, setLessonBusy] = useState(false);
  const [lessonAttempted, setLessonAttempted] = useState(false);
  const [lessonError, setLessonError] = useState<string | null>(null);

  useEffect(() => {
    setReport(initialReport);
    setNote(initialReport.review.note ?? '');
    setLesson(null);
    setLessonAttempted(false);
    setLessonError(null);
    // Refresh the persisted review/staleness state after reload; keep the
    // marker's report if the service is unavailable.
    let cancelled = false;
    setLoading(true);
    void api.reports
      .get(initialReport.id)
      .then((fresh) => {
        if (cancelled) return;
        setReport(fresh);
        setNote(fresh.review.note ?? '');
        onReviewed?.(fresh);
      })
      .catch(() => undefined)
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
    // Only the report identity drives the reopen refresh.
  }, [initialReport.id]);

  const unresolved = reportUnresolvedCount(report);
  const review = report.review;
  const stale = report.stale || !report.verdict_valid;
  const canReview = !stale && busy === null;
  const canProposeLesson =
    !stale &&
    report.status === 'passed' &&
    review.status === 'accepted' &&
    busy === null &&
    !lessonBusy;

  async function proposeLesson() {
    if (!canProposeLesson) return;
    setLessonBusy(true);
    setLessonError(null);
    try {
      const result = await api.reports.lesson(report.id);
      setLesson(result.proposal);
      setLessonAttempted(true);
    } catch (caught) {
      setLessonError(
        caught instanceof ApiClientError ? caught.message : 'Could not propose a reusable lesson.',
      );
      if (caught instanceof ApiClientError && caught.status === 409 && caught.details?.stale) {
        try {
          const fresh = await api.reports.get(report.id);
          setReport(fresh);
          setLesson(null);
          setLessonAttempted(false);
          onReviewed?.(fresh);
        } catch {
          // Keep the inline stale message when the refresh also fails.
        }
      }
    } finally {
      setLessonBusy(false);
    }
  }

  async function submit(action: 'accept' | 'request_changes') {
    if (!canReview) return;
    setBusy(action);
    setError(null);
    try {
      const updated = await api.reports.review(report.id, {
        action,
        ...(note.trim() ? { note: note.trim() } : {}),
      });
      setReport(updated);
      setNote(updated.review.note ?? '');
      onReviewed?.(updated);
    } catch (caught) {
      setError(
        caught instanceof ApiClientError ? caught.message : 'Could not save the review decision.',
      );
      if (caught instanceof ApiClientError && caught.status === 409) {
        // A stale candidate/selection invalidated the verdict: refresh the
        // persisted report so the stale state and disabled actions render.
        try {
          const fresh = await api.reports.get(report.id);
          setReport(fresh);
          onReviewed?.(fresh);
        } catch {
          // Keep the inline conflict message when the refresh also fails.
        }
      }
    } finally {
      setBusy(null);
    }
  }

  return (
    <section
      data-review-report={report.id}
      data-report-status={report.status}
      data-report-stale={stale ? 'true' : 'false'}
      aria-label="Final report"
      className={cn(
        'rounded-lg border bg-sidebar px-3.5 py-3 text-ui',
        stale ? 'border-warning-border' : 'border-border',
      )}
    >
      <div className="flex flex-wrap items-center gap-2">
        <button
          type="button"
          aria-expanded={expanded}
          aria-controls={`report-body-${report.id}`}
          onClick={() => setExpanded((value) => !value)}
          className="flex min-w-0 items-center gap-1.5 rounded-md text-start transition-colors duration-150 hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
        >
          <ChevronRight
            aria-hidden="true"
            className={cn(
              'h-3 w-3 shrink-0 text-text-muted transition-transform duration-150',
              expanded && 'rotate-90',
            )}
          />
          <span className="label-micro text-muted-foreground">Final report</span>
        </button>
        <AnimatedBadge status={reportStatusTone(report.status)} size="sm" showIcon={false}>
          {reportStatusLabel(report.status)}
        </AnimatedBadge>
        {stale ? (
          <AnimatedBadge status="warning" size="sm" showIcon={false}>
            Stale
          </AnimatedBadge>
        ) : (
          <AnimatedBadge status="info" size="sm" showIcon={false}>
            {reportReviewLabel(review.status)}
          </AnimatedBadge>
        )}
        <span className="text-micro text-muted-foreground">
          {unresolved === 0
            ? 'No unresolved checks'
            : `${unresolved} unresolved ${unresolved === 1 ? 'check' : 'checks'}`}
        </span>
        {report.captain_verdict ? (
          <span className="font-mono text-micro text-muted-foreground">
            Captain: {report.captain_verdict.toUpperCase()}
          </span>
        ) : null}
        {report.brief_version ? (
          <span className="font-mono text-micro text-muted-foreground">
            Brief v{report.brief_version}
          </span>
        ) : null}
        <span className="ms-auto font-mono text-micro text-muted-foreground">{report.id}</span>
        {loading ? (
          <Spinner aria-hidden="true" className="h-3 w-3 animate-spin text-muted-foreground" />
        ) : null}
      </div>

      <p
        data-report-outcome
        className={cn(
          'mt-2 text-body [overflow-wrap:anywhere]',
          report.status === 'passed' && !stale
            ? 'text-success-text'
            : stale || report.status === 'blocked' || report.status === 'incomplete'
              ? 'text-warning-text'
              : report.status === 'failed'
                ? 'text-error-text'
                : 'text-foreground',
        )}
      >
        {reportOutcomeExplanation(report)}
      </p>
      {report.summary && report.summary !== reportOutcomeExplanation(report) ? (
        <p className="mt-1 whitespace-pre-wrap text-micro text-muted-foreground [overflow-wrap:anywhere]">
          {report.summary}
        </p>
      ) : null}

      {unresolved > 0 ? (
        <div
          data-report-unresolved
          className="mt-2 rounded-md border border-warning-border bg-warning-bg px-2.5 py-2 text-warning-text"
        >
          <p className="label-micro">Unresolved checks</p>
          <ul className="mt-1 list-disc space-y-0.5 ps-4 text-micro">
            {report.missing_checks.map((check, index) => (
              <li key={`${check.criterion_id}-${check.check_type}-${index}`}>
                <span className="font-mono">{check.criterion_id}</span> · {check.check_type} ·{' '}
                {reportCheckStatusLabel(check.status)} — {check.reason}
              </li>
            ))}
            {report.criteria
              .filter(
                (criterion) =>
                  criterion.required &&
                  criterion.status !== 'met' &&
                  !report.missing_checks.some((check) => check.criterion_id === criterion.id),
              )
              .map((criterion) => (
                <li key={`criterion-${criterion.id}`}>
                  <span className="font-mono">{criterion.id}</span> ·{' '}
                  {reportFindingLabel(criterion.status)} — {criterion.finding}
                </li>
              ))}
          </ul>
        </div>
      ) : null}

      {expanded ? (
        <div
          id={`report-body-${report.id}`}
          className="mt-3 flex flex-col gap-3 border-t border-border pt-3"
        >
          {/* Criteria + evidence */}
          <section aria-label="Criteria and evidence" className="flex flex-col gap-1.5">
            <h4 className="label-micro text-muted-foreground">Criteria and evidence</h4>
            {report.criteria.length === 0 ? (
              <p className="text-micro text-muted-foreground">
                No frozen Brief criteria were recorded for this report.
              </p>
            ) : (
              <ul className="flex flex-col gap-2">
                {report.criteria.map((criterion) => (
                  <li
                    key={criterion.id}
                    data-report-criterion={criterion.id}
                    data-report-criterion-status={criterion.status}
                    className="rounded-md border border-border bg-card px-2.5 py-2"
                  >
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="font-mono text-code text-foreground">{criterion.id}</span>
                      <span className="text-micro text-muted-foreground">
                        {criterion.category ?? 'correctness'} ·{' '}
                        {criterion.required ? 'required' : 'optional'}
                      </span>
                      <span className="ms-auto">
                        <AnimatedBadge
                          status={
                            criterion.status === 'met'
                              ? 'success'
                              : criterion.status === 'not_met'
                                ? 'danger'
                                : 'warning'
                          }
                          size="sm"
                          showIcon={false}
                        >
                          {reportFindingLabel(criterion.status)}
                        </AnimatedBadge>
                      </span>
                    </div>
                    <p className="mt-1 text-micro text-muted-foreground">
                      Expected: {criterion.expected}
                    </p>
                    <p className="mt-0.5 text-ui text-foreground [overflow-wrap:anywhere]">
                      {criterion.finding}
                    </p>
                    {criterion.evidence_refs.length > 0 ? (
                      <p className="mt-0.5 font-mono text-micro text-muted-foreground [overflow-wrap:anywhere]">
                        Evidence: {criterion.evidence_refs.join(' · ')}
                      </p>
                    ) : null}
                    {criterion.checks.length > 0 ? (
                      <ul className="mt-1.5 flex flex-col gap-1">
                        {criterion.checks.map((check) => (
                          <li
                            key={check.id}
                            data-evidence-check={check.id}
                            data-evidence-status={check.status}
                            className="rounded border border-border bg-background px-2 py-1 font-mono text-micro text-muted-foreground"
                          >
                            <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
                              <span className="text-foreground">{check.check_type}</span>
                              <span
                                className={
                                  check.status === 'passed'
                                    ? 'text-success-text'
                                    : check.status === 'failed' || check.status === 'denied'
                                      ? 'text-error-text'
                                      : 'text-warning-text'
                                }
                              >
                                {reportCheckStatusLabel(check.status)}
                              </span>
                              {typeof check.exit_code === 'number' ? (
                                <span>exit {check.exit_code}</span>
                              ) : null}
                              <span>{check.duration_ms} ms</span>
                              {check.sandbox_layer ? <span>{check.sandbox_layer}</span> : null}
                              <span className="min-w-0 [overflow-wrap:anywhere]">
                                {check.evidence_ref}
                              </span>
                            </div>
                            {check.reason ? <p className="mt-0.5">Reason: {check.reason}</p> : null}
                            {check.output ? (
                              <details className="mt-1">
                                <summary className="cursor-pointer text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring">
                                  Check output{check.truncated ? ' (truncated)' : ''}
                                </summary>
                                <pre className="mt-1 max-h-48 overflow-auto whitespace-pre-wrap break-all rounded bg-background p-1.5 text-foreground">
                                  {check.output}
                                </pre>
                              </details>
                            ) : null}
                          </li>
                        ))}
                      </ul>
                    ) : null}
                  </li>
                ))}
              </ul>
            )}
          </section>

          {/* Missing checks */}
          {report.missing_checks.length > 0 ? (
            <section aria-label="Missing checks" className="flex flex-col gap-1">
              <h4 className="label-micro text-muted-foreground">Missing checks</h4>
              <ul className="flex flex-col gap-0.5 text-micro text-muted-foreground">
                {report.missing_checks.map((check, index) => (
                  <li key={`missing-${check.criterion_id}-${index}`}>
                    <span className="font-mono text-foreground">{check.criterion_id}</span> ·{' '}
                    {check.check_type} · {reportCheckStatusLabel(check.status)} — {check.reason}
                  </li>
                ))}
              </ul>
            </section>
          ) : null}

          {/* Judge findings */}
          <section aria-label="Judge findings" className="flex flex-col gap-1">
            <h4 className="label-micro text-muted-foreground">Judge findings</h4>
            {report.evaluation ? (
              <>
                <p className="text-ui text-foreground [overflow-wrap:anywhere]">
                  {report.evaluation.summary}
                </p>
                {report.evaluation.scores ? (
                  <p className="font-mono text-micro text-muted-foreground">
                    Advisory scores:{' '}
                    {Object.entries(report.evaluation.scores)
                      .filter(([, value]) => typeof value === 'number')
                      .map(([key, value]) => `${key} ${value}`)
                      .join(' · ') || 'none'}
                  </p>
                ) : null}
                <ul className="flex flex-col gap-0.5 text-micro text-muted-foreground">
                  {report.evaluation.findings.map((finding) => (
                    <li key={finding.criterion_id}>
                      <span className="font-mono text-foreground">{finding.criterion_id}</span> ·{' '}
                      {reportFindingLabel(finding.status)} — {finding.finding}
                    </li>
                  ))}
                </ul>
              </>
            ) : (
              <p className="text-micro text-muted-foreground">
                No independent Judge assessment was recorded for this report.
              </p>
            )}
          </section>

          {/* Corrections */}
          <section aria-label="Corrections" className="flex flex-col gap-1">
            <h4 className="label-micro text-muted-foreground">Corrections</h4>
            <p className="font-mono text-micro text-muted-foreground">
              {report.corrections.used} used · {report.corrections.remaining} remaining · limit{' '}
              {report.corrections.limit}
              {report.corrections.stop_reason
                ? ` · ${reportCorrectionReasonLabel(report.corrections.stop_reason)}`
                : ''}
            </p>
            {report.corrections.events.length > 0 ? (
              <ul className="flex flex-col gap-0.5 text-micro text-muted-foreground">
                {report.corrections.events.map((event, index) => (
                  <li key={`${event.id}-${index}`}>
                    Attempt {event.attempt} · {event.status}
                    {event.reason ? ` · ${reportCorrectionReasonLabel(event.reason)}` : ''}
                    {event.findings.length > 0
                      ? ` · ${event.findings.map((finding) => finding.criterion_id).join(', ')}`
                      : ''}
                  </li>
                ))}
              </ul>
            ) : null}
          </section>

          {/* Fallback calls */}
          <section aria-label="Fallback calls" className="flex flex-col gap-1">
            <h4 className="label-micro text-muted-foreground">Fallback calls</h4>
            {report.fallback_calls.length === 0 ? (
              <p className="text-micro text-muted-foreground">No fallback calls were used.</p>
            ) : (
              <ul className="flex flex-col gap-0.5 font-mono text-micro text-muted-foreground">
                {report.fallback_calls.map((call, index) => (
                  <li key={`${call.call_id ?? 'fallback'}-${index}`}>
                    {call.role}:{' '}
                    {call.source ? `${call.source.model_id || call.source.provider_id} → ` : ''}
                    {call.destination.model_id || call.destination.provider_id}
                    {call.skipped ? ' · skipped' : ''}
                    {call.reason ? ` · ${call.reason}` : ''}
                    {call.message ? ` — ${call.message}` : ''}
                  </li>
                ))}
              </ul>
            )}
          </section>

          {/* Usage */}
          <section aria-label="Usage" className="flex flex-col gap-1">
            <h4 className="label-micro text-muted-foreground">Usage</h4>
            <p className="font-mono text-micro tabular-nums text-muted-foreground">
              {formatReportTokens(report.usage.input_tokens + report.usage.output_tokens)} tokens
              {' · '}
              {formatReportCost(report.usage.cost_usd)}
            </p>
            {report.usage.calls.length > 0 ? (
              <div className="overflow-x-auto rounded border border-border bg-card">
                <table className="w-full border-collapse text-start text-micro">
                  <thead>
                    <tr className="border-b border-border text-muted-foreground">
                      <th scope="col" className="px-2 py-1 text-start font-medium">
                        Role
                      </th>
                      <th scope="col" className="px-2 py-1 text-start font-medium">
                        Model
                      </th>
                      <th scope="col" className="px-2 py-1 text-end font-medium">
                        Tokens
                      </th>
                      <th scope="col" className="px-2 py-1 text-end font-medium">
                        Cost
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {report.usage.calls.map((call) => (
                      <tr key={call.id} className="border-b border-border last:border-0">
                        <td className="px-2 py-1 font-mono">{call.role}</td>
                        <td className="px-2 py-1 font-mono [overflow-wrap:anywhere]">
                          {call.model_id}
                          {call.fallback_of_call_id ? ' · fallback' : ''}
                        </td>
                        <td className="px-2 py-1 text-end font-mono tabular-nums">
                          {formatReportTokens(call.input_tokens + call.output_tokens)}
                        </td>
                        <td className="px-2 py-1 text-end font-mono tabular-nums">
                          {formatReportCost(call.cost_usd)}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            ) : null}
          </section>

          {/* Candidate diff */}
          <section aria-label="Candidate diff" className="flex flex-col gap-1">
            <h4 className="label-micro text-muted-foreground">Candidate diff</h4>
            {report.changed_files.length > 0 ? (
              <p className="font-mono text-micro text-muted-foreground [overflow-wrap:anywhere]">
                {report.changed_files.join(' · ')}
              </p>
            ) : (
              <p className="text-micro text-muted-foreground">No file changes were recorded.</p>
            )}
            {report.candidate_diff ? (
              <details className="rounded-md border border-border bg-card">
                <summary className="cursor-pointer px-2.5 py-1.5 text-ui text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring">
                  Show candidate diff{report.diff_truncated ? ' (truncated)' : ''}
                </summary>
                <pre className="max-h-72 overflow-auto border-t border-border px-2.5 py-2 font-mono text-code">
                  {report.candidate_diff.split('\n').map((line, index) => (
                    <span
                      key={index}
                      className={cn(
                        'block whitespace-pre-wrap break-all',
                        line.startsWith('+++') ||
                          line.startsWith('---') ||
                          line.startsWith('diff --git')
                          ? 'text-muted-foreground'
                          : line.startsWith('@@')
                            ? 'bg-diff-hunk-bg text-diff-hunk-text'
                            : line.startsWith('+')
                              ? 'bg-diff-add-bg text-diff-add-text'
                              : line.startsWith('-')
                                ? 'bg-diff-del-bg text-diff-del-text'
                                : 'text-foreground',
                      )}
                    >
                      {line || ' '}
                    </span>
                  ))}
                </pre>
              </details>
            ) : null}
          </section>

          {/* Human review */}
          <section
            aria-label="Human review"
            className="flex flex-col gap-1.5 border-t border-border pt-2.5"
          >
            <div className="flex flex-wrap items-center gap-2">
              <h4 className="label-micro text-muted-foreground">Human review</h4>
              <AnimatedBadge
                status={
                  review.status === 'accepted'
                    ? 'success'
                    : review.status === 'changes_requested'
                      ? 'warning'
                      : 'neutral'
                }
                size="sm"
                showIcon={false}
              >
                {reportReviewLabel(review.status)}
              </AnimatedBadge>
              {review.reviewed_at ? (
                <span className="font-mono text-micro text-muted-foreground">
                  {review.reviewed_at}
                </span>
              ) : null}
            </div>
            {stale ? (
              <p className="text-micro text-warning-text">
                This verdict is stale. Generate a fresh report for the changed candidate or
                selection before accepting or requesting changes.
              </p>
            ) : null}
            {review.note ? (
              <p className="whitespace-pre-wrap text-micro text-muted-foreground [overflow-wrap:anywhere]">
                Note: {review.note}
              </p>
            ) : null}
            <Textarea
              aria-label="Review note"
              value={note}
              rows={2}
              disabled={busy !== null || stale}
              placeholder="Optional note for the next turn…"
              onChange={(event) => setNote(event.target.value)}
              className="min-h-12 resize-none text-ui"
            />
            <div className="flex flex-wrap items-center gap-2">
              <Button
                type="button"
                variant="outline"
                size="xs"
                disabled={!canReview}
                aria-busy={busy === 'request_changes' || undefined}
                onClick={() => void submit('request_changes')}
              >
                {busy === 'request_changes' ? (
                  <Spinner aria-hidden="true" className="h-3 w-3 animate-spin" />
                ) : null}
                <span>Request changes</span>
              </Button>
              <Button
                type="button"
                size="xs"
                disabled={!canReview}
                aria-busy={busy === 'accept' || undefined}
                onClick={() => void submit('accept')}
              >
                {busy === 'accept' ? (
                  <Spinner aria-hidden="true" className="h-3 w-3 animate-spin" />
                ) : null}
                <span>Accept report</span>
              </Button>
              <Button
                type="button"
                variant="outline"
                size="xs"
                disabled={!canProposeLesson}
                aria-busy={lessonBusy || undefined}
                onClick={() => void proposeLesson()}
              >
                {lessonBusy ? (
                  <Spinner aria-hidden="true" className="h-3 w-3 animate-spin" />
                ) : null}
                <span>Propose lesson</span>
              </Button>
              <span className="text-micro text-muted-foreground">
                Accepting records your review only — it never commits, pushes or applies changes.
              </span>
            </div>
            <p className="text-micro text-muted-foreground">
              The optional Memory model proposes a reusable lesson from an accepted, passing report.
              It is read-only and never writes files or memory.
            </p>
            {error ? (
              <p
                role="alert"
                className="break-words rounded-md border border-error-border bg-error-bg px-2.5 py-1.5 text-micro text-error-text"
              >
                {error}
              </p>
            ) : null}
            {lessonError ? (
              <p
                role="alert"
                className="break-words rounded-md border border-error-border bg-error-bg px-2.5 py-1.5 text-micro text-error-text"
              >
                {lessonError}
              </p>
            ) : null}
          </section>

          {lessonAttempted ? (
            <section
              aria-label="Lesson proposal"
              data-lesson-proposal={lesson ? lesson.id : 'abstained'}
              className="flex flex-col gap-1.5 border-t border-border pt-2.5"
            >
              <h4 className="label-micro text-muted-foreground">Lesson proposal</h4>
              {lesson ? (
                <>
                  <dl className="flex flex-col gap-1 text-ui">
                    <div>
                      <dt className="text-micro text-muted-foreground">Root cause</dt>
                      <dd className="text-foreground [overflow-wrap:anywhere]">
                        {lesson.root_cause}
                      </dd>
                    </div>
                    <div>
                      <dt className="text-micro text-muted-foreground">Proven fix</dt>
                      <dd className="text-foreground [overflow-wrap:anywhere]">
                        {lesson.proven_fix}
                      </dd>
                    </div>
                    <div>
                      <dt className="text-micro text-muted-foreground">Prevention rule</dt>
                      <dd className="text-foreground [overflow-wrap:anywhere]">
                        {lesson.prevention_rule}
                      </dd>
                    </div>
                  </dl>
                  <p className="font-mono text-micro text-muted-foreground [overflow-wrap:anywhere]">
                    Evidence: {lesson.evidence_refs.join(' · ')}
                  </p>
                  <p className="text-micro text-muted-foreground">
                    Proposal only — nothing is saved to memory or files until a separate Phase 12
                    approval and storage step is available.
                  </p>
                </>
              ) : (
                <p className="text-micro text-muted-foreground">
                  No reusable lesson was proposed from this outcome.
                </p>
              )}
            </section>
          ) : null}
        </div>
      ) : null}
    </section>
  );
}
