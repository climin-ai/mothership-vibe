import { Check, ShieldCheck, CaretDown } from '@phosphor-icons/react';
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
          'flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded-md border px-2 py-1 text-ui transition-colors duration-150',
          'disabled:pointer-events-none disabled:opacity-60',
          isReadOnly
            ? 'border-emerald-border bg-emerald-bg text-emerald-text'
            : isAvailable
              ? 'border-royal-border bg-royal text-royal-text'
              : 'border-amber-border bg-amber-bg text-amber-text',
          'data-open:border-ink',
        )}
      >
        <ShieldCheck aria-hidden="true" className="h-3.5 w-3.5" />
        <span>{PERMISSION_MODE_LABELS[value]}</span>
        <CaretDown aria-hidden="true" className="h-3 w-3 opacity-70" />
      </DropdownMenuTrigger>

      <DropdownMenuContent align="start" side="top" className="min-w-[248px]">
        <DropdownMenuRadioGroup
          value={value}
          onValueChange={(next) => onChange(next as PermissionMode)}
        >
          <DropdownMenuLabel className="text-micro text-ink-secondary">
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
                  available ? 'text-ink-secondary' : 'cursor-not-allowed text-ink-secondary',
                )}
              >
                <span className="mt-0.5 w-3.5 shrink-0">
                  {value === mode ? <Check aria-hidden="true" className="h-3.5 w-3.5" /> : null}
                </span>
                <span className="min-w-0">
                  <span className="block">{PERMISSION_MODE_LABELS[mode]}</span>
                  {!available ? (
                    <span className="block text-micro leading-4 text-ink-secondary">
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
