import { Lock, Shield } from '@neaticons/react';
import type { SystemInfo } from '@/lib/api';
import { AnimatedBadge } from '@/components/motion/animated-badge';
import { SectionHeading } from '@/components/settings/SectionHeading';
import {
  formatShortDate,
  SettingCard,
  SettingGroupLabel,
} from '@/components/settings/SettingsPrimitives';

export function SecuritySection({ system }: { system: SystemInfo | null }) {
  const keyringAvailable = system?.keyring?.available;
  const secretCount = system?.keyring?.encrypted_secret_count ?? 0;
  const secretLabel = secretCount === 1 ? '1 encrypted secret' : `${secretCount} encrypted secrets`;
  const masterKeyIso = system?.keyring?.master_key_created_at ?? null;
  const layers = system?.shell?.layers ?? [];

  return (
    <div className="flex flex-col gap-5">
      <SectionHeading
        title="Security"
        description="Keyring status, master key, and secrets encrypted at rest."
      />

      <div className="flex flex-col gap-2">
        <SettingGroupLabel>Secrets &amp; Encryption</SettingGroupLabel>
        <div className="grid gap-3 @xl/settings:grid-cols-2">
          <SettingCard className="p-4">
            <div className="flex flex-wrap items-start justify-between gap-2">
              <p className="label-micro">Keyring</p>
              <AnimatedBadge
                status={
                  system?.keyring === undefined
                    ? 'neutral'
                    : keyringAvailable
                      ? 'success'
                      : 'warning'
                }
                size="sm"
              >
                {system?.keyring === undefined
                  ? 'unavailable'
                  : keyringAvailable
                    ? 'available'
                    : 'unavailable'}
              </AnimatedBadge>
            </div>
            <p className="mt-2 text-ui text-foreground">
              {system?.keyring?.available === false
                ? 'System keyring unavailable'
                : 'System keyring connected'}
            </p>
            <p className="mt-1 text-micro text-muted-foreground">
              Master key stored in the OS keyring; secrets are encrypted with AES-256-GCM.
            </p>
          </SettingCard>

          <SettingCard className="p-4">
            <div className="flex flex-wrap items-start justify-between gap-2">
              <p className="label-micro">Master key</p>
              <Lock aria-hidden="true" className="h-4 w-4 shrink-0 text-muted-foreground" />
            </div>
            <p
              className="mt-2 text-ui font-medium text-foreground"
              title={masterKeyIso ?? undefined}
            >
              {masterKeyIso ? `Created ${formatShortDate(masterKeyIso)}` : '—'}
            </p>
            <p className="mt-1 text-micro text-muted-foreground">
              {system?.keyring ? secretLabel : 'Encrypted secret count unavailable'}
            </p>
          </SettingCard>

          <SettingCard className="p-4">
            <div className="flex flex-wrap items-start justify-between gap-2">
              <p className="label-micro">Encryption at rest</p>
              <AnimatedBadge status="success" size="sm">
                AES-256-GCM
              </AnimatedBadge>
            </div>
            <p className="mt-2 text-ui text-foreground">Zero plaintext keys</p>
            <p className="mt-1 text-micro text-muted-foreground">
              API keys are encrypted with the keyring-backed master key. Plaintext secrets are never
              written to SQLite or returned by the API.
            </p>
          </SettingCard>

          <SettingCard className="p-4">
            <div className="flex flex-wrap items-start justify-between gap-2">
              <p className="label-micro">Automation sidecar</p>
              <AnimatedBadge
                status={
                  system?.automation === undefined
                    ? 'neutral'
                    : system.automation.reachable
                      ? 'success'
                      : 'warning'
                }
                size="sm"
              >
                {system?.automation === undefined
                  ? 'unavailable'
                  : system.automation.reachable
                    ? 'reachable'
                    : 'unreachable'}
              </AnimatedBadge>
            </div>
            <p className="mt-2 text-ui text-foreground">Local Python sidecar</p>
            <p className="mt-1 text-micro text-muted-foreground">
              Runs PLAN.md /next slices and workflows over authenticated loopback only.
            </p>
          </SettingCard>
        </div>
      </div>

      <div className="flex flex-col gap-2">
        <SettingGroupLabel>Local Safety Boundaries</SettingGroupLabel>
        <SettingCard className="divide-y divide-border">
          <div className="flex items-start gap-3 px-4 py-3">
            <Shield aria-hidden="true" className="mt-0.5 h-4 w-4 shrink-0 text-primary-text" />
            <div className="min-w-0 flex-1">
              <p className="text-ui font-medium text-foreground">Loopback-only API &amp; path jail</p>
              <p className="mt-0.5 text-micro text-muted-foreground">
                Sidecars bind strictly to 127.0.0.1 with bearer-token authentication. File tools
                cannot escape the open workspace folder or write to .git and .env files.
              </p>
            </div>
          </div>
          <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-3">
            <p className="text-ui text-muted-foreground">Active command sandbox layers</p>
            <div className="flex flex-wrap items-center gap-1.5">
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
          </div>
        </SettingCard>
      </div>
    </div>
  );
}
