import { useEffect, useId, useRef, useState, type FormEvent } from 'react';
import { Close } from '@neaticons/react';
import { Spinner } from '@/components/ui/spinner';
import { ApiClientError, api } from '@/lib/api';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { isVisibleElement } from '@/lib/focus';
import { useWorkspaceStore } from '@/store/workspace-store';

/**
 * Clone GitHub repo modal (DESIGN.md §6.3).
 *
 * Built on the UI SDK dialog: no portal, focus trapped while open, and focus
 * returned to the control that opened it on close.
 */
export function CloneRepoModal() {
  const { cloneModalOpen, setCloneModalOpen, cloneModalTrigger, addWorkspace } =
    useWorkspaceStore();

  const [repoUrl, setRepoUrl] = useState('');
  const [githubPat, setGithubPat] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const urlId = useId();
  const patId = useId();
  const patHelpId = useId();
  const errorId = useId();
  const wasOpenRef = useRef(false);

  useEffect(() => {
    if (cloneModalOpen) {
      wasOpenRef.current = true;
      return;
    }
    if (!wasOpenRef.current) return;
    wasOpenRef.current = false;
    const frame = requestAnimationFrame(() => {
      if (isVisibleElement(cloneModalTrigger)) cloneModalTrigger?.focus();
    });
    return () => cancelAnimationFrame(frame);
  }, [cloneModalOpen, cloneModalTrigger]);

  function reset(): void {
    setRepoUrl('');
    setGithubPat('');
    setError(null);
    setSubmitting(false);
  }

  function handleOpenChange(open: boolean): void {
    if (submitting) return;

    if (!open) {
      reset();
      // The dialog is opened from the store, so it has no trigger of its own.
      cloneModalTrigger?.focus();
    }

    setCloneModalOpen(open);
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>): Promise<void> {
    event.preventDefault();
    if (submitting) return;

    const trimmedUrl = repoUrl.trim();

    if (trimmedUrl.length === 0) {
      setError('Enter a GitHub repository URL.');
      return;
    }

    setSubmitting(true);
    setError(null);

    try {
      const workspace = await api.workspaces.create({
        repo_url: trimmedUrl,
        ...(githubPat.trim() ? { github_pat: githubPat.trim() } : {}),
      });

      addWorkspace(workspace);
      reset();
      setCloneModalOpen(false);
    } catch (caught) {
      setSubmitting(false);

      if (caught instanceof ApiClientError) {
        if (caught.status === 409) {
          setError('That repository is already cloned, or its folder still exists on this server.');
        } else if (caught.status === 502) {
          setError(
            'Could not clone the repository. Check the URL, and add a GitHub access token for private repositories.',
          );
        } else if (caught.status === 400) {
          setError('Enter a GitHub repository URL that starts with https://.');
        } else {
          setError(caught.message);
        }
        return;
      }

      setError('Could not reach the server. Check that it is running and try again.');
    }
  }

  return (
    <Dialog open={cloneModalOpen} onOpenChange={handleOpenChange}>
      <DialogContent
        className="flex max-h-[90dvh] w-[calc(100%-2rem)] max-w-md flex-col gap-0 overflow-y-auto p-0 sm:max-w-md"
        showCloseButton={false}
      >
        <DialogHeader className="flex flex-row items-center justify-between gap-2 border-b border-border px-4 py-3 shrink-0">
          <DialogTitle className="text-title">Clone GitHub Repository</DialogTitle>
          <DialogClose render={<Button variant="ghost" size="icon-sm" aria-label="Close" />}>
            <Close aria-hidden="true" />
          </DialogClose>
        </DialogHeader>

        <form noValidate onSubmit={handleSubmit}>
          <div className="flex flex-col gap-4 px-4 py-4">
            <div className="flex flex-col gap-1.5">
              <label htmlFor={urlId} className="text-ui text-muted-foreground">
                GitHub Repository URL
              </label>
              <Input
                id={urlId}
                type="url"
                inputMode="url"
                autoFocus
                required
                disabled={submitting}
                value={repoUrl}
                onChange={(event) => setRepoUrl(event.target.value)}
                placeholder="https://github.com/owner/repository"
                aria-invalid={Boolean(error)}
                aria-describedby={error ? errorId : undefined}
                className="font-mono text-code"
              />
            </div>

            <div className="flex flex-col gap-1.5">
              <label htmlFor={patId} className="text-ui text-muted-foreground">
                GitHub access token <span className="text-muted-foreground">(optional)</span>
              </label>
              <Input
                id={patId}
                type="password"
                autoComplete="off"
                disabled={submitting}
                value={githubPat}
                onChange={(event) => setGithubPat(event.target.value)}
                placeholder="ghp_…"
                aria-describedby={patHelpId}
                className="font-mono text-code"
              />
              <p id={patHelpId} className="text-micro text-muted-foreground">
                Stored encrypted on the server. Only needed for private repositories.
              </p>
            </div>

            {error ? (
              <p id={errorId} role="alert" className="text-micro text-error-text">
                {error}
              </p>
            ) : null}
          </div>

          <div className="flex items-center justify-end gap-2 border-t border-border bg-sidebar px-4 py-3">
            <Button
              type="button"
              variant="outline"
              disabled={submitting}
              onClick={() => handleOpenChange(false)}
            >
              Cancel
            </Button>

            <Button type="submit" disabled={submitting}>
              {submitting ? (
                <Spinner className="animate-spin" data-icon="inline-start" />
              ) : null}
              {submitting ? 'Cloning…' : 'Clone repository'}
            </Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}
