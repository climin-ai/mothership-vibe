import { useCallback } from 'react';
import type { WorkspaceDto } from '@mothership/shared';
import { toast } from '@/components/ui/toast';
import { useAppViewStore } from '@/store/app-view-store';
import { useSessionStore } from '@/store/session-store';
import { useWorkspaceStore } from '@/store/workspace-store';

/**
 * Open Folder flow (DESIGN.md §6.1): native picker → `POST /workspaces` →
 * the workspace appears in the rail and its tab opens → a Code session is
 * started for it (a session tab opens) when a provider is connected.
 *
 * `startCodeSession: false` lets Vibe reuse the same folder step without
 * creating an extra Code session — the caller starts the vibe session.
 */
export interface OpenFolderOptions {
  startCodeSession?: boolean;
}

export function useOpenFolder(): (options?: OpenFolderOptions) => Promise<WorkspaceDto | null> {
  const { openFolder, openFolderBusy } = useWorkspaceStore();
  const { selectedProvider, createSession } = useSessionStore();
  const { goToWorkspace } = useAppViewStore();

  return useCallback(
    async (options: OpenFolderOptions = {}): Promise<WorkspaceDto | null> => {
      if (openFolderBusy) return null;
      const created = await openFolder();
      if (!created) return null;
      // Opening a folder starts work: the Cockpit must not keep the canvas.
      goToWorkspace();

      if (!created.is_git_repo) {
        toast.info(
          'This folder is not a git repository. Force mode and PR shipping need git; the folder still opens as a workspace.',
        );
      }

      if (options.startCodeSession !== false) {
        if (selectedProvider) {
          await createSession(created.id);
        } else {
          toast.info('Connect a provider in Settings to start a session in this workspace.');
        }
      }

      return created;
    },
    [goToWorkspace, openFolder, openFolderBusy, selectedProvider, createSession],
  );
}
