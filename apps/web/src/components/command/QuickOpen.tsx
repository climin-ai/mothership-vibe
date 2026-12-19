import { PaletteOverlay } from '@/components/command/CommandPalette';
import { useCommandStore } from '@/store/command-store';

/**
 * Quick open (`Ctrl+P`, DESIGN.md §5.3): the same palette overlay in files
 * mode, searching files in the active workspace. With no workspace it shows
 * `Open a folder to search files`.
 */
export function QuickOpen() {
  const { open, mode, closePalette } = useCommandStore();
  if (!open || mode !== 'files') return null;
  return <PaletteOverlay mode="files" onClose={closePalette} />;
}
