import type { ReactNode } from 'react';
import { cn } from '@/lib/utils';

export interface ShortcutCardProps {
  id: 'providers' | 'appearance' | 'usage';
  label: string;
  status: string;
  value?: string;
  icon: ReactNode;
  highlighted?: boolean;
  /** Optional micro meter: 0–1 fills rendered as thin bars (e.g. usage by day). */
  meter?: number[] | null;
  ariaLabel: string;
  onClick: (trigger: HTMLButtonElement) => void;
}

/**
 * Compact Cockpit status shortcut card (DESIGN.md §5.15, cockpit.md §5).
 *
 * Each card is a real `<button>` opening Settings directly on its section.
 * Highlighted warning state (no provider key) always pairs border/background
 * tokens with an icon and explicit text.
 */
export function ShortcutCard({
  id,
  label,
  status,
  value,
  icon,
  highlighted = false,
  meter = null,
  ariaLabel,
  onClick,
}: ShortcutCardProps) {
  return (
    <button
      type="button"
      data-shortcut-card={id}
      data-highlighted={highlighted ? 'true' : undefined}
      aria-label={ariaLabel}
      onClick={(event) => onClick(event.currentTarget)}
      className={cn(
        'flex min-w-0 flex-col gap-2 rounded-lg border p-3 text-start transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
        highlighted
          ? 'border-primary-border bg-primary-surface text-foreground hover:bg-muted'
          : 'border-transparent text-foreground hover:bg-muted',
      )}
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="flex min-w-0 items-center gap-2">
          <span aria-hidden="true" className="shrink-0">
            {icon}
          </span>
          <span className="truncate text-ui font-medium">{label}</span>
        </span>
        {value ? (
          <span className="shrink-0 font-mono text-body tabular-nums text-foreground">{value}</span>
        ) : null}
      </div>
      {meter && meter.length > 0 ? (
        <span aria-hidden="true" className="flex h-3 items-end gap-[3px]">
          {meter.map((fill, index) => (
            <span
              key={index}
              className={cn(
                'w-2 rounded-[2px] bg-primary',
                // A zero day still shows its slot, just empty.
                fill > 0 ? '' : 'bg-muted',
              )}
              style={{ height: `${Math.max(12, Math.round(fill * 100))}%` }}
            />
          ))}
        </span>
      ) : null}
      <span
        className={cn(
          'line-clamp-2 text-micro [overflow-wrap:anywhere]',
          highlighted ? 'text-primary-text' : 'text-muted-foreground',
        )}
        title={status}
      >
        {status}
      </span>
    </button>
  );
}
