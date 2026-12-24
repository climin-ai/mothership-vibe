import type { ReviewReport, ReportStatus, ReviewStatus } from '@mothership/shared';
import { formatUsd } from './utils';

/**
 * Phase 9 MR-16 — pure presentation helpers for the final report card.
 * Go derives the verdict/staleness; the UI only labels it and explains gaps.
 */
export const REPORT_STATUS_LABELS: Record<ReportStatus, string> = {
  passed: 'Passed',
  failed: 'Failed',
  blocked: 'Blocked',
  incomplete: 'Incomplete',
  cancelled: 'Cancelled',
};

export const REPORT_REVIEW_LABELS: Record<ReviewStatus, string> = {
  pending: 'Needs review',
  accepted: 'Accepted',
  changes_requested: 'Changes requested',
};

export const REPORT_FINDING_LABELS: Record<string, string> = {
  met: 'Met',
  not_met: 'Not met',
  unverified: 'Unverified',
};

export const REPORT_CHECK_STATUS_LABELS: Record<string, string> = {
  passed: 'Passed',
  failed: 'Failed',
  unavailable: 'Unavailable',
  denied: 'Denied',
  timed_out: 'Timed out',
  cancelled: 'Cancelled',
  error: 'Error',
  skipped: 'Skipped',
};

export const REPORT_CORRECTION_REASON_LABELS: Record<string, string> = {
  exhausted: 'Correction budget exhausted',
  no_progress: 'No progress from the correction',
  repeated_failure: 'The same failure repeated',
  cancelled: 'Cancelled',
  policy_denied: 'Denied by policy',
  missing_approval: 'Approval was missing',
  unsafe_action: 'Unsafe action stopped',
  blocked: 'Blocked by policy',
  incomplete: 'Incomplete evaluation',
  interrupted: 'Interrupted by a restart',
  in_progress: 'Another correction was in progress',
  error: 'Correction error',
};

export function reportStatusLabel(status: ReportStatus | string): string {
  return REPORT_STATUS_LABELS[status as ReportStatus] ?? String(status);
}

export function reportStatusTone(
  status: ReportStatus | string,
): 'success' | 'danger' | 'warning' | 'neutral' {
  switch (status) {
    case 'passed':
      return 'success';
    case 'failed':
      return 'danger';
    case 'incomplete':
    case 'blocked':
      return 'warning';
    default:
      return 'neutral';
  }
}

export function reportReviewLabel(status: ReviewStatus | string): string {
  return REPORT_REVIEW_LABELS[status as ReviewStatus] ?? String(status);
}

export function reportFindingLabel(status: string): string {
  return REPORT_FINDING_LABELS[status] ?? status;
}

export function reportCheckStatusLabel(status: string): string {
  return REPORT_CHECK_STATUS_LABELS[status] ?? status;
}

export function reportCorrectionReasonLabel(reason: string | undefined): string {
  if (!reason) return '';
  return REPORT_CORRECTION_REASON_LABELS[reason] ?? reason;
}

/** Count the unresolved checks shown in the report header. */
export function reportUnresolvedCount(report: ReviewReport): number {
  const covered = new Set(report.missing_checks.map((check) => check.criterion_id));
  const extraCriteria = report.criteria.filter(
    (criterion) =>
      criterion.required && criterion.status !== 'met' && !covered.has(criterion.id),
  ).length;
  return report.missing_checks.length + extraCriteria;
}

/** Lead copy explaining the outcome in plain text, including incomplete/stale. */
export function reportOutcomeExplanation(report: ReviewReport): string {
  if (report.stale) {
    return 'Stale — the candidate diff or Force selection changed after this verdict was recorded. Generate a new report before accepting it.';
  }
  switch (report.status) {
    case 'passed':
      return 'Passed — every required criterion and check was verified.';
    case 'failed':
      return report.reason
        ? `Failed — ${report.reason}`
        : 'Failed — a required check or Judge finding did not pass.';
    case 'blocked':
      return report.reason
        ? `Blocked — ${report.reason}`
        : 'Blocked — policy or approval prevented verification.';
    case 'incomplete':
      return report.reason
        ? `Incomplete — ${report.reason} Review the unresolved checks before relying on this result.`
        : 'Incomplete — some required evidence or independent judgment is missing. Review the unresolved checks before relying on this result.';
    case 'cancelled':
      return report.reason
        ? `Cancelled — ${report.reason}`
        : 'Cancelled — verification or judgment did not finish.';
    default:
      return report.summary;
  }
}

export function formatReportCost(cost: number | null | undefined): string {
  return formatUsd(cost);
}

export function formatReportTokens(value: number): string {
  return new Intl.NumberFormat('en-US').format(Math.max(0, Math.round(value)));
}
