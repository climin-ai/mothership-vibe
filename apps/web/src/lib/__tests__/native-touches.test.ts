import fs from 'node:fs';
import path from 'node:path';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { notifyDesktop } from '../desktop';
import { notificationsEnabled, notifyPRCreated, notifyRunComplete } from '../notifications';
import { DEFAULT_PREFERENCES, parsePreferences, setPreferences } from '../preferences';
import { resetBootstrapForTests } from '../bootstrap';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const repoRoot = path.resolve(srcRoot, '../../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');
const repoSource = (relative: string) => fs.readFileSync(path.join(repoRoot, relative), 'utf8');

const g = globalThis as unknown as { window?: Record<string, unknown> };

function installTauri(invoke: ReturnType<typeof vi.fn>): void {
  g.window = { __TAURI_INTERNALS__: { invoke } };
}

afterEach(() => {
  setPreferences({ notifications: true });
  delete g.window;
  resetBootstrapForTests();
});

describe('P3.10 desktop notifications (PRD §5.1 A5)', () => {
  it('is a no-op outside Tauri', async () => {
    expect(notificationsEnabled()).toBe(false);
    await expect(notifyRunComplete('Fix retry')).resolves.toBeUndefined();
    await expect(notifyPRCreated(42, 'Fix retry')).resolves.toBeUndefined();
  });

  it('sends a run-complete notification through vibe_notify inside Tauri', async () => {
    const invoke = vi.fn().mockResolvedValue(undefined);
    installTauri(invoke);
    expect(notificationsEnabled()).toBe(true);

    await notifyRunComplete('Fix retry logic');
    expect(invoke).toHaveBeenCalledWith('vibe_notify', {
      title: 'Run complete',
      body: 'Fix retry logic — the agent finished this turn.',
    });

    await notifyRunComplete('Fix retry logic', true);
    expect(invoke).toHaveBeenLastCalledWith('vibe_notify', {
      title: 'Run failed',
      body: 'Fix retry logic — the run did not finish.',
    });

    await notifyRunComplete('  ');
    expect(invoke).toHaveBeenLastCalledWith('vibe_notify', {
      title: 'Run complete',
      body: 'Session — the agent finished this turn.',
    });
  });

  it('sends a PR-created notification', async () => {
    const invoke = vi.fn().mockResolvedValue(undefined);
    installTauri(invoke);
    await notifyPRCreated(42, 'Add retry helper');
    expect(invoke).toHaveBeenCalledWith('vibe_notify', {
      title: 'PR created',
      body: 'PR #42 — Add retry helper',
    });
    await notifyPRCreated(7, null);
    expect(invoke).toHaveBeenLastCalledWith('vibe_notify', {
      title: 'PR created',
      body: 'PR #7 — Pull request',
    });
  });

  it('respects the Desktop notifications preference', async () => {
    const invoke = vi.fn().mockResolvedValue(undefined);
    installTauri(invoke);
    setPreferences({ notifications: false });
    expect(notificationsEnabled()).toBe(false);
    await notifyRunComplete('Fix retry');
    await notifyPRCreated(1, 'x');
    expect(invoke).not.toHaveBeenCalled();
  });

  it('swallows an unavailable OS notification service', async () => {
    const invoke = vi.fn().mockRejectedValue(new Error('no notification daemon'));
    installTauri(invoke);
    await expect(notifyRunComplete('Fix retry')).resolves.toBeUndefined();
    expect(invoke).toHaveBeenCalledTimes(1);
  });

  it('desktop.notifyDesktop invokes vibe_notify only inside Tauri', async () => {
    await expect(notifyDesktop('t', 'b')).resolves.toBeUndefined();
    const invoke = vi.fn().mockResolvedValue(undefined);
    installTauri(invoke);
    await notifyDesktop('Title', 'Body');
    expect(invoke).toHaveBeenCalledWith('vibe_notify', { title: 'Title', body: 'Body' });
  });
});

describe('P3.10 preferences', () => {
  it('defaults Desktop notifications on and parses the toggle', () => {
    expect(DEFAULT_PREFERENCES.notifications).toBe(true);
    expect(parsePreferences({ notifications: false }).notifications).toBe(false);
    expect(parsePreferences({ notifications: 'yes' }).notifications).toBe(true);
  });
});

describe('P3.10 Settings sections + native wiring contracts', () => {
  const settings = source('components/settings/SettingsDialog.tsx');

  it('has a dedicated Security section separate from Shell & Sandbox', () => {
    expect(settings).toContain("{ id: 'security', label: 'Security' }");
    expect(settings).toContain("activeSection === 'security'");
    expect(settings).toContain('title="Security"');
    expect(settings).toContain('Keyring');
    expect(settings).toContain('Master key');
    expect(settings).toContain('AES-256-GCM');
    // P4.5: the Security section reports the automation sidecar's reachability
    // from GET /system automation.reachable.
    expect(settings).toContain('Automation sidecar');
    expect(settings).toContain('system?.automation === undefined');
    expect(settings).toContain('system.automation.reachable');
    expect(settings).toContain("'reachable'");
    expect(settings).toContain("'unreachable'");
    expect(settings).toContain('title="Shell & Sandbox"');
    expect(settings).toContain('label="Desktop notifications"');
    expect(settings).toContain('setPreferences({ notifications: checked })');
    // Native Help → About lands on the About section.
    expect(settings).toContain("window.addEventListener('vibe:settings-section', onSection)");
  });

  it('fires notifications when a run settles and when a PR is created', () => {
    const workspace = source('components/canvas/AgentWorkspace.tsx');
    expect(workspace).toContain("import { notifyRunComplete } from '@/lib/notifications'");
    expect(workspace).toContain("void notifyRunComplete(activeSession?.title, status === 'error')");
    expect(workspace).toContain(
      "const wasActive = previous === 'streaming' || previous === 'submitted'",
    );
    const diff = source('components/canvas/DiffViewerCard.tsx');
    expect(diff).toContain("import { notifyPRCreated } from '@/lib/notifications'");
    expect(diff).toContain(
      'void notifyPRCreated(result.pr_number, prTitle.trim() || commitMessage.trim())',
    );
  });

  it('runs native menu actions in the Vibe Shell', () => {
    const page = source('pages/WorkspacePage.tsx');
    expect(page).toContain("window.addEventListener('vibe-native-menu', onNativeMenu)");
    for (const action of [
      'new-session',
      'new-chat',
      'open-folder',
      'settings',
      'command-palette',
      'toggle-rail',
      'toggle-inspector',
      'welcome-tour',
      'about',
    ]) {
      expect(page).toContain(`case '${action}':`);
    }
    expect(page).toContain('window.dispatchEvent(');
    expect(page).toContain(
      "new CustomEvent('vibe:settings-section', { detail: { section: 'about' } }),",
    );
  });

  it('Rust shell exposes the native menu, tray and notification command', () => {
    const main = repoSource('apps/desktop/src-tauri/src/main.rs');
    expect(main).toContain('mod menu;');
    expect(main).toContain('mod notifications;');
    expect(main).toContain('mod tray;');
    expect(main).toContain('tauri_plugin_notification::init()');
    expect(main).toContain('menu::build_menu(');
    expect(main).toContain('tray::build_tray(');
    expect(main).toContain('on_menu_event');
    expect(main).toContain('notifications::vibe_notify');

    const menu = repoSource('apps/desktop/src-tauri/src/menu.rs');
    for (const label of ['"File"', '"Edit"', '"View"', '"Window"', '"Help"']) {
      expect(menu).toContain(label);
    }
    expect(menu).toContain('PredefinedMenuItem::undo');
    expect(menu).toContain('PredefinedMenuItem::copy');
    expect(menu).toContain('PredefinedMenuItem::paste');
    expect(menu).toContain('ID_ZOOM_IN');
    expect(menu).toContain('ID_ZOOM_OUT');
    expect(menu).toContain('ID_ZOOM_RESET');
    expect(menu).toContain('vibe-native-menu');
    expect(menu).toContain('window.set_zoom(zoom)');

    const notifications = repoSource('apps/desktop/src-tauri/src/notifications.rs');
    expect(notifications).toContain('#[tauri::command]');
    expect(notifications).toContain('pub fn vibe_notify(');
    expect(notifications).toContain('pub fn normalize(');
    expect(notifications).toContain('app.notification()');
    // P6.2 notification copy: Run complete / PR created / Force finished.
    const copy = source('lib/notifications.ts');
    expect(copy).toContain("send('Run complete'");
    expect(copy).toContain("send('PR created'");
    expect(copy).toContain("send('Force finished'");
    expect(copy).not.toContain('Pull request opened');

    const tray = repoSource('apps/desktop/src-tauri/src/tray.rs');
    expect(tray).toContain('TrayIconBuilder');
    expect(tray).toContain('ID_TRAY_OPEN');
    expect(tray).toContain('ID_TRAY_OPEN_FOLDER');
    expect(tray).toContain('ID_TRAY_QUIT');
    expect(tray).toContain('"Open"');
    expect(tray).toContain('"Open Folder…"');
    expect(tray).toContain('"Quit"');
    expect(tray).toContain('menu::dispatch_menu_action(app, menu::ID_OPEN_FOLDER)');
    expect(tray).toContain('TrayIconEvent::Click');
    expect(tray).not.toContain('ID_TRAY_SHOW');
    expect(tray).not.toContain('ID_TRAY_HIDE');
    expect(menu).toContain('pub fn dispatch_menu_action');

    const cargo = repoSource('apps/desktop/src-tauri/Cargo.toml');
    expect(cargo).toContain('"tray-icon"');
    expect(cargo).toContain('tauri-plugin-notification = "2"');
    const capability = repoSource('apps/desktop/src-tauri/capabilities/default.json');
    expect(capability).toContain('"notification:default"');
  });
});
