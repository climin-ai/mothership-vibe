import { useState } from 'react';
import { Check, Edit, HelpCircle, Close } from '@neaticons/react';
import { Button } from '@/components/ui/button';
import { cn } from '@/lib/utils';
import type { PlanDto, PlanRisk, PlanStepDto } from '@mothership/shared';

/** VB-2: the semantic pair per plan-step risk. */
const RISK_CLASS: Record<PlanRisk, string> = {
  low: 'border-success-border bg-success-bg text-success-text',
  medium: 'border-warning-border bg-warning-bg text-warning-text',
  high: 'border-error-border bg-error-bg text-error-text',
};

const RISK_LABEL: Record<PlanRisk, string> = {
  low: 'Low risk',
  medium: 'Medium risk',
  high: 'High risk',
};

export interface PlanCardProps {
  plan: PlanDto;
  /** The session is streaming — actions disabled meanwhile. */
  streaming?: boolean;
  busy?: boolean;
  onApprove: () => void;
  onReject: () => void;
  /** "Ask a question" — prefills the composer with the question. */
  onAsk: (question: string) => void;
  /** "Edit plan" save — the edited steps become a new proposed version. */
  onSaveEdit: (steps: PlanStepDto[]) => void;
  /** Step checkbox on an approved plan. */
  onToggleStep?: (stepId: string, done: boolean) => void;
  className?: string;
}

/**
 * VB-2: the plan card — goal, steps with checkboxes and risk badges, and the
 * four actions (Approve and build / Edit plan / Ask a question / Reject).
 * No code changes happen before Approve: plan mode is read-only in Go.
 */
export function PlanCard({
  plan,
  streaming = false,
  busy = false,
  onApprove,
  onReject,
  onAsk,
  onSaveEdit,
  onToggleStep,
  className,
}: PlanCardProps) {
  const editable = plan.status === 'proposed';
  const done = new Set(plan.done_steps);
  // VB-2: "Edit plan" — inline step-title editing; saving proposes the
  // edited steps as a new version (the proposal history stays intact).
  const [editing, setEditing] = useState(false);
  const [editedTitles, setEditedTitles] = useState<Record<string, string>>({});

  return (
    <div
      data-plan-card
      data-status={plan.status}
      aria-label={`Plan: ${plan.goal}`}
      className={cn('rounded-lg border border-primary-border bg-card p-3', className)}
    >
      <div className="flex items-center justify-between gap-2">
        <p className="label-micro">
          Plan <span className="font-mono text-micro text-muted-foreground">v{plan.version}</span>
        </p>
        {plan.status !== 'proposed' ? (
          <span className="rounded-full border border-border bg-muted px-2 py-0.5 text-micro text-muted-foreground">
            {plan.status === 'approved' ? 'Approved' : 'Rejected'}
          </span>
        ) : null}
      </div>

      <p className="mt-1.5 text-ui font-medium text-foreground">{plan.goal}</p>

      <ol className="mt-2 space-y-1">
        {plan.steps.map((step) => (
          <li
            key={step.id}
            className={cn('rounded-md border border-border bg-background px-2.5 py-1.5', done.has(step.id) && 'opacity-70')}
          >
            <div className="flex items-start gap-2">
              {plan.status === 'approved' && onToggleStep ? (
                <input
                  type="checkbox"
                  aria-label={`Step ${step.title} done`}
                  checked={done.has(step.id)}
                  onChange={(event) => onToggleStep(step.id, event.target.checked)}
                  disabled={busy || streaming}
                  className="mt-0.5 h-3.5 w-3.5 accent-[var(--primary)]"
                />
              ) : (
                <span
                  aria-hidden="true"
                  className={cn(
                    'mt-0.5 grid size-4 shrink-0 place-items-center rounded-full border text-[9px] font-medium',
                    done.has(step.id)
                      ? 'border-success-border bg-success-bg text-success-text'
                      : 'border-primary-border bg-primary-surface text-primary-text',
                  )}
                >
                  {done.has(step.id) ? <Check className="size-2.5" /> : step.id.replace(/^\D*/, '')}
                </span>
              )}
              <span className="min-w-0 flex-1">
                {editing && editable ? (
                  <input
                    value={editedTitles[step.id] ?? step.title}
                    onChange={(event) =>
                      setEditedTitles((current) => ({ ...current, [step.id]: event.target.value }))
                    }
                    aria-label={`Step ${step.id} title`}
                    className="w-full rounded border border-border bg-background px-1.5 py-0.5 text-ui text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                  />
                ) : (
                  <span
                    className={cn(
                      'block text-ui text-foreground',
                      done.has(step.id) && 'line-through decoration-muted-foreground',
                    )}
                  >
                    {step.title}
                  </span>
                )}
                {step.detail ? (
                  <span className="block text-micro text-muted-foreground">{step.detail}</span>
                ) : null}
                {step.files && step.files.length > 0 ? (
                  <span className="mt-0.5 flex flex-wrap gap-1">
                    {step.files.map((file) => (
                      <span
                        key={file}
                        className="rounded border border-border bg-muted px-1.5 py-px font-mono text-[10px] text-muted-foreground"
                      >
                        {file}
                      </span>
                    ))}
                  </span>
                ) : null}
              </span>
              {step.risk ? (
                <span
                  className={cn('shrink-0 whitespace-nowrap rounded-full border px-2 py-0.5 text-micro', RISK_CLASS[step.risk])}
                >
                  {RISK_LABEL[step.risk]}
                </span>
              ) : null}
            </div>
          </li>
        ))}
      </ol>

      {plan.assumptions && plan.assumptions.length > 0 ? (
        <p className="mt-2 text-micro text-muted-foreground">
          Assumptions: {plan.assumptions.join(' · ')}
        </p>
      ) : null}
      {plan.questions && plan.questions.length > 0 ? (
        <div className="mt-2 space-y-1">
          {plan.questions.map((question) => (
            <button
              key={question}
              type="button"
              className="flex w-full items-center gap-1.5 rounded-md border border-border bg-background px-2 py-1 text-start text-micro text-foreground transition-colors duration-150 hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
              onClick={() => onAsk(question)}
            >
              <HelpCircle aria-hidden="true" className="size-3 shrink-0 text-warning-text" />
              <span className="min-w-0 flex-1">{question}</span>
            </button>
          ))}
        </div>
      ) : null}

      {editable ? (
        <div className="mt-3 flex flex-wrap items-center gap-2">
          <Button type="button" size="sm" disabled={busy || streaming} onClick={onApprove}>
            <Check aria-hidden="true" className="size-4" />
            <span>Approve and build</span>
          </Button>
          {editing ? (
            <>
              <Button
                type="button"
                size="sm"
                disabled={busy || streaming}
                onClick={() => {
                  onSaveEdit(
                    plan.steps.map((step) => ({
                      ...step,
                      title: editedTitles[step.id]?.trim() || step.title,
                    })),
                  );
                  setEditing(false);
                  setEditedTitles({});
                }}
              >
                <Check aria-hidden="true" className="size-4" />
                <span>Save plan</span>
              </Button>
              <Button type="button" variant="outline" size="sm" disabled={busy || streaming} onClick={() => setEditing(false)}>
                <Close aria-hidden="true" className="size-4" />
                <span>Cancel editing</span>
              </Button>
            </>
          ) : (
            <Button type="button" variant="outline" size="sm" disabled={busy || streaming} onClick={() => setEditing(true)}>
              <Edit aria-hidden="true" className="size-4" />
              <span>Edit plan</span>
            </Button>
          )}
          <Button type="button" variant="outline" size="sm" disabled={busy || streaming} onClick={() => onAsk('I have a question about this plan.')}>
            <HelpCircle aria-hidden="true" className="size-4" />
            <span>Ask a question</span>
          </Button>
          <Button type="button" variant="outline" size="sm" disabled={busy || streaming} onClick={onReject}>
            <Close aria-hidden="true" className="size-4" />
            <span>Reject</span>
          </Button>
        </div>
      ) : null}
    </div>
  );
}
