import { createContext, useCallback, useContext, useMemo, useState, type ReactNode } from 'react';

/**
 * Command palette / quick open state (DESIGN.md §5.3).
 *
 * `mode` distinguishes the command palette (`Ctrl+K`, all sections) from quick
 * open (`Ctrl+P`, files in the active workspace). Both render the same overlay.
 */
export type PaletteMode = 'all' | 'files';
export type PaletteScope = 'all' | 'commands' | 'sessions' | 'files';

interface CommandStoreValue {
  open: boolean;
  mode: PaletteMode;
  query: string;
  scope: PaletteScope;
  openPalette: (mode?: PaletteMode) => void;
  closePalette: () => void;
  setQuery: (query: string) => void;
  setScope: (scope: PaletteScope) => void;
}

const CommandStoreContext = createContext<CommandStoreValue | null>(null);

export function CommandProvider({ children }: { children: ReactNode }) {
  const [open, setOpen] = useState(false);
  const [mode, setMode] = useState<PaletteMode>('all');
  const [query, setQuery] = useState('');
  const [scope, setScope] = useState<PaletteScope>('all');

  const openPalette = useCallback((nextMode: PaletteMode = 'all') => {
    setMode(nextMode);
    setScope(nextMode === 'files' ? 'files' : 'all');
    setQuery('');
    setOpen(true);
  }, []);

  const closePalette = useCallback(() => {
    setOpen(false);
    setQuery('');
  }, []);

  const value = useMemo<CommandStoreValue>(
    () => ({
      open,
      mode,
      query,
      scope,
      openPalette,
      closePalette,
      setQuery,
      setScope,
    }),
    [open, mode, query, scope, openPalette, closePalette],
  );

  return <CommandStoreContext.Provider value={value}>{children}</CommandStoreContext.Provider>;
}

export function useCommandStore(): CommandStoreValue {
  const value = useContext(CommandStoreContext);
  if (!value) {
    throw new Error('useCommandStore must be used inside <CommandProvider>');
  }
  return value;
}
