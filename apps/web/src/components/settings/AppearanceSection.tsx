import { useId, useRef, type KeyboardEvent } from 'react';
import { Check, Monitor, Moon, Sun } from '@neaticons/react';
import { Button } from '@/components/ui/button';
import { AnimatedBadge } from '@/components/motion/animated-badge';
import { SectionHeading } from '@/components/settings/SectionHeading';
import { SettingCard, SettingRow } from '@/components/settings/SettingsPrimitives';
import { THEME_PREFERENCES, type ThemePreference } from '@/lib/theme';
import { cn } from '@/lib/utils';

const OPTIONS: Array<{
  value: ThemePreference;
  label: string;
  description: string;
  palette: string;
}> = [
  { value: 'dark', label: 'Dark', description: 'Always dark', palette: 'Carbon' },
  { value: 'light', label: 'Light', description: 'Always light', palette: 'Slate' },
  { value: 'system', label: 'System', description: 'Follow OS setting', palette: 'Auto' },
];

function ThemePreview({ value }: { value: ThemePreference }) {
  const half = (tone: 'dark' | 'light') => (
    <div
      className={cn(
        'flex h-full flex-1 flex-col gap-1.5 p-2',
        tone === 'dark' ? 'bg-[#121314]' : 'bg-[#f2f5f7]',
      )}
    >
      <div className="flex items-center gap-1">
        <span
          className={cn(
            'h-1.5 w-1.5 rounded-full',
            tone === 'dark' ? 'bg-[#e66a3b]/70' : 'bg-[#0047ab]/60',
          )}
        />
        <span
          className={cn(
            'h-1.5 flex-1 rounded-full',
            tone === 'dark' ? 'bg-[#2a2c2e]' : 'bg-[#d3dbe2]',
          )}
        />
      </div>
      <div className="flex flex-1 gap-1.5">
        <div
          className={cn(
            'w-5 rounded-sm',
            tone === 'dark' ? 'bg-[#1e2022]' : 'bg-[#e6ebef]',
          )}
        />
        <div className="flex flex-1 flex-col gap-1">
          <span
            className={cn(
              'h-2 w-3/4 rounded-sm',
              tone === 'dark' ? 'bg-[#2a2c2e]' : 'bg-[#d3dbe2]',
            )}
          />
          <span
            className={cn(
              'h-2 w-1/2 rounded-sm',
              tone === 'dark' ? 'bg-[#0047ab]/80' : 'bg-[#0047ab]/70',
            )}
          />
          <span
            className={cn(
              'mt-auto h-3 rounded-sm border',
              tone === 'dark'
                ? 'border-[#f2f0eb]/10 bg-[#1e2022]'
                : 'border-[#272f36]/12 bg-[#ffffff]',
            )}
          />
        </div>
      </div>
    </div>
  );

  return (
    <div
      aria-hidden="true"
      className="flex h-20 w-full overflow-hidden rounded-md border border-border"
    >
      {value === 'dark' ? (
        half('dark')
      ) : value === 'light' ? (
        half('light')
      ) : (
        <>
          {half('dark')}
          <div className="w-px bg-border-strong" />
          {half('light')}
        </>
      )}
    </div>
  );
}

export function AppearanceSection({
  preference,
  onChoose,
  onOpenTour,
}: {
  preference: ThemePreference;
  onChoose: (next: ThemePreference, focus?: boolean) => void;
  onOpenTour?: () => void;
}) {
  const labelId = useId();
  const descriptionId = useId();
  const optionRefs = useRef<Array<HTMLButtonElement | null>>([]);

  const choose = (next: ThemePreference, focus = false): void => {
    onChoose(next, focus);
    if (focus) {
      const index = THEME_PREFERENCES.indexOf(next);
      optionRefs.current[index]?.focus();
    }
  };

  const onOptionKeyDown = (event: KeyboardEvent<HTMLButtonElement>, index: number): void => {
    const count = OPTIONS.length;
    let next: number | null = null;
    if (event.key === 'ArrowDown' || event.key === 'ArrowRight') next = (index + 1) % count;
    else if (event.key === 'ArrowUp' || event.key === 'ArrowLeft')
      next = (index - 1 + count) % count;
    else if (event.key === 'Home') next = 0;
    else if (event.key === 'End') next = count - 1;
    if (next === null) return;
    event.preventDefault();
    const option = OPTIONS[next];
    if (option) choose(option.value, true);
  };

  return (
    <div className="flex flex-col gap-5">
      <SectionHeading
        title="Appearance"
        description="Dark is the default Carbon palette. Light switches to Slate. System follows your device."
      />

      <div
        role="radiogroup"
        aria-label="Appearance"
        aria-labelledby={labelId}
        aria-describedby={descriptionId}
        className="grid gap-3 @lg/settings:grid-cols-3"
      >
        <span id={labelId} className="sr-only">
          Appearance
        </span>
        <span id={descriptionId} className="sr-only">
          Choose Dark, Light or System appearance.
        </span>
        {OPTIONS.map((option, index) => {
          const selected = preference === option.value;
          const Icon =
            option.value === 'dark' ? Moon : option.value === 'light' ? Sun : Monitor;
          return (
            <button
              key={option.value}
              ref={(element) => {
                optionRefs.current[index] = element;
              }}
              type="button"
              role="radio"
              aria-checked={selected}
              tabIndex={selected ? 0 : -1}
              onClick={() => choose(option.value)}
              onKeyDown={(event) => onOptionKeyDown(event, index)}
              className={cn(
                'flex flex-col gap-3 rounded-xl border p-3 text-start transition-colors duration-150',
                'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
                selected
                  ? 'border-primary-border bg-muted text-foreground'
                  : 'border-border bg-card text-muted-foreground hover:border-border-strong hover:bg-muted hover:text-foreground',
              )}
            >
              <ThemePreview value={option.value} />
              <div className="flex w-full flex-wrap items-center justify-between gap-2">
                <div className="flex min-w-0 items-center gap-2">
                  <Icon aria-hidden="true" className="h-4 w-4 shrink-0" />
                  <div className="min-w-0">
                    <p className="text-ui font-medium text-foreground">{option.label}</p>
                    <p className="text-micro text-muted-foreground">
                      {option.description}
                    </p>
                  </div>
                </div>
                {selected ? (
                  <span className="inline-flex h-5 w-5 shrink-0 items-center justify-center rounded-full bg-primary text-primary-foreground">
                    <Check aria-hidden="true" className="h-3 w-3" />
                  </span>
                ) : (
                  <AnimatedBadge
                    status="neutral"
                    size="sm"
                    showIcon={false}
                    className="border-border-strong bg-background text-foreground"
                  >
                    {option.palette}
                  </AnimatedBadge>
                )}
              </div>
            </button>
          );
        })}
      </div>

      {onOpenTour ? (
        <SettingCard>
          <SettingRow
            title="Welcome tour"
            description="Re-open the five-step guided introduction to Mothership Vibe."
            control={
              <Button type="button" variant="outline" size="sm" onClick={onOpenTour}>
                Open Welcome tour
              </Button>
            }
          />
        </SettingCard>
      ) : null}
    </div>
  );
}
