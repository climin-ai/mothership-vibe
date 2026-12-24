/**
 * Single source of truth for SettingsDialog section IDs and labels
 * (cockpit.md C0 / §14). Shared by `workspace-store`, `SettingsDialog`,
 * `CockpitPage`, and tests so section IDs cannot drift.
 */
export type SettingsSection =
  | 'preferences'
  | 'appearance'
  | 'shortcuts'
  | 'providers'
  | 'models'
  | 'roles'
  | 'projects'
  | 'server'
  | 'security'
  | 'usage'
  | 'about';

export const SETTINGS_SECTIONS: ReadonlyArray<{ id: SettingsSection; label: string }> = [
  { id: 'preferences', label: 'General' },
  { id: 'appearance', label: 'Appearance' },
  { id: 'shortcuts', label: 'Shortcuts' },
  { id: 'providers', label: 'AI providers' },
  { id: 'models', label: 'Models' },
  { id: 'roles', label: 'Model roles' },
  { id: 'projects', label: 'Projects' },
  { id: 'server', label: 'Commands' },
  { id: 'security', label: 'Security' },
  { id: 'usage', label: 'Usage' },
  { id: 'about', label: 'About' },
] as const;

export const SETTINGS_SECTION_GROUPS: ReadonlyArray<ReadonlyArray<SettingsSection>> = [
  ['preferences', 'appearance', 'shortcuts'],
  ['providers', 'models', 'roles'],
  ['projects', 'server', 'security', 'usage'],
  ['about'],
];

export function isSettingsSection(value: unknown): value is SettingsSection {
  return (
    typeof value === 'string' && SETTINGS_SECTIONS.some((section) => section.id === value)
  );
}
