import type { ReactNode } from 'react';
import { Switch } from '@/components/motion/switch';
import { cn } from '@/lib/utils';

/** Elevated card on the contrasting `bg-background` Settings content pane. */
export function SettingCard({
  children,
  className,
}: {
  children: ReactNode;
  className?: string;
}) {
  return (
    <div
      className={cn(
        'min-w-0 overflow-hidden rounded-lg border border-border bg-card',
        className,
      )}
    >
      {children}
    </div>
  );
}

/** Titled sub-group label sitting cleanly above a `SettingCard`. */
export function SettingGroupLabel({
  children,
  action,
  className,
}: {
  children: ReactNode;
  action?: ReactNode;
  className?: string;
}) {
  return (
    <div className={cn('flex flex-wrap items-center justify-between gap-2', className)}>
      <p className="label-micro">{children}</p>
      {action}
    </div>
  );
}

/** Horizontal row inside a divided `SettingCard`. */
export function SettingRow({
  title,
  description,
  control,
  className,
}: {
  title: ReactNode;
  description?: ReactNode;
  control: ReactNode;
  className?: string;
}) {
  return (
    <div
      className={cn(
        'flex flex-wrap items-center justify-between gap-3 px-4 py-3',
        className,
      )}
    >
      <div className="min-w-0 flex-1 basis-36">
        <p className="text-ui font-medium text-foreground">{title}</p>
        {description ? (
          <p className="mt-1 text-micro text-muted-foreground">{description}</p>
        ) : null}
      </div>
      <div className="flex max-w-full flex-wrap items-center gap-2">{control}</div>
    </div>
  );
}

/** Setting row paired with the beUI spring-driven `Switch`. */
export function SettingSwitchRow({
  label,
  description,
  checked,
  disabled,
  ariaLabel,
  onChange,
}: {
  label: string;
  description?: string;
  checked: boolean;
  disabled?: boolean;
  ariaLabel?: string;
  onChange: (checked: boolean) => void;
}) {
  return (
    <SettingRow
      title={label}
      description={description}
      control={
        <Switch
          checked={checked}
          disabled={disabled}
          ariaLabel={ariaLabel ?? label}
          onCheckedChange={onChange}
        />
      }
    />
  );
}

/** Split a shortcut string like `Ctrl Shift I` or `Enter / Shift Enter` into `<kbd>` keycaps. */
export function KbdChord({ keys }: { keys: string }) {
  const alternatives = keys.split(/\s+\/\s+/);
  return (
    <span className="inline-flex max-w-full flex-wrap items-center justify-end gap-1">
      {alternatives.map((combo, altIndex) => {
        const parts = combo.trim().split(/\s+/);
        return (
          <span key={combo} className="inline-flex max-w-full flex-wrap items-center gap-1">
            {altIndex > 0 ? (
              <span aria-hidden="true" className="text-micro text-muted-foreground">
                /
              </span>
            ) : null}
            {parts.map((part, partIndex) => (
              <span key={`${part}-${partIndex}`} className="inline-flex items-center gap-1">
                {partIndex > 0 && part !== '...' ? (
                  <span aria-hidden="true" className="text-micro text-muted-foreground">
                    +
                  </span>
                ) : null}
                <kbd className="inline-flex min-w-6 items-center justify-center rounded-md border border-border-strong bg-background px-1.5 py-0.5 font-mono text-micro font-medium text-foreground shadow-highlight">
                  {part}
                </kbd>
              </span>
            ))}
          </span>
        );
      })}
    </span>
  );
}

/** Format an ISO timestamp into a friendly local date while keeping ISO in tooltip. */
export function formatShortDate(iso: string | null | undefined): string {
  if (!iso) return '—';
  const parsed = new Date(iso);
  if (Number.isNaN(parsed.getTime())) return iso;
  return parsed.toLocaleDateString('en-US', {
    month: 'short',
    day: 'numeric',
    year: 'numeric',
  });
}

/** Friendly casing for provider display names (keeps known uppercase acronyms crisp). */
export function formatProviderName(name: string): string {
  const trimmed = name.trim();
  const lower = trimmed.toLowerCase();
  if (lower === 'nvidia nim') return 'NVIDIA NIM';
  if (lower === 'openai') return 'OpenAI';
  if (lower === 'openrouter') return 'OpenRouter';
  if (lower === 'anthropic') return 'Anthropic';
  if (lower === 'groq') return 'Groq';
  if (lower === 'together ai') return 'Together AI';
  return trimmed;
}

/** Strip scheme so long provider endpoints stay scannable without losing the host/path. */
export function displayEndpoint(url: string): string {
  return url.replace(/^https?:\/\//i, '').replace(/\/+$/, '');
}
