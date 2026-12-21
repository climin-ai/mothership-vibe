import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

/**
 * P6.1 — Settings polish contracts: Commands (toggle, timeout, sandbox
 * mode, engaged layers), Security (keyring status, encrypted secret count) and
 * the default provider selection persisted in app_settings.
 */
const settingsBundle = () => {
  const dir = path.join(srcRoot, 'components/settings');
  return [
    ...fs
      .readdirSync(dir)
      .filter((name) => name.endsWith('.tsx'))
      .map((name) => source(`components/settings/${name}`)),
    source('components/motion/switch.tsx'),
  ].join('\n');
};

describe('P6.1 Settings polish contracts', () => {
  const settings = settingsBundle();

  it('Commands: toggle, timeout, sandbox mode and engaged layers', () => {
    expect(settings).toContain('title="Commands"');
    expect(settings).toContain(
      'description="Let the agent run terminal commands, with a timeout and sandbox."',
    );
    expect(settings).toContain('role="switch"');
    expect(settings).toContain('ariaLabel="Allow shell commands"');
    expect(settings).toContain('shell_enabled: !appSettings.shell_enabled');
    expect(settings).toContain('aria-label="Sandbox mode"');
    expect(settings).toContain("(['auto', 'off', 'bwrap'] as const)");
    expect(settings).toContain('onApplyPatch({ sandbox_mode: mode }, \'mode\')');
    expect(settings).toContain('shell_timeout_seconds: parsed');
    expect(settings).toContain('Timeout must be a whole number between 1 and 600 seconds.');
    // Engaged layers readout from GET /system (refreshed after every patch).
    expect(settings).toContain('data-shell-layers');
    expect(settings).toContain('Engaged layers:');
    expect(settings).toContain('layers.map((layer) =>');
    expect(settings).toContain('Available on this host:');
    expect(settings).toContain('void refreshSystem();');
  });

  it('Security: keyring status, master key and encrypted secret count', () => {
    expect(settings).toContain('title="Security"');
    expect(settings).toContain('keyringAvailable');
    expect(settings).toContain("'available'");
    expect(settings).toContain('system?.keyring?.master_key_created_at');
    expect(settings).toContain('system?.keyring?.encrypted_secret_count');
    expect(settings).toContain('AES-256-GCM');
    expect(settings).toContain('system.automation.reachable');
  });

  it('Default provider selection persists through PATCH /settings and stays in sync', () => {
    // Loaded when the AI providers section opens (not only Commands).
    expect(settings).toContain(
      "if (!settingsOpen || (activeSection !== 'server' && activeSection !== 'providers')) return;",
    );
    expect(settings).toContain('aria-label="Default provider"');
    expect(settings).toContain('handleDefaultProviderChange');
    expect(settings).toContain(
      'const next = await api.settings.update({ default_provider_id: providerId });',
    );
    expect(settings).toContain('setAppSettings(next);');
    expect(settings).toContain('await refreshProviders();');
    expect(settings).toContain('selectProvider(providerId);');
    expect(settings).toContain("setProviderNotice('Default provider saved.');");
    // The per-provider Set default action keeps the select and /system in step.
    expect(settings).toContain("await api.providers.update(providerId, { is_default: true });");
    expect(settings).toContain(
      'current ? { ...current, default_provider_id: providerId } : current,',
    );
    // Provider options annotate providers without a saved key.
    expect(settings).toContain("provider.has_api_key ? '' : ' (no key)'");
  });
});
