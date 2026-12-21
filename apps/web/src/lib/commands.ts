import type { WorkspaceDto } from '@mothership/shared';
import { shortcutKeys } from './shortcuts';

/**
 * Command palette catalogue (DESIGN.md §5.3).
 *
 * Pure builders keep the palette component presentational and let the command
 * list, disabled reasons and filtering be unit-tested without a DOM.
 */
export type CommandGroup = 'Commands' | 'Sessions' | 'Workspaces' | 'Files' | 'Models';

export type CommandIcon =
  | 'home'
  | 'plus'
  | 'chat'
  | 'folder'
  | 'sidebar'
  | 'inspector'
  | 'theme'
  | 'next'
  | 'force'
  | 'compact'
  | 'export'
  | 'settings'
  | 'session'
  | 'workspace'
  | 'file'
  | 'model';

export interface CommandItem {
  id: string;
  group: CommandGroup;
  label: string;
  description?: string;
  shortcut?: string;
  icon: CommandIcon;
  disabled?: boolean;
  run: () => void;
}

export interface CommandActions {
  goToCockpit: () => void;
  newSession: () => void;
  newChat: () => void;
  openFolder: () => void;
  toggleRail: () => void;
  toggleInspector: () => void;
  switchTheme: () => void;
  runNext: () => void;
  launchForce: () => void;
  compact: () => void;
  exportMarkdown: () => void;
  openSettings: () => void;
}

export interface CommandContext {
  actions: CommandActions;
  activeWorkspace: WorkspaceDto | null;
  hasProvider: boolean;
  hasActiveSession: boolean;
  hasNextSlice: boolean;
  planLoaded: boolean;
  isGitRepo: boolean;
}

export function buildCommands(ctx: CommandContext): CommandItem[] {
  const { actions } = ctx;
  const command = (
    id: string,
    label: string,
    icon: CommandIcon,
    shortcutId: Parameters<typeof shortcutKeys>[0] | null,
    run: () => void,
    disabledReason?: string,
  ): CommandItem => ({
    id,
    group: 'Commands',
    label,
    icon,
    ...(shortcutId ? { shortcut: shortcutKeys(shortcutId) } : {}),
    ...(disabledReason ? { disabled: true, description: disabledReason } : {}),
    run,
  });

  const noWorkspace = ctx.activeWorkspace ? undefined : 'Open a folder first';
  const noProvider = ctx.hasProvider ? undefined : 'Connect a provider first';
  const noSession = ctx.hasActiveSession ? undefined : 'No active session';
  const nextReason = !ctx.activeWorkspace
    ? 'Open a folder first'
    : !ctx.planLoaded
      ? 'Reading PLAN.md…'
      : !ctx.hasNextSlice
        ? 'No PLAN.md task to run'
        : undefined;
  const forceReason = !ctx.activeWorkspace
    ? 'Open a folder first'
    : !ctx.isGitRepo
      ? 'Force mode needs a git repository'
      : undefined;

  return [
    command('go-to-cockpit', 'Go to Cockpit', 'home', null, actions.goToCockpit),
    command(
      'new-session',
      'New session',
      'plus',
      'newSession',
      actions.newSession,
      noWorkspace ?? noProvider,
    ),
    command('new-chat', 'New chat', 'chat', 'newChat', actions.newChat, noProvider),
    command('open-folder', 'Open folder', 'folder', null, actions.openFolder),
    command('toggle-sidebar', 'Toggle sidebar', 'sidebar', 'toggleRail', actions.toggleRail),
    command(
      'toggle-inspector',
      'Toggle inspector',
      'inspector',
      'toggleInspector',
      actions.toggleInspector,
    ),
    command('switch-theme', 'Switch theme', 'theme', null, actions.switchTheme),
    command('run-next', 'Run /next', 'next', null, actions.runNext, nextReason),
    command('launch-force', 'Launch Force', 'force', null, actions.launchForce, forceReason),
    command('compact-session', 'Compact session', 'compact', null, actions.compact, noSession),
    command('export-md', 'Export .md', 'export', null, actions.exportMarkdown, noSession),
    command('open-settings', 'Open settings', 'settings', 'openSettings', actions.openSettings),
  ];
}

/** Case-insensitive substring match over the label and description. */
export function matchesQuery(query: string, ...fields: Array<string | undefined>): boolean {
  const needle = query.trim().toLowerCase();
  if (needle.length === 0) return true;
  return fields.some((field) => (field ?? '').toLowerCase().includes(needle));
}

export function filterCommands(commands: CommandItem[], query: string): CommandItem[] {
  return commands.filter((item) => matchesQuery(query, item.label, item.description));
}

/** Build workspace-switch items for the palette's Workspaces section. */
export function buildWorkspaceItems(
  workspaces: WorkspaceDto[],
  selectWorkspace: (id: string) => void,
): CommandItem[] {
  return workspaces.map((workspace) => ({
    id: `workspace-${workspace.id}`,
    group: 'Workspaces',
    label: workspace.name,
    description: workspace.local_path,
    icon: 'workspace',
    run: () => selectWorkspace(workspace.id),
  }));
}

/** Sections in display order; empty sections are dropped. */
export const PALETTE_SECTION_ORDER: readonly CommandGroup[] = [
  'Commands',
  'Sessions',
  'Workspaces',
  'Files',
  'Models',
];

export function groupCommands(
  items: CommandItem[],
): Array<{ group: CommandGroup; items: CommandItem[] }> {
  const sections: Array<{ group: CommandGroup; items: CommandItem[] }> = [];
  for (const group of PALETTE_SECTION_ORDER) {
    const groupItems = items.filter((item) => item.group === group);
    if (groupItems.length > 0) sections.push({ group, items: groupItems });
  }
  return sections;
}
