import { useMemo, useState } from 'react';
import { Search } from '@neaticons/react';
import { Input } from '@/components/motion/input';
import { SectionHeading } from '@/components/settings/SectionHeading';
import { KbdChord, SettingCard, SettingGroupLabel } from '@/components/settings/SettingsPrimitives';
import { SHORTCUTS as SHORTCUT_DEFS, SHORTCUT_MAP_EXTRAS } from '@/lib/shortcuts';

interface ShortcutRow {
  keys: string;
  action: string;
}

const ALL_SHORTCUTS: ShortcutRow[] = [
  ...SHORTCUT_DEFS.map((shortcut) => ({ keys: shortcut.keys, action: shortcut.label })),
  ...SHORTCUT_MAP_EXTRAS.map((extra) => ({ keys: extra.keys, action: extra.label })),
];

function groupForShortcut(row: ShortcutRow): 'Navigation' | 'Sessions & Workspaces' | 'Composer' {
  const text = `${row.action} ${row.keys}`.toLowerCase();
  if (
    text.includes('send') ||
    text.includes('newline') ||
    text.includes('prompt') ||
    text.includes('stop') ||
    text.includes('mention') ||
    text.includes('command') ||
    text.includes('enter')
  ) {
    return 'Composer';
  }
  if (text.includes('session') || text.includes('chat') || text.includes('folder') || text.includes('tab') || text.includes('1...9')) {
    return 'Sessions & Workspaces';
  }
  return 'Navigation';
}

const GROUP_ORDER = ['Navigation', 'Sessions & Workspaces', 'Composer'] as const;

export function ShortcutsSection() {
  const [query, setQuery] = useState('');

  const grouped = useMemo(() => {
    const needle = query.trim().toLowerCase();
    const filtered =
      needle.length === 0
        ? ALL_SHORTCUTS
        : ALL_SHORTCUTS.filter(
            (row) =>
              row.action.toLowerCase().includes(needle) || row.keys.toLowerCase().includes(needle),
          );
    return GROUP_ORDER.map((title) => ({
      title,
      rows: filtered.filter((row) => groupForShortcut(row) === title),
    })).filter((group) => group.rows.length > 0);
  }, [query]);

  return (
    <div className="flex flex-col gap-5">
      <SectionHeading
        title="Shortcuts"
        description="Keyboard shortcuts across navigation, sessions, and the composer."
      />

      <Input
        type="search"
        value={query}
        onChange={setQuery}
        placeholder="Filter shortcuts…"
        aria-label="Filter shortcuts"
        leftIcon={<Search aria-hidden="true" className="h-3.5 w-3.5" />}
      />

      {grouped.length === 0 ? (
        <SettingCard className="p-6 text-center">
          <p className="text-ui text-muted-foreground">No shortcuts match that filter.</p>
        </SettingCard>
      ) : (
        grouped.map((group) => (
          <div key={group.title} className="flex flex-col gap-2">
            <SettingGroupLabel>{group.title}</SettingGroupLabel>
            <SettingCard className="divide-y divide-border">
              {group.rows.map((shortcut) => (
                <div
                  key={`${shortcut.keys}-${shortcut.action}`}
                  className="flex items-center justify-between gap-4 px-4 py-2.5 transition-colors duration-150 hover:bg-muted/50"
                >
                  <span className="text-ui text-foreground">{shortcut.action}</span>
                  <KbdChord keys={shortcut.keys} />
                </div>
              ))}
            </SettingCard>
          </div>
        ))
      )}
    </div>
  );
}
