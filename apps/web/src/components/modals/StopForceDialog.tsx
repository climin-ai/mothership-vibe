import { useEffect, useState } from 'react';
import { Spinner } from '@/components/ui/spinner';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { forceErrorMessage, forceMemberStatusLabel, isTerminalMemberStatus } from '@/lib/force-ui';
import { useForceStore } from '@/store/force-store';

/**
 * P5.7 — confirm **Stop force** (DESIGN.md §6.4, §6.6): `max-w-md`, names the
 * run, lists the members that are still active, `Cancel` + destructive
 * `Stop force`. Loading shows a spinner and blocks dismissal; a failed stop
 * shows the reason inline (`role="alert"`) and keeps the dialog open.
 */
export function StopForceDialog() {
  const { run, activeRun, stopDialogOpen, closeStopDialog, stopRun } = useForceStore();
  const target = activeRun ?? run;
  const [stopping, setStopping] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!stopDialogOpen) return;
    setStopping(false);
    setError(null);
  }, [stopDialogOpen, target?.id]);

  const activeMembers = (target?.members ?? []).filter(
    (member) => !isTerminalMemberStatus(member.status),
  );

  async function confirm(): Promise<void> {
    if (!target || stopping) return;
    setStopping(true);
    setError(null);
    try {
      await stopRun(target.id);
      closeStopDialog();
    } catch (caught) {
      setError(forceErrorMessage(caught, 'Could not stop the Force run.'));
    } finally {
      setStopping(false);
    }
  }

  return (
    <Dialog
      open={stopDialogOpen && target !== null}
      onOpenChange={(next) => {
        if (stopping) return;
        if (!next) closeStopDialog();
      }}
    >
      <DialogContent className="flex max-h-[90dvh] w-[calc(100%-2rem)] max-w-md flex-col gap-0 overflow-hidden rounded-2xl border border-border bg-popover p-0 shadow-dialog shadow-highlight sm:max-w-md">
        <DialogHeader className="border-b border-border px-4 py-3">
          <DialogTitle className="text-title">Stop force?</DialogTitle>
        </DialogHeader>

        <div className="min-h-0 flex-1 overflow-y-auto px-4 py-3">
          <p className="text-body text-muted-foreground">
            Stopping{' '}
            <span className="font-medium text-foreground">{target?.title ?? 'this Force run'}</span>{' '}
            cancels every running private and the captain. Partial work already committed on the
            private branches is kept for review.
          </p>

          {activeMembers.length > 0 ? (
            <ul aria-label="Active members" className="mt-3 space-y-1">
              {activeMembers.map((member) => (
                <li
                  key={member.id}
                  className="flex items-center justify-between gap-2 rounded-md border border-border bg-card px-2.5 py-1.5 text-ui"
                >
                  <span className="min-w-0 truncate font-medium text-foreground">
                    {member.name}
                  </span>
                  <span className="shrink-0 font-mono text-micro text-muted-foreground">
                    {forceMemberStatusLabel(member.status)}
                  </span>
                </li>
              ))}
            </ul>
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
          <Button type="button" variant="outline" disabled={stopping} onClick={closeStopDialog}>
            <span>Cancel</span>
          </Button>
          <Button
            type="button"
            variant="destructive"
            disabled={stopping || !target}
            aria-busy={stopping || undefined}
            onClick={() => void confirm()}
          >
            {stopping ? <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" /> : null}
            <span>{stopping ? 'Stopping…' : 'Stop force'}</span>
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}
