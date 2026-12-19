import type { AgentActivity } from '@/lib/agent-activity';
import { cn } from '@/lib/utils';

/**
 * G8 — live animated model activity indicator.
 *
 * A compact solid strip with an inline orbital SVG and a synchronized 3-bar
 * telemetry pulse. Motion comes from pure CSS keyframes in `index.css` and is
 * paused under `prefers-reduced-motion: reduce`. Thinking/working use the
 * royal accent; writing uses the cherry accent.
 */
export function AgentActivityIndicator({ activity }: { activity: AgentActivity }) {
  const writing = activity.phase === 'writing';
  const accentText = writing ? 'text-primary-text' : 'text-primary-text';
  const accentBar = writing ? 'bg-primary' : 'bg-primary-text';

  return (
    <div
      role="status"
      aria-live="polite"
      data-agent-activity={activity.phase}
      className="flex w-full min-w-0 items-center gap-3 rounded-lg border border-border bg-card px-3.5 py-2.5"
    >
      <div
        aria-hidden="true"
        className={cn('flex h-8 w-8 shrink-0 items-center justify-center', accentText)}
      >
        <svg
          viewBox="0 0 32 32"
          fill="none"
          className="agent-activity-orbit h-8 w-8"
          aria-hidden="true"
        >
          <circle
            cx="16"
            cy="16"
            r="12"
            stroke="currentColor"
            strokeWidth="1.25"
            className="text-border"
          />
          <circle
            cx="16"
            cy="16"
            r="12"
            stroke="currentColor"
            strokeWidth="1.5"
            strokeLinecap="round"
            strokeDasharray="18 58"
          />
          <circle cx="16" cy="16" r="2.25" fill="currentColor" className="agent-activity-beacon" />
        </svg>
      </div>

      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
          <span className={cn('text-ui font-medium', accentText)}>{activity.label}</span>
          <span className="min-w-0 truncate font-mono text-micro text-muted-foreground">
            {activity.detail}
          </span>
        </div>
        <div aria-hidden="true" className="mt-1.5 flex h-2 items-end gap-1">
          {[0, 1, 2].map((bar) => (
            <span
              key={bar}
              className={cn('agent-activity-bar w-1 rounded-full', accentBar)}
              style={{ animationDelay: `${bar * 140}ms` }}
            />
          ))}
        </div>
      </div>
    </div>
  );
}
