import { VibeWaveform } from '@/components/brand/VibeGlyph';
import type { AgentActivity } from '@/lib/agent-activity';
import { cn } from '@/lib/utils';

/**
 * Activity strip (DESIGN.md §6.2 / §5.7): while streaming, the Vibe waveform +
 * `Thinking…` / `Working…` / `Writing…` + detail sits above the composer; it
 * vanishes when the run completes.
 *
 * The streaming caret/text fade follows the Transitions.dev streaming-text
 * recipe adapted to §4: opacity/transform only, strong ease-out, never delays
 * keyboard input, static under reduced motion.
 */
export function ActivityStrip({
  activity,
  className,
}: {
  activity: AgentActivity;
  className?: string;
}) {
  return (
    <div
      role="status"
      aria-live="polite"
      data-activity-strip={activity.phase}
      className={cn(
        'flex min-w-0 items-center gap-2 text-ui text-foreground animate-fade-in',
        className,
      )}
    >
      <VibeWaveform />
      <span className="shrink-0 font-medium text-primary-text">{activity.label}</span>
      <span className="min-w-0 flex-1 truncate text-micro text-muted-foreground">
        {activity.detail}
      </span>
    </div>
  );
}
