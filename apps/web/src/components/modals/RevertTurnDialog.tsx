import { useEffect, useState, type ReactNode } from 'react';
import { Spinner } from '@/components/ui/spinner';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { toast } from '@/components/ui/toast';
import { api, type RevertTurnResult } from '@/lib/api';
import { revertErrorMessage, revertTurnPayload, type TurnSnapshotInfo } from '@/lib/diff-review';

/**
 * P2.10 — confirmation for **Revert this turn** (DESIGN.md §5.4, PRD.md Flow 7).
 *
 * Restores the workspace's working tree and index to the pre-turn snapshot
 * captured before the turn ran. The server is the source of truth: it refuses
 * (409) when HEAD moved, a newer turn exists, the snapshot was already
 * reverted, or the snapshot objects are missing — the dialog shows that message
 * inline (`role="alert"`) and stays open so the user can cancel or retry.
 *
 * States (DESIGN.md §5.4):
 *   - default: open, focus trapped, Escape closes, focus returns to the opener;
 *   - loading: confirm button shows a spinner, both buttons disabled and
 *     repeat submits are blocked, Escape/backdrop close is ignored;
 *   - error: inline `role="alert"` in the body, dialog stays open.
 */
export interface RevertTurnDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  workspaceId: string | null;
  info: TurnSnapshotInfo | null;
  /** Files the turn changed (for the confirmation copy), when known. */
  filesChanged?: number;
  additions?: number;
  deletions?: number;
  /** Called after a successful revert with the server's answer. */
  onReverted?: (result: RevertTurnResult) => void;
}

/** The dialog's visible body, split out so every state is render-testable. */
export function RevertTurnDialogBody({
  reverting,
  error,
  info,
  filesChanged,
  additions,
  deletions,
  onCancel,
  onConfirm,
  heading,
}: {
  reverting: boolean;
  error: string | null;
  info: TurnSnapshotInfo | null;
  filesChanged?: number;
  additions?: number;
  deletions?: number;
  onCancel: () => void;
  onConfirm: () => void;
  /** Header content; the dialog passes the accessible DialogTitle. */
  heading?: ReactNode;
}) {
  const alreadyReverted = Boolean(info?.revertedAt);
  const fileCount = filesChanged ?? 0;
  const hasCounts = additions !== undefined || deletions !== undefined;

  return (
    <>
      {heading ?? (
        <DialogHeader className="border-b border-border px-4 py-3">
          <h2 className="text-title">Revert this turn?</h2>
        </DialogHeader>
      )}

      <div className="min-h-0 flex-1 overflow-y-auto px-4 py-3">
        <p className="text-body text-muted-foreground">
          This restores the working tree and index to the state before this turn
          {fileCount > 0 ? (
            <>
              {' '}
              and reverts{' '}
              <span className="font-medium text-foreground">
                {fileCount} {fileCount === 1 ? 'file' : 'files'}
              </span>{' '}
              changed by it
            </>
          ) : null}
          .{' '}
          {hasCounts ? (
            <span className="font-mono text-code">
              {additions !== undefined ? (
                <span className="text-success-text">+{additions}</span>
              ) : null}
              {additions !== undefined && deletions !== undefined ? ' ' : null}
              {deletions !== undefined ? (
                <span className="text-primary-text">−{deletions}</span>
              ) : null}
              .{' '}
            </span>
          ) : null}
          Any edits made since the snapshot was taken will be lost. This cannot be undone.
        </p>

        {alreadyReverted ? (
          <p
            role="status"
            className="mt-3 rounded-md border border-border bg-muted px-2.5 py-2 text-ui text-muted-foreground"
          >
            This turn was already reverted.
          </p>
        ) : null}

        {error ? (
          <p
            role="alert"
            className="mt-3 break-words rounded-md border border-error-border bg-error-bg px-2.5 py-2 text-ui text-error-text"
          >
            {error}
          </p>
        ) : null}
      </div>

      <div className="flex justify-end gap-2 border-t border-border bg-sidebar px-4 py-3">
        <Button type="button" variant="outline" disabled={reverting} onClick={onCancel}>
          <span>Cancel</span>
        </Button>
        <Button
          type="button"
          variant="destructive"
          disabled={reverting || alreadyReverted || !info}
          aria-busy={reverting || undefined}
          onClick={onConfirm}
        >
          {reverting ? <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" /> : null}
          <span>{reverting ? 'Reverting…' : 'Revert turn'}</span>
        </Button>
      </div>
    </>
  );
}

export function RevertTurnDialog({
  open,
  onOpenChange,
  workspaceId,
  info,
  filesChanged,
  additions,
  deletions,
  onReverted,
}: RevertTurnDialogProps) {
  const [reverting, setReverting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    setReverting(false);
    setError(null);
  }, [open, info?.turnSnapshotId]);

  async function confirm(): Promise<void> {
    if (!workspaceId || !info || reverting) return;
    if (info.revertedAt) {
      setError('This turn was already reverted.');
      return;
    }
    setReverting(true);
    setError(null);
    try {
      const result = await api.workspaces.revertTurn(
        workspaceId,
        revertTurnPayload(info.turnSnapshotId),
      );
      onReverted?.(result);
      toast.success('Turn reverted. Files restored to before this turn.');
      onOpenChange(false);
    } catch (caught) {
      // The dialog stays open so the user can read the reason and retry.
      const message = revertErrorMessage(caught);
      setError(message);
      toast.error(message);
    } finally {
      setReverting(false);
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        // While the revert is in flight the dialog cannot be dismissed.
        if (reverting) return;
        onOpenChange(next);
      }}
    >
      <DialogContent className="flex max-h-[90dvh] w-[calc(100%-2rem)] max-w-md flex-col gap-0 overflow-hidden rounded-2xl border border-border bg-popover p-0 shadow-dialog shadow-highlight sm:max-w-md">
        <RevertTurnDialogBody
          reverting={reverting}
          error={error}
          info={info}
          filesChanged={filesChanged}
          additions={additions}
          deletions={deletions}
          onCancel={() => {
            if (reverting) return;
            onOpenChange(false);
          }}
          onConfirm={() => void confirm()}
          heading={
            <DialogHeader className="border-b border-border px-4 py-3">
              <DialogTitle className="text-title">Revert this turn?</DialogTitle>
            </DialogHeader>
          }
        />
      </DialogContent>
    </Dialog>
  );
}
