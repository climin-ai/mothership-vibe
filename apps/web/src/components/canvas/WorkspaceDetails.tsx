import { useState } from 'react';
import { FolderOpen } from '@neaticons/react';
import { Spinner } from '@/components/ui/spinner';
import { Button } from '@/components/ui/button';
import { useOpenFolder } from '@/hooks/use-open-folder';
import { useSessionStore } from '@/store/session-store';
import { useWorkspaceStore } from '@/store/workspace-store';

/**
 * Canvas empty states (DESIGN.md §5.13 / §6.1): open a folder, or start a
 * session in the open project. Everything else lives in the sidebar.
 */
export function WorkspaceDetails() {
  const { activeWorkspace } = useWorkspaceStore();
  const { selectedProvider, createSession } = useSessionStore();
  const openFolder = useOpenFolder();
  const [creating, setCreating] = useState(false);

  async function handleNewSession(): Promise<void> {
    if (creating || !selectedProvider) return;
    setCreating(true);
    try {
      await createSession();
    } finally {
      setCreating(false);
    }
  }

  if (!activeWorkspace) {
    return (
      <div className="flex min-h-0 flex-1 flex-col items-center justify-center overflow-y-auto px-6 py-10">
        <div className="flex max-w-md flex-col items-center gap-3 text-center">
          <span
            aria-hidden="true"
            className="grid h-10 w-10 place-items-center rounded-lg border border-border bg-muted text-muted-foreground"
          >
            <FolderOpen className="h-4 w-4" />
          </span>
          <h1 className="text-display text-foreground">No folder open</h1>
          <p className="text-body text-muted-foreground">
            Open a folder to start working with the agent.
          </p>
          <Button type="button" className="mt-1" onClick={() => void openFolder()}>
            <FolderOpen aria-hidden="true" className="h-3.5 w-3.5" />
            <span>Open folder</span>
          </Button>
        </div>
      </div>
    );
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col items-center justify-center overflow-y-auto px-6 py-10">
      <div className="flex max-w-md flex-col items-center gap-2 text-center">
        <h1 className="text-display text-foreground">{activeWorkspace.name}</h1>
        <p
          className="max-w-full break-all font-mono text-code text-muted-foreground"
          title={activeWorkspace.local_path}
        >
          {activeWorkspace.local_path}
        </p>
        {selectedProvider ? (
          <Button
            type="button"
            className="mt-3"
            onClick={() => void handleNewSession()}
            disabled={creating}
          >
            {creating ? (
              <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
            ) : null}
            <span>{creating ? 'Starting…' : 'New session'}</span>
          </Button>
        ) : (
          <p className="mt-3 text-ui text-muted-foreground">
            Add an AI provider in Settings to start a session.
          </p>
        )}
      </div>
    </div>
  );
}
