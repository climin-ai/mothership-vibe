import { VibeWaveform } from '@/components/brand/VibeGlyph';
import type { AgentActivity } from '@/lib/agent-activity';
import { cn } from '@/lib/utils';

/**
 * Live agent activity row in the feed (DESIGN.md §5.7, §6.2): the Vibe
 * waveform paired with `Thinking…` / `Working…` / `Writing…` and the detail
 * line. Motion is CSS-only and paused under `prefers-reduced-motion: reduce`.
 */
export function AgentActivityIndicator({ activity }: { activity: AgentActivity }) {
  return (
    <div
      role="status"
      aria-live="polite"
      data-agent-activity={activity.phase}
      className="flex w-full min-w-0 items-center gap-3 rounded-lg border border-border bg-card px-3.5 py-2.5"
    >
      <VibeWaveform />
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
          <span className={cn('text-ui font-medium text-primary-text')}>{activity.label}</span>
          <span className="min-w-0 truncate font-mono text-micro text-muted-foreground">
            {activity.detail}
          </span>
        </div>
      </div>
    </div>
  );
}
