/**
 * VB-11 — resolving a `data-question` stream part / API DTO into shapes used
 * by QuestionCard (above the composer) and QuestionSummary (in the feed).
 */

export interface QuestionOptionData {
  label: string;
  description: string;
}

export interface QuestionItemData {
  id: string;
  header: string;
  question: string;
  options: QuestionOptionData[];
  multi_select: boolean;
}

export interface QuestionEventData {
  question_id: string;
  session_id?: string;
  run_id?: string;
  questions: QuestionItemData[];
}

export interface QuestionAnswerItem {
  id: string;
  selected: string[];
  other: string | null;
  delegated: boolean;
}

export interface AskUserResultData {
  answers: QuestionAnswerItem[];
  skipped: boolean;
}

export interface QuestionDto {
  id: string;
  session_id: string;
  run_id: string | null;
  tool_call_id: string;
  questions: QuestionItemData[];
  status: 'pending' | 'answered' | 'skipped' | 'expired';
  answer: AskUserResultData | null;
  created_at: string;
  answered_at: string | null;
}

export interface DecisionEntryDto {
  question_id: string;
  header: string;
  question: string;
  summary: string;
  status: string;
  skipped: boolean;
  delegated: boolean;
  answered_at: string;
}

/** Pull a validated QuestionEventData out of a `data-question` part, or null. */
export function readQuestionEvent(
  part: { type?: unknown; data?: unknown } | null | undefined,
): QuestionEventData | null {
  if (!part || part.type !== 'data-question') return null;
  const raw = part.data;
  if (typeof raw !== 'object' || raw === null) return null;
  const record = raw as Record<string, unknown>;
  const questionId = typeof record.question_id === 'string' ? record.question_id.trim() : '';
  if (!questionId || !Array.isArray(record.questions) || record.questions.length === 0) {
    return null;
  }
  const questions: QuestionItemData[] = [];
  for (const item of record.questions) {
    if (typeof item !== 'object' || item === null) return null;
    const q = item as Record<string, unknown>;
    if (
      typeof q.id !== 'string' ||
      typeof q.header !== 'string' ||
      typeof q.question !== 'string' ||
      !Array.isArray(q.options) ||
      q.options.length < 2
    ) {
      return null;
    }
    const options: QuestionOptionData[] = [];
    for (const opt of q.options) {
      if (typeof opt !== 'object' || opt === null) return null;
      const o = opt as Record<string, unknown>;
      if (typeof o.label !== 'string' || typeof o.description !== 'string') return null;
      options.push({ label: o.label, description: o.description });
    }
    questions.push({
      id: q.id,
      header: q.header,
      question: q.question,
      options,
      multi_select: Boolean(q.multi_select),
    });
  }
  return {
    question_id: questionId,
    ...(typeof record.session_id === 'string' ? { session_id: record.session_id } : {}),
    ...(typeof record.run_id === 'string' ? { run_id: record.run_id } : {}),
    questions,
  };
}

/** Label marked "(Recommended)" (case-insensitive), else the first option. */
export function recommendedOptionLabel(options: QuestionOptionData[]): string {
  const match = options.find((opt) => opt.label.toLowerCase().includes('(recommended)'));
  return match?.label ?? options[0]?.label ?? '';
}

/** Build a delegated answer payload picking the recommended option for every item. */
export function buildDelegatedAnswers(questions: QuestionItemData[]): QuestionAnswerItem[] {
  return questions.map((q) => ({
    id: q.id,
    selected: [recommendedOptionLabel(q.options)].filter(Boolean),
    other: null,
    delegated: true,
  }));
}

/** One-line human summary for a resolved QuestionDto. */
export function formatQuestionSummary(dto: QuestionDto): string {
  if (dto.status === 'skipped' || dto.answer?.skipped) return 'Skipped';
  if (dto.status === 'expired') return 'Expired (run stopped)';
  if (dto.status === 'pending') return 'Waiting for your answer';
  const ansById = new Map((dto.answer?.answers ?? []).map((a) => [a.id, a]));
  const parts = dto.questions.map((q) => {
    const a = ansById.get(q.id);
    if (!a) return `${q.header}: —`;
    const chosen = [...a.selected, ...(a.other ? [a.other] : [])].join(', ');
    if (a.delegated) return `${q.header}: ${chosen} (delegated)`;
    return `${q.header}: ${chosen}`;
  });
  return parts.length > 0 ? `You chose: ${parts.join(' · ')}` : 'Answered';
}
