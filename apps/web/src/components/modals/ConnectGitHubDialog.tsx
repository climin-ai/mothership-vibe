import { useCallback, useEffect, useRef, useState } from 'react';
import { Check, Copy, GitBranch, Shield } from '@neaticons/react';
import type { GitHubDeviceStart } from '@mothership/shared';
import { ApiClientError, api } from '@/lib/api';
import { openExternal } from '@/lib/desktop';
import { cn } from '@/lib/utils';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Spinner } from '@/components/ui/spinner';
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';

export interface ConnectGitHubDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  workspaceId: string;
  workspaceName?: string;
  /** Called after the device flow or PAT saves a token on the workspace. */
  onConnected: () => void | Promise<void>;
}

type Phase = 'idle' | 'starting' | 'waiting' | 'authorized' | 'expired' | 'error';

function errorText(caught: unknown, fallback: string): string {
  return caught instanceof ApiClientError
    ? caught.message
    : caught instanceof Error && caught.message.trim().length > 0
      ? caught.message
      : fallback;
}

/**
 * VB-7 "Connect GitHub" (docs/API.md §5.17–5.18): starts GitHub's OAuth
 * device flow, shows the one-time code, opens the verification page in the
 * browser (Rust `open_external`), and polls until authorized. The token is
 * stored encrypted by Go and never returned to the UI. A personal-access-token
 * fallback stays available for developers.
 */
export function ConnectGitHubDialog({
  open,
  onOpenChange,
  workspaceId,
  workspaceName,
  onConnected,
}: ConnectGitHubDialogProps) {
  const [phase, setPhase] = useState<Phase>('idle');
  const [device, setDevice] = useState<GitHubDeviceStart | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [startNonce, setStartNonce] = useState(0);
  const [copied, setCopied] = useState(false);
  const [patOpen, setPatOpen] = useState(false);
  const [patValue, setPatValue] = useState('');
  const [patBusy, setPatBusy] = useState(false);
  const [patError, setPatError] = useState<string | null>(null);
  const onConnectedRef = useRef(onConnected);
  onConnectedRef.current = onConnected;

  // Reset state when the dialog closes; a token or PAT never lingers in memory.
  useEffect(() => {
    if (open) return;
    setPhase('idle');
    setDevice(null);
    setError(null);
    setCopied(false);
    setPatOpen(false);
    setPatValue('');
    setPatBusy(false);
    setPatError(null);
  }, [open]);

  // Start a fresh device flow whenever the dialog opens or the user retries.
  useEffect(() => {
    if (!open) return;
    let cancelled = false;
    setPhase('starting');
    setError(null);
    setDevice(null);
    setCopied(false);
    void (async () => {
      try {
        const start = await api.workspaces.githubDeviceStart(workspaceId);
        if (cancelled) return;
        setDevice(start);
        setPhase('waiting');
        // Rust opens the default browser; a failed open still leaves the code
        // and "Open GitHub" button usable.
        void openExternal(start.verification_uri).catch(() => {});
      } catch (caught) {
        if (cancelled) return;
        setPhase('error');
        setError(errorText(caught, 'Could not start GitHub login.'));
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [open, workspaceId, startNonce]);

  // Poll for authorization at the interval GitHub returned.
  useEffect(() => {
    if (!open || !device || phase !== 'waiting') return;
    let cancelled = false;
    let timer: number | null = null;
    const intervalMs = Math.max(1, device.interval) * 1000;
    const poll = async (): Promise<void> => {
      try {
        const result = await api.workspaces.githubDevicePoll(workspaceId);
        if (cancelled) return;
        if (result.status === 'authorized') {
          setPhase('authorized');
          await onConnectedRef.current();
          return;
        }
        if (result.status === 'expired') {
          setPhase('expired');
          return;
        }
        timer = window.setTimeout(() => void poll(), intervalMs);
      } catch (caught) {
        if (cancelled) return;
        if (caught instanceof ApiClientError && caught.status === 409) {
          setPhase('expired');
          return;
        }
        setPhase('error');
        setError(errorText(caught, 'Could not check GitHub login status.'));
      }
    };
    timer = window.setTimeout(() => void poll(), intervalMs);
    return () => {
      cancelled = true;
      if (timer !== null) window.clearTimeout(timer);
    };
  }, [open, device, phase, workspaceId]);

  const copyCode = useCallback(async (): Promise<void> => {
    if (!device) return;
    try {
      await navigator.clipboard?.writeText(device.user_code);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1500);
    } catch {
      // Clipboard can be unavailable; the code stays visible to type manually.
    }
  }, [device]);

  async function savePat(): Promise<void> {
    const token = patValue.trim();
    if (!token || patBusy) return;
    setPatBusy(true);
    setPatError(null);
    try {
      await api.workspaces.update(workspaceId, { github_pat: token });
      setPatValue('');
      setPhase('authorized');
      await onConnectedRef.current();
    } catch (caught) {
      setPatError(errorText(caught, 'Could not save the token. Check the server and retry.'));
    } finally {
      setPatBusy(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        data-connect-github-dialog
        className="flex max-h-[90dvh] w-[calc(100%-2rem)] max-w-md flex-col gap-4 overflow-y-auto p-4 sm:max-w-md"
      >
        <DialogHeader className="gap-1">
          <DialogTitle className="flex items-center gap-2 text-title">
            <GitBranch aria-hidden="true" className="size-4 text-muted-foreground" />
            <span>Connect GitHub</span>
          </DialogTitle>
          {workspaceName ? (
            <p className="text-micro text-muted-foreground">
              For <span className="font-medium text-foreground">{workspaceName}</span>. The token is
              stored encrypted on this computer and never shown again.
            </p>
          ) : (
            <p className="text-micro text-muted-foreground">
              The token is stored encrypted on this computer and never shown again.
            </p>
          )}
        </DialogHeader>

        {phase === 'authorized' ? (
          <div
            data-github-connected
            role="status"
            className="flex flex-col gap-3 rounded-md border border-success-border bg-success-bg p-3 text-ui text-success-text"
          >
            <p className="flex items-center gap-2">
              <Check aria-hidden="true" className="size-4 shrink-0" />
              <span>GitHub connected. You can save and share now.</span>
            </p>
            <div>
              <Button type="button" size="sm" onClick={() => onOpenChange(false)}>
                Done
              </Button>
            </div>
          </div>
        ) : phase === 'starting' || phase === 'idle' ? (
          <p
            role="status"
            className="flex items-center gap-2 rounded-md border border-border bg-muted px-3 py-2 text-ui text-muted-foreground"
          >
            <Spinner aria-hidden="true" className="size-3.5" />
            <span>Requesting a GitHub code…</span>
          </p>
        ) : phase === 'waiting' && device ? (
          <div data-github-device className="flex flex-col gap-3">
            <p className="text-body text-muted-foreground">
              Open GitHub, enter this one-time code, and approve access. This window closes the
              loop automatically.
            </p>
            <div className="flex items-center gap-2">
              <code
                data-device-code
                className="min-w-0 flex-1 rounded-md border border-border bg-background px-3 py-2 text-center font-mono text-title tracking-[0.18em] text-foreground"
              >
                {device.user_code}
              </code>
              <Button
                type="button"
                variant="outline"
                size="sm"
                data-copy-code
                aria-label="Copy GitHub code"
                onClick={() => void copyCode()}
              >
                {copied ? (
                  <Check aria-hidden="true" className="size-3.5" />
                ) : (
                  <Copy aria-hidden="true" className="size-3.5" />
                )}
                <span>{copied ? 'Copied' : 'Copy'}</span>
              </Button>
            </div>
            <p className="break-all font-mono text-micro text-muted-foreground">
              {device.verification_uri}
            </p>
            <div className="flex flex-wrap items-center gap-2">
              <Button
                type="button"
                size="sm"
                data-open-github
                onClick={() => void openExternal(device.verification_uri).catch(() => {})}
              >
                Open GitHub
              </Button>
              <span role="status" className="flex items-center gap-1.5 text-micro text-muted-foreground">
                <Spinner aria-hidden="true" className="size-3" />
                <span>Waiting for approval…</span>
              </span>
            </div>
          </div>
        ) : phase === 'expired' ? (
          <div
            data-github-expired
            role="alert"
            className="flex flex-col gap-2 rounded-md border border-warning-border bg-warning-bg p-3 text-ui text-warning-text"
          >
            <p>The GitHub code expired or was declined. Start again for a fresh code.</p>
            <div>
              <Button
                type="button"
                size="sm"
                variant="outline"
                data-github-retry
                onClick={() => setStartNonce((current) => current + 1)}
              >
                Get a new code
              </Button>
            </div>
          </div>
        ) : (
          <div
            data-github-error
            role="alert"
            className="flex flex-col gap-2 rounded-md border border-error-border bg-error-bg p-3 text-ui text-error-text"
          >
            <p className="break-words">{error || 'GitHub login failed.'}</p>
            <div>
              <Button
                type="button"
                size="sm"
                variant="outline"
                data-github-retry
                onClick={() => setStartNonce((current) => current + 1)}
              >
                Try again
              </Button>
            </div>
          </div>
        )}

        {phase !== 'authorized' ? (
          <div className="border-t border-border pt-3">
            {patOpen ? (
              <div className="flex flex-col gap-2">
                <p className="flex items-center gap-1.5 text-micro text-muted-foreground">
                  <Shield aria-hidden="true" className="size-3.5 shrink-0" />
                  <span>Paste a GitHub personal access token with repo access.</span>
                </p>
                <Input
                  data-github-pat-input
                  type="password"
                  autoComplete="off"
                  aria-label="GitHub personal access token"
                  placeholder="ghp_… or github_pat_…"
                  value={patValue}
                  disabled={patBusy}
                  onChange={(event) => setPatValue(event.target.value)}
                />
                {patError ? (
                  <p role="alert" className="text-micro text-error-text">
                    {patError}
                  </p>
                ) : null}
                <div className="flex items-center gap-2">
                  <Button
                    type="button"
                    size="sm"
                    data-save-github-pat
                    disabled={patBusy || patValue.trim().length === 0}
                    onClick={() => void savePat()}
                  >
                    {patBusy ? (
                      <Spinner aria-hidden="true" className="size-3.5" />
                    ) : (
                      <Check aria-hidden="true" className="size-3.5" />
                    )}
                    <span>{patBusy ? 'Saving…' : 'Save token'}</span>
                  </Button>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    disabled={patBusy}
                    onClick={() => {
                      setPatOpen(false);
                      setPatValue('');
                      setPatError(null);
                    }}
                  >
                    Cancel
                  </Button>
                </div>
              </div>
            ) : (
              <button
                type="button"
                data-use-pat
                className={cn(
                  'rounded-md text-micro text-muted-foreground underline-offset-2 transition-colors duration-150 hover:text-foreground hover:underline',
                  'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
                )}
                onClick={() => setPatOpen(true)}
              >
                Use a personal access token instead
              </button>
            )}
          </div>
        ) : null}
      </DialogContent>
    </Dialog>
  );
}
