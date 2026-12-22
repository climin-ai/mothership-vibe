import { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react';
import { ChevronLeft, ChevronRight, Close, Sparkles } from '@neaticons/react';
import { Button } from '@/components/ui/button';
import { AnimatedBadge } from '@/components/motion/animated-badge';
import { Alert, AlertDescription } from '@/components/motion/alert';
import { cn } from '@/lib/utils';
import {
  buildDelegatedAnswers,
  formatQuestionSummary,
  type QuestionAnswerItem,
  type QuestionDto,
  type QuestionEventData,
  type QuestionItemData,
} from '@/lib/question-cards';

interface DraftAnswer {
  selected: string[];
  other: string;
}

export interface QuestionCardProps {
  question: QuestionEventData;
  busy?: boolean;
  error?: string | null;
  onSubmit: (answers: QuestionAnswerItem[]) => void;
  onSkip: () => void;
}

/**
 * VB-11 — Multiple-choice question card docked above the composer.
 *
 * Keyboard:
 * - `1`–`4` selects option 1–4 for the current question
 * - `Enter` advances to the next step / submits when ready
 * - `Escape` collapses to a compact "Question waiting" pill (run stays paused)
 */
export function QuestionCard({
  question,
  busy = false,
  error = null,
  onSubmit,
  onSkip,
}: QuestionCardProps) {
  const [collapsed, setCollapsed] = useState(false);
  const [step, setStep] = useState(0);
  const [drafts, setDrafts] = useState<Record<string, DraftAnswer>>({});
  const [showOther, setShowOther] = useState<Record<string, boolean>>({});
  const otherInputRef = useRef<HTMLInputElement>(null);
  const cardRef = useRef<HTMLElement>(null);
  const headingId = useId();
  const count = question.questions.length;
  const isReview = count > 1 && step >= count;
  const current: QuestionItemData | undefined = isReview ? undefined : question.questions[step];

  // Reset state whenever a new question arrives.
  useEffect(() => {
    setCollapsed(false);
    setStep(0);
    setDrafts({});
    setShowOther({});
    cardRef.current?.focus({ preventScroll: true });
  }, [question.question_id]);

  const draftFor = useCallback(
    (id: string): DraftAnswer => drafts[id] ?? { selected: [], other: '' },
    [drafts],
  );

  const isQuestionAnswered = useCallback(
    (item: QuestionItemData): boolean => {
      const d = draftFor(item.id);
      return d.selected.length > 0 || d.other.trim().length > 0;
    },
    [draftFor],
  );

  const allAnswered = useMemo(
    () => question.questions.every((item) => isQuestionAnswered(item)),
    [question.questions, isQuestionAnswered],
  );

  const toggleOption = useCallback(
    (item: QuestionItemData, label: string) => {
      setDrafts((prev) => {
        const cur = prev[item.id] ?? { selected: [], other: '' };
        if (item.multi_select) {
          const exists = cur.selected.includes(label);
          return {
            ...prev,
            [item.id]: {
              ...cur,
              selected: exists
                ? cur.selected.filter((entry) => entry !== label)
                : [...cur.selected, label],
            },
          };
        }
        return {
          ...prev,
          [item.id]: { selected: [label], other: cur.other },
        };
      });
    },
    [],
  );

  const handleSubmitAll = useCallback(() => {
    if (busy || !allAnswered) return;
    const answers: QuestionAnswerItem[] = question.questions.map((item) => {
      const d = draftFor(item.id);
      const otherTrimmed = d.other.trim();
      return {
        id: item.id,
        selected: d.selected,
        other: otherTrimmed.length > 0 ? otherTrimmed : null,
        delegated: false,
      };
    });
    onSubmit(answers);
  }, [allAnswered, busy, draftFor, onSubmit, question.questions]);

  const handleDecideForMe = useCallback(() => {
    if (busy) return;
    onSubmit(buildDelegatedAnswers(question.questions));
  }, [busy, onSubmit, question.questions]);

  // Keyboard shortcuts when card is expanded and focus isn't inside the text box.
  useEffect(() => {
    if (collapsed) return;
    function onKeyDown(event: KeyboardEvent): void {
      if (event.metaKey || event.ctrlKey || event.altKey) return;
      const target = event.target as HTMLElement | null;
      const inCard = Boolean(target && cardRef.current?.contains(target));
      const inTextInput =
        target?.tagName === 'INPUT' ||
        target?.tagName === 'TEXTAREA' ||
        Boolean(target?.isContentEditable);

      if (event.key === 'Escape' && inCard) {
        event.preventDefault();
        event.stopPropagation();
        setCollapsed(true);
        return;
      }
      if (!inCard || inTextInput || busy) return;
      if (current && /^[1-4]$/.test(event.key)) {
        const idx = Number(event.key) - 1;
        const opt = current.options[idx];
        if (opt) {
          event.preventDefault();
          toggleOption(current, opt.label);
        }
        return;
      }
      if (event.key === 'Enter') {
        if (isReview) {
          event.preventDefault();
          handleSubmitAll();
        } else if (current && isQuestionAnswered(current)) {
          event.preventDefault();
          if (count === 1) handleSubmitAll();
          else setStep((s) => Math.min(count, s + 1));
        }
      }
    }
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [
    busy,
    collapsed,
    count,
    current,
    handleSubmitAll,
    isQuestionAnswered,
    isReview,
    toggleOption,
  ]);

  if (collapsed) {
    return (
      <div className="flex items-center justify-center py-1" data-question-collapsed>
        <Button
          type="button"
          variant="outline"
          size="sm"
          onClick={() => setCollapsed(false)}
          className="rounded-full border-primary-border bg-primary-surface text-primary-text hover:bg-muted"
        >
          <Sparkles aria-hidden="true" className="h-3.5 w-3.5" />
          <span>Question waiting ({count})</span>
        </Button>
      </div>
    );
  }

  return (
    <section
      ref={cardRef}
      tabIndex={-1}
      data-question-card
      aria-labelledby={headingId}
      className="flex flex-col gap-3 rounded-xl border border-primary-border bg-card p-4 shadow-highlight outline-none focus-visible:ring-2 focus-visible:ring-ring"
    >
      <span className="sr-only" role="status" aria-live="polite">
        New question waiting for your answer: {current?.question ?? 'Review your answers'}
      </span>

      <header className="flex items-start justify-between gap-2">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <AnimatedBadge status="info" size="sm" showIcon={false}>
            {isReview ? 'Review' : (current?.header ?? 'Question')}
          </AnimatedBadge>
          {count > 1 ? (
            <span className="font-mono text-micro tabular-nums text-muted-foreground">
              {isReview ? `${count} / ${count}` : `${step + 1} / ${count}`}
            </span>
          ) : null}
          <h3 id={headingId} className="text-ui font-medium text-foreground">
            {isReview ? 'Review your answers' : current?.question}
          </h3>
        </div>
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          aria-label="Collapse question"
          title="Collapse (Esc)"
          onClick={() => setCollapsed(true)}
        >
          <Close aria-hidden="true" className="h-3.5 w-3.5" />
        </Button>
      </header>

      {isReview ? (
        <ul className="space-y-1.5 rounded-lg border border-border bg-background p-2.5 text-ui">
          {question.questions.map((item) => {
            const d = draftFor(item.id);
            const summary = [...d.selected, ...(d.other.trim() ? [d.other.trim()] : [])].join(', ');
            return (
              <li key={item.id} className="flex items-baseline justify-between gap-3">
                <span className="font-medium text-foreground">{item.header}</span>
                <span className="min-w-0 truncate text-muted-foreground">{summary || '—'}</span>
              </li>
            );
          })}
        </ul>
      ) : current ? (
        <div className="flex flex-col gap-2">
          <div
            role={current.multi_select ? 'group' : 'radiogroup'}
            aria-label={current.question}
            className="grid gap-1.5"
          >
            {current.options.map((opt, index) => {
              const selected = draftFor(current.id).selected.includes(opt.label);
              return (
                <button
                  key={opt.label}
                  type="button"
                  role={current.multi_select ? 'checkbox' : 'radio'}
                  aria-checked={selected}
                  disabled={busy}
                  onClick={() => toggleOption(current, opt.label)}
                  className={cn(
                    'flex items-start gap-2.5 rounded-lg border px-3 py-2 text-start transition-colors duration-150',
                    'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:opacity-60',
                    selected
                      ? 'border-primary-border bg-primary-surface text-foreground'
                      : 'border-border bg-background text-foreground hover:border-border-strong hover:bg-muted',
                  )}
                >
                  <kbd
                    aria-hidden="true"
                    className={cn(
                      'mt-0.5 inline-flex h-5 w-5 shrink-0 items-center justify-center rounded border font-mono text-micro',
                      selected
                        ? 'border-primary-border bg-background text-primary-text'
                        : 'border-border bg-muted text-muted-foreground',
                    )}
                  >
                    {index + 1}
                  </kbd>
                  <span className="min-w-0 flex-1">
                    <span className="block text-ui font-medium">{opt.label}</span>
                    <span className="block text-micro text-muted-foreground">{opt.description}</span>
                  </span>
                </button>
              );
            })}
          </div>

          {showOther[current.id] ? (
            <div className="flex items-center gap-2">
              <input
                ref={otherInputRef}
                type="text"
                value={draftFor(current.id).other}
                disabled={busy}
                maxLength={2000}
                placeholder="Type your own answer…"
                aria-label={`Custom answer for ${current.header}`}
                onChange={(event) => {
                  const val = event.target.value;
                  setDrafts((prev) => ({
                    ...prev,
                    [current.id]: { ...draftFor(current.id), other: val },
                  }));
                }}
                className="min-w-0 flex-1 rounded-md border border-border-strong bg-background px-2.5 py-1.5 text-ui text-foreground placeholder:text-muted-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
              />
            </div>
          ) : (
            <div>
              <button
                type="button"
                disabled={busy}
                onClick={() => {
                  setShowOther((prev) => ({ ...prev, [current.id]: true }));
                  window.requestAnimationFrame(() => otherInputRef.current?.focus());
                }}
                className="rounded px-1.5 py-0.5 text-micro text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
              >
                Other…
              </button>
            </div>
          )}
        </div>
      ) : null}

      {error ? (
        <Alert variant="destructive" role="alert" className="rounded-lg px-3 py-2 text-micro">
          <AlertDescription className="text-current">{error}</AlertDescription>
        </Alert>
      ) : null}

      <footer className="flex flex-wrap items-center justify-between gap-2 border-t border-border pt-2.5">
        <div className="flex flex-wrap items-center gap-1.5">
          <Button
            type="button"
            variant="ghost"
            size="sm"
            disabled={busy}
            onClick={handleDecideForMe}
          >
            Decide for me
          </Button>
          <Button type="button" variant="ghost" size="sm" disabled={busy} onClick={onSkip}>
            Skip
          </Button>
        </div>

        <div className="flex items-center gap-1.5">
          {count > 1 && step > 0 ? (
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={busy}
              onClick={() => setStep((s) => Math.max(0, s - 1))}
            >
              <ChevronLeft aria-hidden="true" className="h-3.5 w-3.5" />
              <span>Back</span>
            </Button>
          ) : null}
          {!isReview && count > 1 ? (
            <Button
              type="button"
              size="sm"
              disabled={busy || !current || !isQuestionAnswered(current)}
              onClick={() => setStep((s) => Math.min(count, s + 1))}
            >
              <span>{step === count - 1 ? 'Review' : 'Next'}</span>
              <ChevronRight aria-hidden="true" className="h-3.5 w-3.5" />
            </Button>
          ) : (
            <Button
              type="button"
              size="sm"
              disabled={busy || !allAnswered}
              onClick={handleSubmitAll}
            >
              {busy ? 'Sending…' : 'Submit'}
            </Button>
          )}
        </div>
      </footer>
    </section>
  );
}

/** Compact transcript line shown in AgentFeed after a question resolves. */
export function QuestionSummary({ question }: { question: QuestionDto | QuestionEventData }) {
  const isDto = 'status' in question;
  const text = isDto
    ? formatQuestionSummary(question)
    : `Asked: ${question.questions.map((q) => q.header).join(', ')}`;
  return (
    <div
      data-question-summary
      className="flex flex-wrap items-center gap-2 rounded-lg border border-border bg-card px-3 py-1.5 text-micro text-muted-foreground"
    >
      <Sparkles aria-hidden="true" className="h-3 w-3 shrink-0 text-primary-text" />
      <span className="truncate">{text}</span>
    </div>
  );
}
