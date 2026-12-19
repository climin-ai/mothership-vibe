import { useEffect, useState } from 'react';
import { Spinner } from '@/components/ui/spinner';
import type { WorkspaceDto } from '@mothership/shared';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Button } from '@/components/ui/button';
import { toast } from '@/components/ui/toast';
import { useWorkspaceStore } from '@/store/workspace-store';

/**
 * Confirmation for removing a workspace (DESIGN.md §6.6).
 *
 * Soft-deletes the workspace and its sessions; files on disk are never
 * touched.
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
  const [removing, setRemoving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    setRemoving(false);
    setError(null);
  }, [open]);

  if (!workspace) return null;

  async function confirm(): Promise<void> {
    if (!workspace || removing) return;
    setRemoving(true);
    setError(null);
    try {
      await removeWorkspace(workspace.id);
      onOpenChange(false);
    } catch (caught) {
      const message = caught instanceof Error ? caught.message : 'Could not remove this workspace.';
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
          <DialogTitle className="text-title">Remove workspace?</DialogTitle>
        </DialogHeader>

        <p className="text-body text-muted-foreground">
          <span className="font-medium text-foreground">{workspace.name}</span> will be removed from
          Mothership Vibe. Its sessions and history are soft-deleted, and the folder on disk is
          never touched.
        </p>

        {error ? (
          <p role="alert" className="text-micro text-error-text">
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
            className="border-error-border bg-error-bg text-error-text hover:bg-error-border hover:text-error-text"
          >
            {removing ? <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" /> : null}
            <span>{removing ? 'Removing…' : 'Remove workspace'}</span>
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}
