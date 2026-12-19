import { useEffect, useId, useState } from 'react';
import { CircleNotch } from '@phosphor-icons/react';
import type { WorkspaceDto } from '@mothership/shared';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Button } from '@/components/ui/button';
import { toast } from '@/components/ui/toast';
import { useWorkspaceStore } from '@/store/workspace-store';

/**
 * G5 — confirmation for removing a cloned repository workspace.
 *
 * Soft-deletes the workspace and its sessions; the optional checkbox also
 * purges `/workspaces/<slug>` on the VPS.
 */
export function RemoveWorkspaceDialog({
  workspace,
  open,
  onOpenChange,
}: {
  workspace: WorkspaceDto | null;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const { removeWorkspace } = useWorkspaceStore();
  const [purgeFiles, setPurgeFiles] = useState(false);
  const [removing, setRemoving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const checkboxId = useId();

  useEffect(() => {
    if (!open) return;
    setPurgeFiles(false);
    setRemoving(false);
    setError(null);
  }, [open]);

  if (!workspace) return null;

  async function confirm(): Promise<void> {
    if (!workspace || removing) return;
    setRemoving(true);
    setError(null);
    try {
      await removeWorkspace(workspace.id, purgeFiles);
      onOpenChange(false);
    } catch (caught) {
      const message =
        caught instanceof Error ? caught.message : 'Could not remove this repository.';
      setError(message);
      toast.error(message);
    } finally {
      setRemoving(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={(next) => !removing && onOpenChange(next)}>
      <DialogContent className="flex max-h-[90dvh] w-[calc(100%-2rem)] max-w-md flex-col gap-4 overflow-y-auto p-4 sm:max-w-md">
        <DialogHeader>
          <DialogTitle className="text-section-title">Remove repository?</DialogTitle>
        </DialogHeader>

        <p className="text-body text-ink-secondary">
          <span className="font-medium text-ink">{workspace.name}</span> will be removed from
          Mothership Code. Its sessions and history are hidden, not erased.
        </p>

        <label htmlFor={checkboxId} className="flex items-start gap-2 text-ui text-ink-secondary">
          <input
            id={checkboxId}
            type="checkbox"
            checked={purgeFiles}
            disabled={removing}
            onChange={(event) => setPurgeFiles(event.target.checked)}
            className="mt-0.5 h-3.5 w-3.5 rounded border border-input-border bg-background accent-cherry"
          />
          <span>Also delete the repository files from the server</span>
        </label>

        {error ? (
          <p role="alert" className="text-micro text-crimson-text">
            {error}
          </p>
        ) : null}

        <div className="flex justify-end gap-2">
          <Button
            type="button"
            variant="outline"
            disabled={removing}
            onClick={() => onOpenChange(false)}
          >
            Cancel
          </Button>
          <Button
            type="button"
            disabled={removing}
            onClick={() => void confirm()}
            className="border-crimson-border bg-crimson-bg text-crimson-text hover:bg-crimson-border hover:text-crimson-text"
          >
            {removing ? (
              <CircleNotch aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
            ) : null}
            <span>{removing ? 'Removing…' : 'Remove Repo'}</span>
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}
