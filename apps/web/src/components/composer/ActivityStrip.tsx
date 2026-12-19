import { useEffect, useState } from 'react';
import type { UIMessage } from 'ai';
import { VibeWaveform } from '@/components/brand/VibeGlyph';
import { estimateLiveTokensPerSecond, type AgentActivity } from '@/lib/agent-activity';
import { cn } from '@/lib/utils';

/**
 * Activity strip (DESIGN.md §6.2 / §5.7): while streaming, the Vibe waveform +
 * `Thinking…` / `Working…` / `Writing…` + live `tok/s` sits above the
 * composer; it vanishes when the run completes.
 *
 * The streaming caret/text fade follows the Transitions.dev streaming-text
 * recipe adapted to §4: opacity/transform only, strong ease-out, never delays
 * keyboard input, static under reduced motion.
 */
export function ActivityStrip({
  activity,
  messages,
  startedAtMs,
  className,
}: {
  activity: AgentActivity;
  messages: ReadonlyArray<UIMessage>;
  /** `performance.now()` / `Date.now()` captured when the prompt was sent. */
  startedAtMs: number | null;
  className?: string;
}) {
  const [now, setNow] = useState(() => Date.now());

  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 300);
    return () => clearInterval(timer);
  }, []);

  const rate = estimateLiveTokensPerSecond(messages, startedAtMs, now);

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
      {rate > 0 ? (
        <span
          className="shrink-0 font-mono text-code tabular-nums text-primary-text"
          aria-live="off"
        >
          {Math.round(rate)} tok/s
        </span>
      ) : null}
    </div>
  );
}
