import { useState } from 'react';
import { FolderOpen } from '@neaticons/react';
import { Button } from '@/components/ui/button';
import { Spinner } from '@/components/ui/spinner';
import { cn } from '@/lib/utils';
import type { WorkspaceDto } from '@mothership/shared';

const FOCUS_RING =
  'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring';

export interface FolderPickerProps {
  /** Recent workspaces (newest first), from the workspace store. */
  workspaces: WorkspaceDto[];
  /** The active workspace, pre-highlighted and skipped in the list. */
  activeWorkspaceId?: string | null;
  /** Which mode's start opened the step (same panel; wording only). */
  mode?: 'code' | 'vibe';
  /** Native open-folder flow in flight. */
  openBusy?: boolean;
  /** A recent workspace was chosen (or its first code session is starting). */
  onPickExisting: (workspaceId: string) => void;
  /** "Open folder…" — the native pick_folder flow. */
  onOpenFolder: () => void;
  /** Back to the Cockpit cards. */
  onCancel: () => void;
}

/**
 * The Code and Vibe cards' folder step (cockpit.md C1/C3 / §7.2): recent
 * workspaces plus the native `Open folder…` flow. Nothing is created until a
 * folder is chosen; cancelling returns to the Cockpit cards.
 */
export function FolderPicker({
  workspaces,
  activeWorkspaceId = null,
  mode = 'code',
  openBusy = false,
  onPickExisting,
  onOpenFolder,
  onCancel,
}: FolderPickerProps) {
  const [pickingId, setPickingId] = useState<string | null>(null);
  const recent = workspaces.filter((workspace) => workspace.id !== activeWorkspaceId);
  const isVibe = mode === 'vibe';

  const pick = (id: string) => {
    setPickingId(id);
    onPickExisting(id);
  };

  return (
    <div
      data-cockpit-folder-picker
      className="mx-auto flex w-full max-w-xl flex-col gap-4 rounded-xl border border-border bg-card p-5 shadow-highlight"
      aria-label={isVibe ? 'Open a folder for Vibe' : 'Open a folder to code in'}
    >
      <div className="flex items-center gap-2">
        <span
          aria-hidden="true"
          className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border border-border bg-primary-surface text-primary-text"
        >
          <FolderOpen className="h-4 w-4" />
        </span>
        <div className="min-w-0">
          <h2 className="text-title font-semibold text-foreground">Open a folder</h2>
          <p className="mt-0.5 text-micro text-muted-foreground">
            {isVibe
              ? 'Vibe mode works inside one folder. Pick a recent one or open another.'
              : 'Code mode works inside one folder. Pick a recent one or open another.'}
          </p>
        </div>
      </div>

      {recent.length > 0 ? (
        <ul aria-label="Recent workspaces" className="flex max-h-64 flex-col gap-1 overflow-y-auto overscroll-contain">
          {recent.map((workspace) => (
            <li key={workspace.id}>
              <button
                type="button"
                disabled={openBusy || pickingId !== null}
                aria-busy={pickingId === workspace.id || undefined}
                onClick={() => pick(workspace.id)}
                className={cn(
                  'flex w-full items-center gap-2 rounded-lg border border-transparent px-2.5 py-2 text-start text-ui transition-colors duration-150 hover:border-border hover:bg-muted disabled:cursor-not-allowed disabled:opacity-60',
                  FOCUS_RING,
                )}
              >
                {pickingId === workspace.id ? (
                  <Spinner
                    aria-hidden="true"
                    className="h-3.5 w-3.5 shrink-0 animate-spin text-muted-foreground"
                  />
                ) : null}
                <span dir="auto" title={workspace.name} className="min-w-0 flex-1 truncate font-medium text-foreground">
                  {workspace.name}
                </span>
                <span
                  dir="ltr"
                  className="min-w-0 max-w-[50%] flex-1 truncate text-micro text-muted-foreground"
                >
                  {workspace.local_path}
                </span>
              </button>
            </li>
          ))}
        </ul>
      ) : (
        <p className="text-ui text-muted-foreground" data-cockpit-folder-empty>
          No recent workspaces yet.
        </p>
      )}

      <div className="flex items-center justify-between gap-2">
        <Button
          type="button"
          variant="ghost"
          size="sm"
          disabled={openBusy || pickingId !== null}
          onClick={onCancel}
        >
          Cancel
        </Button>
        <Button
          type="button"
          variant="default"
          size="sm"
          aria-busy={openBusy || undefined}
          disabled={openBusy || pickingId !== null}
          onClick={onOpenFolder}
          className="justify-center"
        >
          {openBusy ? (
            <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
          ) : (
            <FolderOpen aria-hidden="true" />
          )}
          <span>Open folder…</span>
        </Button>
      </div>
    </div>
  );
}
