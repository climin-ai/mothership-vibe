import { Check, Shield, ChevronDown } from '@neaticons/react';
import {
  DEFAULT_AVAILABLE_PERMISSION_MODES,
  PERMISSION_MODE_LABELS,
  PERMISSION_MODES,
  type PermissionMode,
} from '@mothership/shared';
import { cn } from '@/lib/utils';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';

/**
 * VPS SSD permission selector (DESIGN.md §6.2).
 *
 * Only the two workspace-scoped modes are provisioned, so `extended_path` and
 * `full_disk` are rendered disabled with the reason stated. The server refuses
 * them independently — this is a UI affordance, never the control.
 */
export function PermissionSelector({
  value,
  onChange,
  disabled = false,
}: {
  value: PermissionMode;
  onChange: (mode: PermissionMode) => void;
  disabled?: boolean;
}) {
  const isAvailable = DEFAULT_AVAILABLE_PERMISSION_MODES.includes(value);
  const isReadOnly = value === 'read_only';

  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        disabled={disabled}
        aria-label={`File access: ${PERMISSION_MODE_LABELS[value]}`}
        className={cn(
          'flex h-8 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-full border px-3 text-ui transition-colors duration-150',
          'disabled:pointer-events-none disabled:opacity-60',
          isReadOnly
            ? 'border-success-border bg-success-bg text-success-text'
            : isAvailable
              ? 'border-primary-border bg-primary-surface text-primary-text'
              : 'border-warning-border bg-warning-bg text-warning-text',
          'data-open:border-foreground',
          'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
        )}
      >
        <Shield aria-hidden="true" className="h-3.5 w-3.5" />
        <span>{PERMISSION_MODE_LABELS[value]}</span>
        <ChevronDown aria-hidden="true" className="h-3 w-3 opacity-70" />
      </DropdownMenuTrigger>

      <DropdownMenuContent align="start" side="top" className="min-w-[248px]">
        <DropdownMenuRadioGroup
          value={value}
          onValueChange={(next) => onChange(next as PermissionMode)}
        >
          <DropdownMenuLabel className="text-micro text-muted-foreground">
            File access
          </DropdownMenuLabel>
          {PERMISSION_MODES.map((mode) => {
            const available = DEFAULT_AVAILABLE_PERMISSION_MODES.includes(mode);

            return (
              <DropdownMenuRadioItem
                key={mode}
                value={mode}
                disabled={!available}
                className={cn(
                  'items-start gap-2',
                  available ? 'text-muted-foreground' : 'cursor-not-allowed text-muted-foreground',
                )}
              >
                <span className="mt-0.5 w-3.5 shrink-0">
                  {value === mode ? <Check aria-hidden="true" className="h-3.5 w-3.5" /> : null}
                </span>
                <span className="min-w-0">
                  <span className="block">{PERMISSION_MODE_LABELS[mode]}</span>
                  {!available ? (
                    <span className="block text-micro leading-4 text-muted-foreground">
                      Not available on this server
                    </span>
                  ) : null}
                </span>
              </DropdownMenuRadioItem>
            );
          })}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
