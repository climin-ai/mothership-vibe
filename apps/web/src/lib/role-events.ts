import { correctionEventSchema, evaluationReportSchema, lessonProposalSchema, reviewReportSchema } from '@mothership/shared';
import { ROLE_LABELS } from './model-roles-ui';

/**
 * Phase 9 MR-3/MR-4/MR-5 — parsers for persisted/live role events:
 * `data-brief`, `data-fallback` and `data-report` (docs/API.md §7.1).
 */

export type BriefStatus = 'ready' | 'questions' | 'review' | 'raw_prompt';

export interface BriefContextFileView {
  path: string;
  why: string;
}

export interface BriefStepView {
  id: string;
  title: string;
  detail: string;
  files: string[];
  doneWhen: string;
}

export interface BriefCheckView {
  type: string;
  target: string;
}

export interface BriefCriterionView {
  id: string;
  stepId: string;
  kind: string;
  category: string;
  required: boolean;
  expected: string;
  checkType: string;
  checkTypes: string[];
  checks: BriefCheckView[];
  evidence: string;
  evidenceRequirements: string[];
}

export interface BriefRiskView {
  level: string;
  note: string;
}

export interface BriefView {
  version: number;
  goal: string;
  context: { files: BriefContextFileView[]; notes: string };
  steps: BriefStepView[];
  constraints: string[];
  acceptance: string[];
  criteria: BriefCriterionView[];
  risks: BriefRiskView[];
  questions: string[];
  frozen: boolean;
  objectiveHash: string;
}

export interface BriefEventData {
  runId: string;
  status: BriefStatus;
  brief: BriefView | null;
  evaluationAvailable: boolean;
  message: string;
  /** Phase 9 MR-12: ready/dispatched Briefs are frozen with an objective digest. */
  frozen: boolean;
  objectiveHash: string;
}

export interface FallbackEventData {
  runId: string;
  step: number;
  role: string;
  source: { providerId: string; modelId: string };
  destination: { providerId: string; modelId: string };
  reason: string;
  skipped: boolean;
  message: string;
}

export interface ChangeSummaryData {
  runId: string;
  briefVersion: number | null;
  status: string;
  summary: string;
  changedFiles: string[];
}

function asRecord(value: unknown): Record<string, unknown> | null {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : null;
}

function text(value: unknown): string {
  return typeof value === 'string' ? value.trim() : '';
}

function stringList(value: unknown): string[] {
  return Array.isArray(value)
    ? value.filter((entry): entry is string => typeof entry === 'string').map((entry) => entry.trim()).filter(Boolean)
    : [];
}

function parseBrief(raw: unknown): BriefView | null {
  const record = asRecord(raw);
  if (!record) return null;
  const goal = text(record.goal);
  if (!goal) return null;
  const contextRecord = asRecord(record.context);
  const files = Array.isArray(contextRecord?.files)
    ? contextRecord!.files
        .map((entry) => asRecord(entry))
        .filter((entry): entry is Record<string, unknown> => entry !== null)
        .map((entry) => ({ path: text(entry.path), why: text(entry.why) }))
        .filter((entry) => entry.path.length > 0)
    : [];
  const steps = Array.isArray(record.steps)
    ? record.steps
        .map((entry) => asRecord(entry))
        .filter((entry): entry is Record<string, unknown> => entry !== null)
        .map((entry) => ({
          id: text(entry.id),
          title: text(entry.title),
          detail: text(entry.detail),
          files: stringList(entry.files),
          doneWhen: text(entry.done_when),
        }))
        .filter((entry) => entry.id.length > 0 || entry.title.length > 0)
    : [];
  const criteria = Array.isArray(record.criteria)
    ? record.criteria
        .map((entry) => asRecord(entry))
        .filter((entry): entry is Record<string, unknown> => entry !== null)
        .map((entry) => {
          const checks = Array.isArray(entry.checks)
            ? entry.checks
                .map((raw) => asRecord(raw))
                .filter((raw): raw is Record<string, unknown> => raw !== null)
                .map((raw) => ({ type: text(raw.type), target: text(raw.target) }))
                .filter((raw) => raw.type.length > 0)
            : [];
          const checkTypes = stringList(entry.check_types);
          const checkType = text(entry.check_type) || checkTypes[0] || checks[0]?.type || '';
          const evidence = text(entry.evidence);
          const evidenceRequirements = stringList(entry.evidence_requirements);
          const kind = text(entry.kind) || checkType || text(entry.category) || 'correctness';
          return {
            id: text(entry.id),
            stepId: text(entry.step_id),
            kind,
            category:
              text(entry.category) ||
              (kind === 'regression' || kind === 'edge_case' || kind === 'end_to_end'
                ? kind
                : 'correctness'),
            required: entry.required === true,
            expected: text(entry.expected),
            checkType,
            checkTypes:
              checkTypes.length > 0
                ? checkTypes
                : checks.length > 0
                  ? Array.from(new Set(checks.map((c) => c.type)))
                  : checkType
                    ? [checkType]
                    : [],
            checks,
            evidence,
            evidenceRequirements:
              evidenceRequirements.length > 0 ? evidenceRequirements : evidence ? [evidence] : [],
          };
        })
        .filter((entry) => entry.id.length > 0 || entry.expected.length > 0)
    : [];
  const risks = Array.isArray(record.risks)
    ? record.risks
        .map((entry) => asRecord(entry))
        .filter((entry): entry is Record<string, unknown> => entry !== null)
        .map((entry) => ({ level: text(entry.level), note: text(entry.note) }))
        .filter((entry) => entry.note.length > 0)
    : [];
  const version =
    typeof record.version === 'number' && Number.isFinite(record.version)
      ? Math.trunc(record.version)
      : 0;
  return {
    version,
    goal,
    context: { files, notes: text(contextRecord?.notes) },
    steps,
    constraints: stringList(record.constraints),
    acceptance: stringList(record.acceptance),
    criteria,
    risks,
    questions: stringList(record.questions),
    frozen: record.frozen === true,
    objectiveHash: text(record.objective_hash),
  };
}

export function readBriefEvent(
  part: { type?: unknown; data?: unknown } | null | undefined,
): BriefEventData | null {
  if (!part || part.type !== 'data-brief') return null;
  const record = asRecord(part.data);
  if (!record) return null;
  const status = record.status;
  if (status !== 'ready' && status !== 'questions' && status !== 'review' && status !== 'raw_prompt') {
    return null;
  }
  const runId = text(record.run_id);
  if (!runId) return null;
  const brief = parseBrief(record.brief);
  return {
    runId,
    status,
    brief,
    evaluationAvailable: record.evaluation_available === true,
    message: text(record.message),
    frozen: record.frozen === true || brief?.frozen === true,
    objectiveHash: text(record.objective_hash) || brief?.objectiveHash || '',
  };
}

export function readFallbackEvent(
  part: { type?: unknown; data?: unknown } | null | undefined,
): FallbackEventData | null {
  if (!part || part.type !== 'data-fallback') return null;
  const record = asRecord(part.data);
  if (!record) return null;
  const runId = text(record.run_id);
  const reason = text(record.reason);
  const role = text(record.role) || 'executor';
  const source = asRecord(record.source);
  const destination = asRecord(record.destination);
  if (!runId || !reason || !source || !destination) return null;
  const step =
    typeof record.step === 'number' && Number.isFinite(record.step) && record.step > 0
      ? Math.floor(record.step)
      : 1;
  return {
    runId,
    step,
    role,
    source: { providerId: text(source.provider_id), modelId: text(source.model_id) },
    destination: {
      providerId: text(destination.provider_id),
      modelId: text(destination.model_id),
    },
    reason,
    skipped: record.skipped === true,
    message: text(record.message),
  };
}

export function readChangeSummary(
  part: { type?: unknown; data?: unknown } | null | undefined,
): ChangeSummaryData | null {
  if (!part || part.type !== 'data-report') return null;
  const record = asRecord(part.data);
  if (!record) return null;
  const runId = text(record.run_id);
  if (!runId) return null;
  return {
    runId,
    briefVersion:
      typeof record.brief_version === 'number' && Number.isFinite(record.brief_version)
        ? Math.trunc(record.brief_version)
        : null,
    status: text(record.status) || 'completed',
    summary: typeof record.summary === 'string' ? record.summary : '',
    changedFiles: stringList(record.changed_files),
  };
}

/**
 * Phase 9 MR-13: parse a `data-evaluation` stream part into the Go-derived
 * evaluation report. Malformed or unknown-verdict payloads are ignored.
 */
export function readEvaluationEvent(
  part: { type?: unknown; data?: unknown } | null | undefined,
) {
  if (!part || part.type !== 'data-evaluation') return null;
  const parsed = evaluationReportSchema.safeParse(part.data);
  return parsed.success ? parsed.data : null;
}

/**
 * Phase 9 MR-16: parse a persisted/live `data-review` final report. Reports
 * bind the verdict to the exact candidate diff/selection; malformed payloads
 * are ignored.
 */
export function readReviewEvent(
  part: { type?: unknown; data?: unknown } | null | undefined,
) {
  if (!part || part.type !== 'data-review') return null;
  const parsed = reviewReportSchema.safeParse(part.data);
  return parsed.success ? parsed.data : null;
}

/** Phase 9 MR-15: parse a `data-lesson` proposal event defensively. */
export function readLessonEvent(
  part: { type?: unknown; data?: unknown } | null | undefined,
) {
  if (!part || part.type !== 'data-lesson') return null;
  const parsed = lessonProposalSchema.safeParse(part.data);
  return parsed.success ? parsed.data : null;
}

/** Phase 9 MR-14: parse a `data-correction` progress event defensively. */
export function readCorrectionEvent(
  part: { type?: unknown; data?: unknown } | null | undefined,
) {
  if (!part || part.type !== 'data-correction') return null;
  const parsed = correctionEventSchema.safeParse(part.data);
  return parsed.success ? parsed.data : null;
}

export const BRIEF_STATUS_LABELS: Record<BriefStatus, string> = {
  ready: 'Ready',
  questions: 'Open questions',
  review: 'Awaiting review',
  raw_prompt: 'Raw prompt fallback',
};

export const FALLBACK_REASON_LABELS: Record<string, string> = {
  connection_error: 'connection error',
  timeout: 'timeout',
  rate_limited: 'rate limited',
  upstream_error: 'provider outage',
  provider_limit: 'provider limit',
  context_length: 'context limit',
  breaker_open: 'provider breaker open',
  incompatible_input: 'incompatible input',
  incompatible_context: 'context window mismatch',
};

export function formatFallbackReason(reason: string): string {
  return FALLBACK_REASON_LABELS[reason] ?? reason.replace(/_/g, ' ');
}

export function formatFallbackRole(role: string): string {
  return ROLE_LABELS[role as keyof typeof ROLE_LABELS] ?? role;
}

export function formatRoleStatus(status: string): string {
  switch (status) {
    case 'completed':
      return 'Completed';
    case 'failed':
      return 'Failed';
    case 'aborted':
      return 'Aborted';
    case 'max_steps':
      return 'Stopped at step limit';
    case 'budget_exceeded':
      return 'Stopped at token budget';
    case 'stopped':
      return 'Stopped';
    default:
      return status || 'Completed';
  }
}
