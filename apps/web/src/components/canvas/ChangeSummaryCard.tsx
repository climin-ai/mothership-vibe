import { AnimatedBadge } from '@/components/motion/animated-badge';
import { formatRoleStatus, type ChangeSummaryData } from '@/lib/role-events';

/** Phase 9 MR-4/MR-5 — persisted Executor change summary card. */
export function ChangeSummaryCard({ summary }: { summary: ChangeSummaryData }) {
  const completed = summary.status === 'completed';
  return (
    <section
      data-report-card={summary.status}
      aria-label="Change summary"
      className="rounded-lg border border-border bg-sidebar px-3.5 py-3 text-ui"
    >
      <div className="flex flex-wrap items-center gap-2">
        <span className="label-micro text-muted-foreground">Change summary</span>
        <AnimatedBadge status="neutral" size="sm" showIcon={false}>
          Executor
        </AnimatedBadge>
        {summary.briefVersion ? (
          <AnimatedBadge status="info" size="sm" showIcon={false}>
            Brief v{summary.briefVersion}
          </AnimatedBadge>
        ) : null}
        <AnimatedBadge status={completed ? 'success' : 'warning'} size="sm" showIcon={false}>
          {formatRoleStatus(summary.status)}
        </AnimatedBadge>
      </div>
      {summary.summary ? (
        <p className="mt-2 whitespace-pre-wrap text-body text-foreground [overflow-wrap:anywhere]">
          {summary.summary}
        </p>
      ) : (
        <p className="mt-2 text-micro text-muted-foreground">
          The Executor returned no text summary for this turn.
        </p>
      )}
      {summary.changedFiles.length > 0 ? (
        <div className="mt-2">
          <p className="label-micro text-muted-foreground">Changed files</p>
          <ul className="mt-1 flex flex-col gap-0.5 font-mono text-code text-foreground">
            {summary.changedFiles.map((path) => (
              <li key={path} className="[overflow-wrap:anywhere]">
                {path}
              </li>
            ))}
          </ul>
        </div>
      ) : null}
    </section>
  );
}
