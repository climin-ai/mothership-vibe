import { AnimatedBadge } from '@/components/motion/animated-badge';
import { Button } from '@/components/ui/button';
import { cn } from '@/lib/utils';
import {
  BRIEF_STATUS_LABELS,
  type BriefEventData,
} from '@/lib/role-events';

/**
 * Phase 9 MR-3/MR-5 — the validated planning Brief card. Shows the goal,
 * steps, criteria, risks, open questions and review/raw-prompt states.
 */
const CATEGORY_LABELS: Record<string, string> = {
  correctness: 'Correctness',
  edge_case: 'Edge case',
  edge_cases: 'Edge case',
  regression: 'Regression',
  end_to_end: 'End-to-end',
  e2e: 'End-to-end',
};

function categoryLabel(value: string): string {
  return CATEGORY_LABELS[value] ?? value;
}

export function BriefCard({
  event,
  canApprove = false,
  onApprove,
  disabled = false,
}: {
  event: BriefEventData;
  canApprove?: boolean;
  onApprove?: () => void;
  disabled?: boolean;
}) {
  const brief = event.brief;
  const statusTone =
    event.status === 'ready'
      ? 'success'
      : event.status === 'raw_prompt'
        ? 'danger'
        : 'warning';
  return (
    <section
      data-brief-card={event.status}
      aria-label="Planning Brief"
      className={cn(
        'rounded-lg border bg-sidebar px-3.5 py-3 text-ui',
        event.status === 'raw_prompt'
          ? 'border-warning-border'
          : 'border-border',
      )}
    >
      <div className="flex flex-wrap items-center gap-2">
        <span className="label-micro text-muted-foreground">Planning Brief</span>
        <AnimatedBadge status="neutral" size="sm" showIcon={false}>
          Orchestrator
        </AnimatedBadge>
        {brief && brief.version > 0 ? (
          <AnimatedBadge status="info" size="sm" showIcon={false}>
            v{brief.version}
          </AnimatedBadge>
        ) : null}
        <AnimatedBadge status={statusTone} size="sm" showIcon={false}>
          {BRIEF_STATUS_LABELS[event.status]}
        </AnimatedBadge>
        {event.frozen ? (
          <AnimatedBadge status="info" size="sm" showIcon={false}>
            <span data-brief-frozen="true">Frozen</span>
          </AnimatedBadge>
        ) : null}
        <span className="ms-auto text-micro text-muted-foreground">
          {event.evaluationAvailable ? 'Evaluation available' : 'Evaluation unavailable'}
        </span>
      </div>

      {event.status === 'raw_prompt' || !brief ? (
        <div className="mt-2 flex flex-col gap-1.5">
          <p className="text-ui text-warning-text">
            {event.message ||
              'The planner could not produce a valid Brief; the original request is used directly.'}
          </p>
          <p className="text-micro text-muted-foreground">
            The raw prompt runs in the single Executor loop. Evaluation is unavailable for this turn.
          </p>
        </div>
      ) : (
        <div className="mt-2 flex flex-col gap-2.5">
          <p className="text-body font-medium text-foreground">{brief.goal}</p>
          {brief.context.notes ? (
            <p className="text-micro text-muted-foreground">{brief.context.notes}</p>
          ) : null}

          {brief.context.files.length > 0 ? (
            <div>
              <p className="label-micro text-muted-foreground">Context files</p>
              <ul className="mt-1 flex flex-col gap-0.5 text-micro text-muted-foreground">
                {brief.context.files.map((file) => (
                  <li key={file.path} className="min-w-0 [overflow-wrap:anywhere]">
                    <span className="font-mono text-code text-foreground">{file.path}</span>
                    {file.why ? ` — ${file.why}` : ''}
                  </li>
                ))}
              </ul>
            </div>
          ) : null}

          {brief.steps.length > 0 ? (
            <div>
              <p className="label-micro text-muted-foreground">Steps</p>
              <ol className="mt-1 flex flex-col gap-1.5">
                {brief.steps.map((step, index) => (
                  <li key={step.id} className="rounded-md border border-border bg-card px-2.5 py-1.5">
                    <p className="text-ui text-foreground">
                      {index + 1}. {step.title}{' '}
                      <span className="font-mono text-micro text-muted-foreground">{step.id}</span>
                    </p>
                    {step.detail ? (
                      <p className="mt-0.5 text-micro text-muted-foreground">{step.detail}</p>
                    ) : null}
                    {step.doneWhen ? (
                      <p className="mt-0.5 text-micro text-muted-foreground">
                        Done when: {step.doneWhen}
                      </p>
                    ) : null}
                    {step.files.length > 0 ? (
                      <p className="mt-0.5 font-mono text-micro text-muted-foreground [overflow-wrap:anywhere]">
                        {step.files.join(' · ')}
                      </p>
                    ) : null}
                  </li>
                ))}
              </ol>
            </div>
          ) : null}

          {brief.criteria.length > 0 ? (
            <div>
              <p className="label-micro text-muted-foreground">Criteria</p>
              <ul className="mt-1 flex flex-col gap-1 text-micro text-muted-foreground">
                {brief.criteria.map((criterion) => (
                  <li
                    key={criterion.id}
                    data-criterion-category={criterion.category}
                    data-criterion-required={criterion.required ? 'true' : 'false'}
                    className="flex flex-wrap items-baseline gap-1.5"
                  >
                    <span className="font-mono text-code text-foreground">{criterion.id}</span>
                    <span className="rounded-full border border-border bg-muted px-2 py-0.5 text-micro text-muted-foreground">
                      {categoryLabel(criterion.category || criterion.kind)}
                    </span>
                    {criterion.checkTypes.map((checkType) => (
                      <span
                        key={`${criterion.id}-check-${checkType}`}
                        data-criterion-check-type={checkType}
                        className="rounded-full border border-border bg-card px-2 py-0.5 font-mono text-micro text-muted-foreground"
                      >
                        {checkType}
                      </span>
                    ))}
                    {criterion.required ? (
                      <span className="text-warning-text">required</span>
                    ) : (
                      <span className="text-muted-foreground">optional</span>
                    )}
                    <span>{criterion.expected}</span>
                    {criterion.checks.length > 0 ? (
                      <span
                        data-criterion-checks
                        className="font-mono text-micro text-muted-foreground"
                      >
                        Checks: {criterion.checks.map((check) => check.target ? `${check.type} (${check.target})` : check.type).join(' · ')}
                      </span>
                    ) : null}
                    {criterion.evidenceRequirements.length > 0 ? (
                      <span className="text-muted-foreground">
                        Evidence: {criterion.evidenceRequirements.join('; ')}
                      </span>
                    ) : criterion.evidence ? (
                      <span className="text-muted-foreground">Evidence: {criterion.evidence}</span>
                    ) : null}
                  </li>
                ))}
              </ul>
            </div>
          ) : null}

          {brief.constraints.length > 0 || brief.acceptance.length > 0 ? (
            <div className="grid gap-2 sm:grid-cols-2">
              {brief.constraints.length > 0 ? (
                <div>
                  <p className="label-micro text-muted-foreground">Constraints</p>
                  <ul className="mt-1 list-disc ps-4 text-micro text-muted-foreground">
                    {brief.constraints.map((item) => (
                      <li key={item}>{item}</li>
                    ))}
                  </ul>
                </div>
              ) : null}
              {brief.acceptance.length > 0 ? (
                <div>
                  <p className="label-micro text-muted-foreground">Acceptance</p>
                  <ul className="mt-1 list-disc ps-4 text-micro text-muted-foreground">
                    {brief.acceptance.map((item) => (
                      <li key={item}>{item}</li>
                    ))}
                  </ul>
                </div>
              ) : null}
            </div>
          ) : null}

          {brief.risks.length > 0 ? (
            <div>
              <p className="label-micro text-muted-foreground">Risks</p>
              <ul className="mt-1 flex flex-col gap-0.5 text-micro text-muted-foreground">
                {brief.risks.map((risk) => (
                  <li key={`${risk.level}:${risk.note}`}>
                    <span className="font-mono text-code text-warning-text">{risk.level}</span>{' '}
                    {risk.note}
                  </li>
                ))}
              </ul>
            </div>
          ) : null}

          {brief.questions.length > 0 ? (
            <div
              data-brief-questions
              className="rounded-md border border-warning-border bg-warning-bg px-3 py-2 text-warning-text"
            >
              <p className="label-micro">Open questions</p>
              <ul className="mt-1 list-disc ps-4 text-ui">
                {brief.questions.map((question) => (
                  <li key={question}>{question}</li>
                ))}
              </ul>
              <p className="mt-1 text-micro opacity-90">
                Answer in the composer; the Orchestrator will re-plan with your answer.
              </p>
            </div>
          ) : null}

          {event.status === 'review' ? (
            <div
              data-brief-review
              className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-warning-border bg-warning-bg px-3 py-2 text-warning-text"
            >
              <span className="text-ui">
                {event.message || 'Review the Brief before execution.'}
              </span>
              {canApprove && onApprove ? (
                <Button
                  type="button"
                  size="sm"
                  data-approve-brief
                  disabled={disabled}
                  onClick={onApprove}
                >
                  Approve Brief and continue
                </Button>
              ) : null}
            </div>
          ) : null}
        </div>
      )}
    </section>
  );
}
