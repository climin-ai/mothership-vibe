import fs from 'node:fs';
import path from 'node:path';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { notifyDesktop } from '../desktop';
import { notificationsEnabled, notifyRunComplete } from '../notifications';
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

  it('respects the Desktop notifications preference', async () => {
    const invoke = vi.fn().mockResolvedValue(undefined);
    installTauri(invoke);
    setPreferences({ notifications: false });
    expect(notificationsEnabled()).toBe(false);
    await notifyRunComplete('Fix retry');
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
  const settings = [
    source('components/settings/SettingsDialog.tsx'),
    source('components/settings/SecuritySection.tsx'),
    source('components/settings/CommandsSection.tsx'),
    source('components/settings/GeneralSection.tsx'),
  ].join('\n');

  it('has a dedicated Security section separate from Commands', () => {
    const sections = source('lib/settings-sections.ts');
    expect(sections).toContain("{ id: 'security', label: 'Security' }");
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
    expect(settings).toContain('title="Commands"');
    expect(settings).toContain('label="Desktop notifications"');
    expect(settings).toContain('setPreferences({ notifications: checked })');
    // Native Help → About lands on the About section.
    expect(settings).toContain("window.addEventListener('vibe:settings-section', onSection)");
  });

  it('fires run-complete notifications and keeps PR notifications out of the UI', () => {
    const workspace = source('components/canvas/AgentWorkspace.tsx');
    expect(workspace).toContain("import { notifyRunComplete } from '@/lib/notifications'");
    expect(workspace).toContain("void notifyRunComplete(activeSession?.title, status === 'error')");
    expect(workspace).toContain(
      "const wasActive = previous === 'streaming' || previous === 'submitted'",
    );
    // PR shipping UI is gone from DiffViewerCard; nothing in components imports notifyPRCreated.
    const diff = source('components/canvas/DiffViewerCard.tsx');
    expect(diff).not.toContain('notifyPRCreated');
    const componentsDir = path.join(srcRoot, 'components');
    const componentFiles: string[] = [];
    const walk = (dir: string) => {
      for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
        const full = path.join(dir, entry.name);
        if (entry.isDirectory()) walk(full);
        else if (/\.(ts|tsx)$/.test(entry.name)) componentFiles.push(full);
      }
    };
    walk(componentsDir);
    for (const file of componentFiles) {
      expect(fs.readFileSync(file, 'utf8'), file).not.toContain('notifyPRCreated');
    }
    // PR notifications were removed along with the PR shipping UI.
    expect(source('lib/notifications.ts')).not.toContain('notifyPRCreated');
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

  it('Rust shell exposes the tray and notification command with no native menubar', () => {
    const main = repoSource('apps/desktop/src-tauri/src/main.rs');
    expect(main).toContain('mod menu;');
    expect(main).toContain('mod notifications;');
    expect(main).toContain('mod tray;');
    expect(main).toContain('tauri_plugin_notification::init()');
    // No in-window GTK menubar: the Vibe Shell header is the only chrome.
    expect(main).not.toContain('menu::build_menu(');
    expect(main).not.toContain('app.set_menu(');
    expect(main).toContain('tray::build_tray(');
    expect(main).toContain('notifications::vibe_notify');

    const menu = repoSource('apps/desktop/src-tauri/src/menu.rs');
    expect(menu).not.toContain('pub fn build_menu');
    for (const label of ['"File"', '"Edit"', '"View"', '"Window"', '"Help"']) {
      expect(menu).not.toContain(label);
    }
    expect(menu).toContain('ID_ZOOM_IN');
    expect(menu).toContain('ID_ZOOM_OUT');
    expect(menu).toContain('ID_ZOOM_RESET');
    expect(menu).toContain('vibe-native-menu');
    expect(menu).toContain('window.set_zoom(zoom)');

    const config = repoSource('apps/desktop/src-tauri/tauri.conf.json');
    expect(config).toContain('"decorations": false');
    expect(config).toContain('"transparent": true');

    const notifications = repoSource('apps/desktop/src-tauri/src/notifications.rs');
    expect(notifications).toContain('#[tauri::command]');
    expect(notifications).toContain('pub fn vibe_notify(');
    expect(notifications).toContain('pub fn normalize(');
    expect(notifications).toContain('app.notification()');
    // P6.2 notification copy: Run complete / Force finished.
    const copy = source('lib/notifications.ts');
    expect(copy).toContain("send('Run complete'");
    expect(copy).toContain("send('Force finished'");
    expect(copy).not.toContain('Pull request opened');
    expect(copy).not.toContain('PR created');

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
