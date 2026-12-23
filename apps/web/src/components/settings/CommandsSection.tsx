import type { AppSettings, SettingsPatch, SystemInfo } from '@/lib/api';
import { StatefulButton } from '@/components/motion/button';
import { Alert, AlertDescription } from '@/components/motion/alert';
import { AnimatedBadge } from '@/components/motion/animated-badge';
import { Input } from '@/components/motion/input';
import { Switch } from '@/components/motion/switch';
import { SectionHeading } from '@/components/settings/SectionHeading';
import { SettingCard, SettingGroupLabel } from '@/components/settings/SettingsPrimitives';
import { cn, formatBytes } from '@/lib/utils';
import { shellPolicyHelper, shellPolicyLabel } from '@/lib/capabilities';

const TIMEOUT_PRESETS = [30, 60, 120] as const;

export interface CommandsSectionProps {
  appSettings: AppSettings | null;
  system: SystemInfo | null;
  healthy: boolean;
  healthLoading: boolean;
  timeoutDraft: string;
  onTimeoutDraftChange: (value: string) => void;
  shellSaving: 'toggle' | 'timeout' | 'mode' | 'auto_compact' | 'questions' | 'budget' | null;
  shellError: string | null;
  shellNotice: string | null;
  onApplyPatch: (
    patch: SettingsPatch,
    kind: 'toggle' | 'timeout' | 'mode' | 'auto_compact' | 'questions' | 'budget',
  ) => void;
  onSaveTimeout: () => void;
}

export function CommandsSection({
  appSettings,
  system,
  healthy,
  healthLoading,
  timeoutDraft,
  onTimeoutDraftChange,
  shellSaving,
  shellError,
  shellNotice,
  onApplyPatch,
  onSaveTimeout,
}: CommandsSectionProps) {
  const layers = system?.shell?.layers ?? [];
  const available = system?.shell?.available ?? [];
  const hasRealStorage = Boolean(system && system.ssd.total_bytes > 0);
  const ssdPercent = hasRealStorage
    ? Math.min(100, Math.max(0, (system!.ssd.used_bytes / system!.ssd.total_bytes) * 100))
    : 0;

  return (
    <div className="flex flex-col gap-5">
      <SectionHeading
        title="Commands"
        description="Let the agent run terminal commands, with a timeout and sandbox."
      />

      <SettingCard className="divide-y divide-border">
        <div className="flex items-start justify-between gap-4 px-4 py-3">
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-2">
              <p className="text-ui font-medium text-foreground">Shell execution</p>
              <AnimatedBadge
                status={
                  !appSettings
                    ? 'neutral'
                    : appSettings.shell_enabled
                      ? 'success'
                      : 'warning'
                }
                size="sm"
                showIcon={false}
              >
                {appSettings
                  ? appSettings.shell_enabled
                    ? 'Commands on'
                    : 'Commands off'
                  : 'Loading…'}
              </AnimatedBadge>
            </div>
            <p className="mt-1 text-micro text-muted-foreground">
              {shellPolicyLabel(system)} — {shellPolicyHelper(system)}
            </p>
          </div>
          <Switch
            checked={Boolean(appSettings?.shell_enabled)}
            disabled={!appSettings || shellSaving !== null}
            ariaLabel="Allow shell commands"
            onCheckedChange={() => {
              if (appSettings) {
                onApplyPatch({ shell_enabled: !appSettings.shell_enabled }, 'toggle');
              }
            }}
          />
        </div>

        <div className="grid gap-4 px-4 py-3 @xl/settings:grid-cols-2">
          <div className="flex flex-col gap-2">
            <label htmlFor="settings-shell-timeout" className="label-micro">
              Shell timeout (seconds)
            </label>
            <div className="flex flex-wrap items-center gap-1.5">
              {TIMEOUT_PRESETS.map((seconds) => {
                const selected = timeoutDraft === String(seconds);
                return (
                  <button
                    key={seconds}
                    type="button"
                    disabled={!appSettings || shellSaving !== null}
                    onClick={() => {
                      onTimeoutDraftChange(String(seconds));
                      if (appSettings && appSettings.shell_timeout_seconds !== seconds) {
                        onApplyPatch({ shell_timeout_seconds: seconds }, 'timeout');
                      }
                    }}
                    className={cn(
                      'min-h-8 rounded-md border px-2 py-1 font-mono text-micro transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-60',
                      selected
                        ? 'border-primary-border bg-primary-surface text-primary-text'
                        : 'border-border bg-background text-muted-foreground hover:bg-muted hover:text-foreground',
                    )}
                  >
                    {seconds}s
                  </button>
                );
              })}
            </div>
            <div className="flex items-center gap-2">
              <div className="w-24">
                <Input
                  id="settings-shell-timeout"
                  type="number"
                  min={1}
                  max={600}
                  value={timeoutDraft}
                  disabled={!appSettings || shellSaving !== null}
                  onChange={onTimeoutDraftChange}
                />
              </div>
              <StatefulButton
                type="button"
                variant="outline"
                size="sm"
                state={shellSaving === 'timeout' ? 'loading' : 'idle'}
                disabled={
                  !appSettings ||
                  shellSaving !== null ||
                  timeoutDraft === String(appSettings.shell_timeout_seconds)
                }
                loadingText="Saving…"
                onClick={onSaveTimeout}
              >
                Save
              </StatefulButton>
            </div>
            <p className="text-micro text-muted-foreground">Per-call limit (1–600 s, default 60).</p>
          </div>

          <div className="flex flex-col gap-2">
            <p className="label-micro">Sandbox mode</p>
            <div
              role="radiogroup"
              aria-label="Sandbox mode"
              className="flex flex-wrap gap-1.5"
            >
              {(['auto', 'off', 'bwrap'] as const).map((mode) => {
                const selected = appSettings?.sandbox_mode === mode;
                return (
                  <button
                    key={mode}
                    type="button"
                    role="radio"
                    aria-checked={selected}
                    disabled={!appSettings || shellSaving !== null}
                    onClick={() => {
                      if (appSettings && !selected) {
                        onApplyPatch({ sandbox_mode: mode }, 'mode');
                      }
                    }}
                    className={cn(
                      'rounded-md border px-2.5 py-1 font-mono text-code transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-60',
                      selected
                        ? 'border-primary-border bg-primary-surface text-primary-text'
                        : 'border-border bg-background text-muted-foreground hover:bg-muted hover:text-foreground',
                    )}
                  >
                    {mode}
                  </button>
                );
              })}
            </div>
            <p className="text-micro text-muted-foreground">
              auto wraps commands in bubblewrap + Landlock + seccomp where available.
            </p>
          </div>
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-3">
          <div data-shell-layers className="flex flex-wrap items-center gap-1.5">
            <span className="text-micro text-muted-foreground">Engaged layers:</span>
            {layers.length > 0 ? (
              layers.map((layer) => (
                <AnimatedBadge key={layer} status="success" size="sm" showIcon={false}>
                  {layer}
                </AnimatedBadge>
              ))
            ) : (
              <AnimatedBadge status="neutral" size="sm" showIcon={false}>
                none
              </AnimatedBadge>
            )}
          </div>
          <p className="text-micro text-muted-foreground">
            {system?.shell
              ? `Available on this host: ${available.length > 0 ? available.join(', ') : 'none'}`
              : 'Could not read the sandbox capabilities.'}
          </p>
        </div>
      </SettingCard>

      <div className="flex flex-col gap-2">
        <SettingGroupLabel>Context</SettingGroupLabel>
        <SettingCard className="divide-y divide-border">
          <div className="flex items-start justify-between gap-4 px-4 py-3">
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-2">
                <p className="text-ui font-medium text-foreground">Auto-compact</p>
                <AnimatedBadge
                  status={appSettings?.auto_compact_enabled ? 'success' : 'neutral'}
                  size="sm"
                  showIcon={false}
                >
                  {appSettings
                    ? appSettings.auto_compact_enabled
                      ? 'On'
                      : 'Recommend only'
                    : 'Loading…'}
                </AnimatedBadge>
              </div>
              <p className="mt-1 text-micro text-muted-foreground">
                Summarize older messages automatically when a turn approaches the threshold. Off by
                default — you still get a warning banner to compact manually.
              </p>
            </div>
            <Switch
              checked={Boolean(appSettings?.auto_compact_enabled)}
              disabled={!appSettings || shellSaving !== null}
              ariaLabel="Automatically compact context mid-run"
              onCheckedChange={() => {
                if (appSettings) {
                  onApplyPatch(
                    { auto_compact_enabled: !appSettings.auto_compact_enabled },
                    'auto_compact',
                  );
                }
              }}
            />
          </div>

          <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-3">
            <div>
              <p className="text-ui font-medium text-foreground">Compaction threshold</p>
              <p className="mt-1 text-micro text-muted-foreground">
                Triggers auto-compaction when enabled, or the warning banner when off.
              </p>
            </div>
            <div
              role="radiogroup"
              aria-label="Compaction threshold"
              className="flex flex-wrap gap-1.5"
            >
              {[0.7, 0.8, 0.85, 0.9].map((ratio) => {
                const selected =
                  Math.abs((appSettings?.auto_compact_ratio ?? 0.85) - ratio) < 0.01;
                return (
                  <button
                    key={ratio}
                    type="button"
                    role="radio"
                    aria-checked={selected}
                    disabled={!appSettings || shellSaving !== null}
                    onClick={() => {
                      if (appSettings && !selected) {
                        onApplyPatch({ auto_compact_ratio: ratio }, 'auto_compact');
                      }
                    }}
                    className={cn(
                      'rounded-md border px-2.5 py-1 font-mono text-code transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-60',
                      selected
                        ? 'border-primary-border bg-primary-surface text-primary-text'
                        : 'border-border bg-background text-muted-foreground hover:bg-muted hover:text-foreground',
                    )}
                  >
                    {Math.round(ratio * 100)}%
                  </button>
                );
              })}
            </div>
          </div>
        </SettingCard>
      </div>

      <div className="flex flex-col gap-2">
        <SettingGroupLabel>Questions</SettingGroupLabel>
        <SettingCard className="divide-y divide-border">
          <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-3">
            <div className="min-w-0 flex-1 basis-48">
              <p className="text-ui font-medium text-foreground">Ask level (Code mode)</p>
              <p className="mt-1 text-micro text-muted-foreground">
                Controls how often the agent pauses with multiple-choice questions instead of
                guessing. Vibe mode is always fixed at Ask a lot.
              </p>
            </div>
            <div
              role="radiogroup"
              aria-label="Ask level"
              className="flex flex-wrap gap-1.5"
            >
              {(
                [
                  { value: 'ask_a_lot', label: 'Ask a lot' },
                  { value: 'balanced', label: 'Balanced' },
                  { value: 'autonomous', label: 'Autonomous' },
                ] as const
              ).map((option) => {
                const selected = (appSettings?.ask_level ?? 'balanced') === option.value;
                return (
                  <button
                    key={option.value}
                    type="button"
                    role="radio"
                    aria-checked={selected}
                    disabled={!appSettings || shellSaving !== null}
                    onClick={() => {
                      if (appSettings && !selected) {
                        onApplyPatch({ ask_level: option.value }, 'questions');
                      }
                    }}
                    className={cn(
                      'rounded-md border px-2.5 py-1 text-code transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-60',
                      selected
                        ? 'border-primary-border bg-primary-surface text-primary-text'
                        : 'border-border bg-background text-muted-foreground hover:bg-muted hover:text-foreground',
                    )}
                  >
                    {option.label}
                  </button>
                );
              })}
            </div>
          </div>

          <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-3">
            <div>
              <p className="text-ui font-medium text-foreground">Max questions per run</p>
              <p className="mt-1 text-micro text-muted-foreground">
                Per-run cap on ask_user calls (1–20, default 5).
              </p>
            </div>
            <div
              role="radiogroup"
              aria-label="Max questions per run"
              className="flex flex-wrap gap-1.5"
            >
              {[3, 5, 10, 20].map((cap) => {
                const selected = (appSettings?.question_max_per_run ?? 5) === cap;
                return (
                  <button
                    key={cap}
                    type="button"
                    role="radio"
                    aria-checked={selected}
                    disabled={!appSettings || shellSaving !== null}
                    onClick={() => {
                      if (appSettings && !selected) {
                        onApplyPatch({ question_max_per_run: cap }, 'questions');
                      }
                    }}
                    className={cn(
                      'rounded-md border px-2.5 py-1 font-mono text-code transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-60',
                      selected
                        ? 'border-primary-border bg-primary-surface text-primary-text'
                        : 'border-border bg-background text-muted-foreground hover:bg-muted hover:text-foreground',
                    )}
                  >
                    {cap}
                  </button>
                );
              })}
            </div>
          </div>
        </SettingCard>
      </div>

      <div className="flex flex-col gap-2">
        <SettingGroupLabel>Budget &amp; loops</SettingGroupLabel>
        <SettingCard className="divide-y divide-border">
          <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-3">
            <div className="min-w-0 flex-1 basis-48">
              <p className="text-ui font-medium text-foreground">Session token budget</p>
              <p className="mt-1 text-micro text-muted-foreground">
                “Stop after about X” — warns at 80% and stops the run at 100%. Off means no
                app-side budget; you still see tokens used and the 20-step Continue prompt.
              </p>
            </div>
            <div
              role="radiogroup"
              aria-label="Session token budget"
              className="flex flex-wrap gap-1.5"
            >
              {[
                { value: 0, label: 'Off' },
                { value: 100_000, label: '100k' },
                { value: 250_000, label: '250k' },
                { value: 500_000, label: '500k' },
                { value: 1_000_000, label: '1M' },
              ].map((option) => {
                const selected =
                  (appSettings?.session_token_budget ?? 0) === option.value;
                return (
                  <button
                    key={option.value}
                    type="button"
                    role="radio"
                    aria-checked={selected}
                    data-session-budget-option={option.value}
                    disabled={!appSettings || shellSaving !== null}
                    onClick={() => {
                      if (appSettings && !selected) {
                        onApplyPatch({ session_token_budget: option.value }, 'budget');
                      }
                    }}
                    className={cn(
                      'rounded-md border px-2.5 py-1 font-mono text-code transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-60',
                      selected
                        ? 'border-primary-border bg-primary-surface text-primary-text'
                        : 'border-border bg-background text-muted-foreground hover:bg-muted hover:text-foreground',
                    )}
                  >
                    {option.label}
                  </button>
                );
              })}
            </div>
          </div>
        </SettingCard>
      </div>

      {shellError ? (
        <Alert variant="destructive">
          <AlertDescription>{shellError}</AlertDescription>
        </Alert>
      ) : null}
      {shellNotice ? (
        <Alert variant="success">
          <AlertDescription>{shellNotice}</AlertDescription>
        </Alert>
      ) : null}

      <div className="flex flex-col gap-2">
        <SettingGroupLabel>Runtime &amp; Server</SettingGroupLabel>
        <div className="grid gap-3 sm:grid-cols-3">
          <SettingCard className="p-3.5">
            <p className="label-micro">Server hostname</p>
            <p className="mt-1.5 truncate font-mono text-code text-foreground">
              {system?.hostname ?? 'unavailable'}
            </p>
          </SettingCard>

          <SettingCard className="p-3.5">
            <p className="label-micro">Service status</p>
            <div className="mt-1.5">
              <AnimatedBadge
                status={healthLoading ? 'loading' : healthy ? 'success' : 'danger'}
                size="sm"
              >
                {healthLoading ? 'checking…' : healthy ? 'healthy' : 'unavailable'}
              </AnimatedBadge>
            </div>
          </SettingCard>

          <SettingCard className="p-3.5">
            <p className="label-micro">Local storage</p>
            {hasRealStorage ? (
              <>
                <div className="mt-2 h-1.5 w-full overflow-hidden rounded-full bg-muted">
                  <div
                    className="h-full bg-success-text"
                    style={{ width: `${ssdPercent}%` }}
                  />
                </div>
                <p className="mt-1 font-mono text-micro text-muted-foreground">
                  {formatBytes(system!.ssd.used_bytes)} / {formatBytes(system!.ssd.total_bytes)}
                </p>
              </>
            ) : (
              <p className="mt-1.5 text-micro text-muted-foreground">
                Local SQLite · no quota limit
              </p>
            )}
          </SettingCard>
        </div>
      </div>
    </div>
  );
}
