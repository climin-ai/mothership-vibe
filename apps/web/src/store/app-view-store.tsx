import {
  createContext,
  useCallback,
  useContext,
  useMemo,
  useState,
  type ReactNode,
} from 'react';

/**
 * Top-level canvas view (cockpit.md C0 / §7): switches between the Cockpit
 * landing dashboard and the normal Chat/Code workspace canvas without adding
 * a full client router.
 */
export type AppView = 'cockpit' | 'workspace';

interface AppViewStoreValue {
  view: AppView;
  setView: (view: AppView) => void;
  goToCockpit: () => void;
  goToWorkspace: () => void;
}

const AppViewStoreContext = createContext<AppViewStoreValue | null>(null);

export function AppViewProvider({
  children,
  initialView = 'cockpit',
}: {
  children: ReactNode;
  initialView?: AppView;
}) {
  const [view, setViewState] = useState<AppView>(initialView);

  const setView = useCallback((next: AppView) => {
    setViewState(next);
  }, []);

  const goToCockpit = useCallback(() => {
    setViewState('cockpit');
  }, []);

  const goToWorkspace = useCallback(() => {
    setViewState('workspace');
  }, []);

  const value = useMemo<AppViewStoreValue>(
    () => ({ view, setView, goToCockpit, goToWorkspace }),
    [view, setView, goToCockpit, goToWorkspace],
  );

  return <AppViewStoreContext.Provider value={value}>{children}</AppViewStoreContext.Provider>;
}

export function useAppViewStore(): AppViewStoreValue {
  const value = useContext(AppViewStoreContext);
  if (!value) {
    throw new Error('useAppViewStore must be used inside <AppViewProvider>');
  }
  return value;
}
