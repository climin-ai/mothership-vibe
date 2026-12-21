import { Check, Close, Sparkles, Undo } from '@neaticons/react';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';

const WELCOME_SEEN_KEY = 'mothership.vibe-welcome-seen';

/** VB-0: one-time Vibe welcome. Tracked in localStorage per machine. */
export function hasSeenVibeWelcome(): boolean {
  try {
    return localStorage.getItem(WELCOME_SEEN_KEY) === '1';
  } catch {
    return true; // storage refused — never nag
  }
}

export function markVibeWelcomeSeen(): void {
  try {
    localStorage.setItem(WELCOME_SEEN_KEY, '1');
  } catch {
    // storage refused — the welcome simply shows again
  }
}

/**
 * VB-0: the one-time Vibe welcome (vibe.md VB-0 "what the user sees"):
 * explains what Vibe mode does, what it will and will not touch, and that
 * everything can be undone. Shown once, when the first Vibe session opens.
 */
export function VibeWelcomeDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  function close(): void {
    markVibeWelcomeSeen();
    onOpenChange(false);
  }

  return (
    <Dialog open={open} onOpenChange={(next) => (next ? undefined : close())}>
      <DialogContent className="flex max-h-[90dvh] w-[calc(100%-2rem)] max-w-md flex-col gap-4 overflow-y-auto p-4 sm:max-w-md">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2 text-title">
            <Sparkles aria-hidden="true" className="size-4 text-primary-text" />
            Welcome to Vibe mode
          </DialogTitle>
        </DialogHeader>

        <p className="text-body text-muted-foreground">
          Vibe mode builds real changes in your project, one approved step at a
          time. You describe the idea; the plan is shown before anything is
          written.
        </p>

        <ul className="space-y-2 text-ui text-foreground">
          <li className="flex items-start gap-2">
            <Check aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-success-text" />
            <span>Works only inside the folder you opened — nothing else.</span>
          </li>
          <li className="flex items-start gap-2">
            <Check aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-success-text" />
            <span>
              Shows the plan first; code changes only start after you approve it.
            </span>
          </li>
          <li className="flex items-start gap-2">
            <Undo aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-primary-text" />
            <span>
              Everything can be undone — each turn is checkpointed and revertible.
            </span>
          </li>
          <li className="flex items-start gap-2">
            <Close aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-error-text" />
            <span>
              Will not touch files outside the folder, and commands run only
              inside a sandbox.
            </span>
          </li>
        </ul>

        <p className="text-micro text-muted-foreground">
          Grew comfortable with the tools? “Open in Code mode” hands the session
          to the full editor view — history kept.
        </p>

        <div className="flex justify-end">
          <Button type="button" onClick={close}>
            Start with the plan
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}
