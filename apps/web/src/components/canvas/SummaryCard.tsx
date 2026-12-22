import { Check, Eye, Wrench } from '@neaticons/react';
import { Tooltip } from '@/components/motion/tooltip';
import { glossaryTerm } from '@/lib/glossary';
import { cn } from '@/lib/utils';

/** VB-1: a jargon word with its plain-language tooltip (glossary.ts). */
export function GlossaryTerm({ term, className }: { term: string; className?: string }) {
  const explanation = glossaryTerm(term);
  if (!explanation) return <span className={className}>{term}</span>;
  return (
    <Tooltip content={explanation} side="top">
      <span
        tabIndex={0}
        className={cn(
          'cursor-help border-b border-dashed border-border-strong focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
          className,
        )}
      >
        {term}
      </span>
    </Tooltip>
  );
}

export interface VibeSummaryData {
  changed?: string;
  why?: string;
  check?: string;
}

const SUMMARY_ROWS: Array<{
  key: 'changed' | 'why' | 'check';
  label: string;
  icon: typeof Check;
}> = [
  { key: 'changed', label: 'What I did', icon: Wrench },
  { key: 'why', label: 'Why it matters', icon: Check },
  { key: 'check', label: 'What to check', icon: Eye },
];

/**
 * VB-1: the "What I did" card after each Vibe turn — what changed, why, and
 * what to check, in plain words (the Go side lifts it from the model's
 * summary block; a turn without one simply shows its normal message).
 */
export function SummaryCard({ summary, className }: { summary: VibeSummaryData; className?: string }) {
  const filled = SUMMARY_ROWS.filter((row) => {
    const value = summary[row.key];
    return typeof value === 'string' && value.trim().length > 0;
  });
  if (filled.length === 0) return null;

  return (
    <div
      data-summary-card
      aria-label="What I did"
      className={cn('rounded-lg border border-border bg-card p-3', className)}
    >
      <p className="label-micro">What I did</p>
      <dl className="mt-2 space-y-1.5">
        {filled.map((row) => (
          <div key={row.key} className="flex items-start gap-2 text-body text-foreground">
            <row.icon aria-hidden="true" className="mt-0.5 size-3.5 shrink-0 text-primary-text" />
            <dt className="sr-only">{row.label}</dt>
            <dd className="min-w-0 flex-1">
              <span className="font-medium">{row.label}</span>
              <span className="text-muted-foreground"> — {summary[row.key]}</span>
            </dd>
          </div>
        ))}
      </dl>
    </div>
  );
}
