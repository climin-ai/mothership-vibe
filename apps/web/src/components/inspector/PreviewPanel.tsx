import { useCallback, useEffect, useRef, useState } from 'react';
import { AlertTriangle, Image, Lightbulb, Play, Refresh, Stop } from '@neaticons/react';
import type {
  PreviewKind,
  PreviewRisk,
  PreviewStatus,
  PreviewStatusResponse,
} from '@mothership/shared';
import { api } from '@/lib/api';
import { attachmentPreviewUrl } from '@/lib/attachments';
import { useAttachmentBlobUrl } from '@/lib/attachment-blob';
import { buildPreviewFixPrompt, isPreviewErrorLine } from '@/lib/preview';
import { buildExplainErrorPrompt } from '@/lib/explain';
import { cn } from '@/lib/utils';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Spinner } from '@/components/ui/spinner';
import { toast } from '@/components/ui/toast';
import { useSessionStore } from '@/store/session-store';
import { useWorkspaceStore } from '@/store/workspace-store';

const PREVIEW_FRAME_SANDBOX = 'allow-scripts allow-same-origin allow-forms allow-modals';

const STATUS_LABELS: Record<PreviewStatus, string> = {
  starting: 'Starting…',
  running: 'Running',
  stopped: 'Stopped',
  failed: 'Failed',
};

const RISK_LABELS: Record<PreviewRisk, string> = {
  low: 'Low risk',
  medium: 'Medium risk',
  high: 'High risk',
};

const RISK_CLASSES: Record<PreviewRisk, string> = {
  low: 'border-success-border bg-success-bg text-success-text',
  medium: 'border-warning-border bg-warning-bg text-warning-text',
  high: 'border-error-border bg-error-bg text-error-text',
};

const STATUS_CLASSES: Record<PreviewStatus, string> = {
  starting: 'border-primary-border bg-primary-surface text-primary-text',
  running: 'border-success-border bg-success-bg text-success-text',
  stopped: 'border-border bg-muted text-muted-foreground',
  failed: 'border-error-border bg-error-bg text-error-text',
};

const KIND_LABELS: Record<PreviewKind, string> = {
  node: 'Node app',
  python: 'Python app',
  static: 'Static site',
  custom: 'Custom command',
};

/**
 * VB-3 Preview inspector panel: one-time guided enable per workspace, one-click
 * Run app / Stop, a sandboxed iframe of the loopback server, live logs, and
 * "Fix this error" which hands the last log lines to the active agent session.
 * Go owns detection, sandboxing, port assignment and the risk metadata.
 */
export function PreviewPanel() {
  const {
    activeWorkspace,
    system,
    openSettings,
    refresh: refreshWorkspaces,
  } = useWorkspaceStore();
  const { activeSession, setQueuedPrompt, setQueuedExplainPrompt, designAttachmentId } =
    useSessionStore();
  const { blobUrl: designBlobUrl } = useAttachmentBlobUrl(
    designAttachmentId ?? '',
    Boolean(designAttachmentId),
  );
  const workspaceId = activeWorkspace?.id ?? null;
  // Only a session that belongs to this workspace can gate Vibe mode or
  // receive the "Fix this error" prompt.
  const previewSession =
    activeSession && activeSession.workspace_id === activeWorkspace?.id ? activeSession : null;
  const isVibe = previewSession?.kind === 'vibe';

  const [enabled, setEnabled] = useState(Boolean(activeWorkspace?.preview_enabled));
  const [enabling, setEnabling] = useState(false);
  const [busy, setBusy] = useState(false);
  const [preview, setPreview] = useState<PreviewStatusResponse | null>(null);
  const [customCommand, setCustomCommand] = useState('');
  const [loadError, setLoadError] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const [frameKey, setFrameKey] = useState(0);
  const [compareOpen, setCompareOpen] = useState(false);

  const seqRef = useRef(0);
  const busyRef = useRef(false);
  const logsRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    setEnabled(Boolean(activeWorkspace?.preview_enabled));
  }, [activeWorkspace?.id, activeWorkspace?.preview_enabled]);

  useEffect(() => {
    seqRef.current += 1;
    setPreview(null);
    setCustomCommand('');
    setLoadError(null);
    setActionError(null);
    setFrameKey(0);
    setCompareOpen(false);
  }, [workspaceId]);

  const loadStatus = useCallback(async (): Promise<void> => {
    if (!workspaceId) return;
    const seq = ++seqRef.current;
    try {
      const next = await api.workspaces.preview(workspaceId);
      if (seq !== seqRef.current) return;
      setPreview(next);
      setLoadError(null);
    } catch (caught) {
      if (seq !== seqRef.current) return;
      setLoadError(caught instanceof Error ? caught.message : 'Could not load the preview.');
    }
  }, [workspaceId]);

  useEffect(() => {
    if (!workspaceId) return;
    void loadStatus();
    if (!enabled) return;
    const timer = window.setInterval(() => {
      if (!document.hidden && !busyRef.current) void loadStatus();
    }, 1000);
    return () => window.clearInterval(timer);
  }, [workspaceId, enabled, loadStatus]);

  const logs = preview?.logs ?? [];
  const status = preview?.status ?? 'stopped';
  const isActive = status === 'starting' || status === 'running';
  const hasErrorSignal = status === 'failed' || logs.some(isPreviewErrorLine);

  useEffect(() => {
    const el = logsRef.current;
    if (!el || !isActive) return;
    el.scrollTop = el.scrollHeight;
  }, [logs.length, isActive]);

  async function enablePreview(): Promise<void> {
    if (!activeWorkspace || enabling) return;
    setEnabling(true);
    setActionError(null);
    try {
      await api.workspaces.update(activeWorkspace.id, { preview_enabled: true });
      setEnabled(true);
      void refreshWorkspaces();
      void loadStatus();
    } catch (caught) {
      setActionError(caught instanceof Error ? caught.message : 'Could not enable preview.');
    } finally {
      setEnabling(false);
    }
  }

  async function startPreview(): Promise<void> {
    if (!activeWorkspace || busyRef.current) return;
    busyRef.current = true;
    setBusy(true);
    setActionError(null);
    try {
      const command = customCommand.trim();
      const result = await api.workspaces.previewStart(activeWorkspace.id, {
        ...(command ? { command } : {}),
        ...(previewSession?.id ? { session_id: previewSession.id } : {}),
      });
      setPreview({
        preview_id: result.preview_id,
        status: result.status,
        url: result.url,
        logs: [],
        risk: result.risk,
        risk_reason: result.risk_reason,
        ...(result.command ? { command: result.command } : {}),
        ...(result.kind ? { kind: result.kind } : {}),
        ...(result.sandbox_layer ? { sandbox_layer: result.sandbox_layer } : {}),
      });
      setFrameKey((current) => current + 1);
      setCustomCommand('');
      void loadStatus();
    } catch (caught) {
      setActionError(
        caught instanceof Error ? caught.message : 'Could not start the app preview.',
      );
      void loadStatus();
    } finally {
      busyRef.current = false;
      setBusy(false);
    }
  }

  async function stopPreview(): Promise<void> {
    if (!activeWorkspace || busyRef.current) return;
    busyRef.current = true;
    setBusy(true);
    setActionError(null);
    try {
      await api.workspaces.previewStop(activeWorkspace.id);
      setPreview((current) =>
        current ? { ...current, status: 'stopped', url: null } : current,
      );
      void loadStatus();
    } catch (caught) {
      setActionError(caught instanceof Error ? caught.message : 'Could not stop the preview.');
      void loadStatus();
    } finally {
      busyRef.current = false;
      setBusy(false);
    }
  }

  function fixError(): void {
    if (!logs.length || !previewSession) return;
    setQueuedPrompt(buildPreviewFixPrompt(logs));
    toast.success('Error sent to the agent.');
  }

  /** VB-9: explain the preview error in a read-only turn (no disk changes). */
  function explainError(): void {
    if (!logs.length || !previewSession) return;
    setQueuedExplainPrompt(buildExplainErrorPrompt(logs));
  }

  if (!activeWorkspace) {
    return (
      <p role="status" className="py-3 text-ui text-muted-foreground">
        Open a folder to preview an app.
      </p>
    );
  }

  const risk = preview?.risk ?? null;
  const riskReason = preview?.risk_reason ?? '';
  const shell = system?.shell;
  const commandsEnabled = shell?.enabled ?? system?.run_command_enabled ?? false;
  const sandboxActive = Boolean(shell?.layers?.length);

  if (!enabled) {
    return (
      <section
        data-preview-guided
        aria-label="Enable preview"
        className="flex flex-col gap-3 text-ui"
      >
        <div className="rounded-lg border border-border bg-card p-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h3 className="text-title text-foreground">Run your app</h3>
            {risk ? (
              <span
                data-preview-risk
                title={riskReason}
                className={cn(
                  'rounded border px-1.5 py-px text-micro font-normal',
                  RISK_CLASSES[risk],
                )}
              >
                {RISK_LABELS[risk]}
              </span>
            ) : null}
          </div>
          <p className="mt-2 text-muted-foreground">
            Preview starts <span className="font-medium text-foreground">{activeWorkspace.name}</span>{' '}
            and shows it here. Running commands needs your permission, so enable it once for this
            workspace.
          </p>
          <ul className="mt-2 flex list-disc flex-col gap-1 ps-5 text-micro text-muted-foreground">
            <li>Uses the same sandbox and hidden-secret environment as agent commands.</li>
            <li>Listens only on this computer ({'127.0.0.1'}).</li>
            <li>
              Dev servers can run arbitrary code from dependencies. Keep them inside the sandbox
              and watch the Medium risk label.
            </li>
          </ul>
          {isVibe && shell && !sandboxActive ? (
            <p
              data-preview-no-sandbox
              className="mt-2 flex items-start gap-1.5 rounded-md border border-warning-border bg-warning-bg p-2 text-micro text-warning-text"
            >
              <AlertTriangle aria-hidden="true" className="mt-0.5 size-3.5 shrink-0" />
              <span>
                No sandbox layer is active, so preview is limited to static sites with an
                index.html.
              </span>
            </p>
          ) : null}
          {actionError ? (
            <div
              role="alert"
              className="mt-2 rounded-md border border-error-border bg-error-bg px-2.5 py-2 text-micro text-error-text"
            >
              {actionError}
            </div>
          ) : null}
          <div className="mt-3 flex flex-wrap items-center gap-2">
            <Button
              type="button"
              data-enable-preview
              disabled={enabling}
              onClick={() => void enablePreview()}
            >
              {enabling ? 'Enabling…' : 'Enable preview'}
            </Button>
            {shell && !commandsEnabled ? (
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => openSettings(null, 'server')}
              >
                Open Settings
              </Button>
            ) : null}
          </div>
        </div>
      </section>
    );
  }

  return (
    <section
      data-preview-panel
      aria-label="Preview"
      className="flex flex-col gap-3 text-ui"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 flex-wrap items-center gap-1.5">
          <span
            data-preview-status={status}
            className={cn(
              'inline-flex items-center gap-1 rounded border px-1.5 py-px text-micro font-normal',
              STATUS_CLASSES[status],
            )}
          >
            {status === 'starting' ? <Spinner className="size-3" /> : null}
            {STATUS_LABELS[status]}
          </span>
          {risk ? (
            <span
              data-preview-risk
              title={riskReason}
              className={cn(
                'rounded border px-1.5 py-px text-micro font-normal',
                RISK_CLASSES[risk],
              )}
            >
              {RISK_LABELS[risk]}
            </span>
          ) : null}
        </div>
        <div className="flex items-center gap-1.5">
          {isActive ? (
            <Button
              type="button"
              variant="outline"
              size="sm"
              data-stop-preview
              disabled={busy}
              onClick={() => void stopPreview()}
            >
              <Stop aria-hidden="true" className="size-3.5" />
              <span>Stop</span>
            </Button>
          ) : (
            <Button
              type="button"
              size="sm"
              data-run-app
              disabled={busy}
              onClick={() => void startPreview()}
            >
              <Play aria-hidden="true" className="size-3.5" />
              <span>{busy ? 'Starting…' : 'Run app'}</span>
            </Button>
          )}
        </div>
      </div>

      {preview?.command || preview?.kind ? (
        <p className="flex min-w-0 flex-wrap items-center gap-1.5 text-micro text-muted-foreground">
          {preview.kind ? (
            <span className="rounded border border-border bg-muted px-1.5 py-px">
              {KIND_LABELS[preview.kind]}
            </span>
          ) : null}
          {preview.command ? (
            <code className="min-w-0 break-all font-mono text-code text-muted-foreground">
              {preview.command}
            </code>
          ) : null}
        </p>
      ) : null}

      {isVibe && shell && !sandboxActive ? (
        <div
          data-preview-no-sandbox
          role="status"
          className="flex items-start gap-1.5 rounded-md border border-warning-border bg-warning-bg p-2 text-micro text-warning-text"
        >
          <AlertTriangle aria-hidden="true" className="mt-0.5 size-3.5 shrink-0" />
          <span>
            No sandbox layer is active, so only static sites with an index.html can be previewed.
            Dev servers stay offline until a sandbox is available.
          </span>
        </div>
      ) : null}

      {shell && !commandsEnabled ? (
        <div
          role="status"
          className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border bg-card p-2 text-micro text-muted-foreground"
        >
          <span>Command previews are turned off in Settings. Static sites still work.</span>
          <Button
            type="button"
            variant="outline"
            size="xs"
            onClick={() => openSettings(null, 'server')}
          >
            Open Settings
          </Button>
        </div>
      ) : null}

      {actionError || loadError ? (
        <div
          role="alert"
          className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-error-border bg-error-bg px-2.5 py-2 text-micro text-error-text"
        >
          <span className="min-w-0 break-words">{actionError ?? loadError}</span>
          {loadError ? (
            <Button
              type="button"
              variant="ghost"
              size="xs"
              onClick={() => {
                setLoadError(null);
                void loadStatus();
              }}
            >
              Retry
            </Button>
          ) : null}
        </div>
      ) : null}

      {preview === null && !loadError ? (
        <p role="status" className="flex items-center gap-2 py-2 text-muted-foreground">
          <Spinner className="size-3.5" />
          <span>Checking preview…</span>
        </p>
      ) : null}

      {status === 'starting' ? (
        <div className="flex items-center gap-2 rounded-md border border-border bg-card p-3 text-muted-foreground">
          <Spinner className="size-4" />
          <span>Starting the app… the preview appears when the server responds.</span>
        </div>
      ) : null}

      {status === 'running' && preview?.url ? (
        <div className="flex flex-col gap-1.5">
          <div className="flex items-center justify-between gap-2">
            <a
              href={preview.url}
              target="_blank"
              rel="noreferrer"
              className="min-w-0 truncate font-mono text-code text-primary-text underline-offset-2 hover:underline"
            >
              {preview.url}
            </a>
            <div className="flex shrink-0 items-center gap-1">
              {designAttachmentId ? (
                <Button
                  type="button"
                  variant="outline"
                  size="xs"
                  data-compare-design
                  aria-pressed={compareOpen}
                  title="Compare the attached design with the live preview"
                  onClick={() => setCompareOpen((current) => !current)}
                >
                  <Image aria-hidden="true" className="size-3" />
                  <span>{compareOpen ? 'Live preview' : 'Before / after'}</span>
                </Button>
              ) : null}
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                aria-label="Reload preview"
                title="Reload preview"
                onClick={() => setFrameKey((current) => current + 1)}
              >
                <Refresh aria-hidden="true" className="size-3.5" />
              </Button>
            </div>
          </div>
          {compareOpen && designAttachmentId ? (
            <div data-before-after className="grid gap-2 @[420px]:grid-cols-2">
              <figure className="flex min-w-0 flex-col gap-1">
                <figcaption className="text-micro text-muted-foreground">
                  Before · design reference
                </figcaption>
                <img
                  src={designBlobUrl ?? attachmentPreviewUrl(designAttachmentId)}
                  alt="Design reference screenshot"
                  className="max-h-80 w-full rounded-md border border-border bg-background object-contain"
                />
              </figure>
              <figure className="flex min-w-0 flex-col gap-1">
                <figcaption className="text-micro text-muted-foreground">
                  After · live preview
                </figcaption>
                <iframe
                  key={`${preview.url}-${frameKey}`}
                  data-preview-iframe
                  title={`App preview: ${activeWorkspace.name}`}
                  src={preview.url}
                  sandbox={PREVIEW_FRAME_SANDBOX}
                  referrerPolicy="no-referrer"
                  className="h-80 min-h-64 w-full rounded-md border border-border bg-background"
                />
              </figure>
            </div>
          ) : (
            <iframe
              key={`${preview.url}-${frameKey}`}
              data-preview-iframe
              title={`App preview: ${activeWorkspace.name}`}
              src={preview.url}
              sandbox={PREVIEW_FRAME_SANDBOX}
              referrerPolicy="no-referrer"
              className="h-80 min-h-64 w-full rounded-md border border-border bg-background"
            />
          )}
        </div>
      ) : null}

      {status === 'stopped' && !isActive ? (
        <p className="rounded-md border border-border bg-card p-3 text-muted-foreground">
          {logs.length > 0
            ? 'Preview stopped. Press Run app to start it again.'
            : `Press Run app to start ${activeWorkspace.name}.`}
        </p>
      ) : null}

      {status === 'failed' ? (
        <div
          role="status"
          className="flex items-start gap-1.5 rounded-md border border-error-border bg-error-bg p-2.5 text-micro text-error-text"
        >
          <AlertTriangle aria-hidden="true" className="mt-0.5 size-3.5 shrink-0" />
          <span>
            The preview stopped with an error. Check the logs or send the error to the agent.
          </span>
        </div>
      ) : null}

      <div className="flex flex-col gap-1.5">
        <label htmlFor="preview-command" className="text-micro text-muted-foreground">
          Command (optional)
        </label>
        <Input
          id="preview-command"
          value={customCommand}
          onChange={(event) => setCustomCommand(event.target.value)}
          placeholder="Detected automatically — or enter a command"
          disabled={busy}
          maxLength={2000}
        />
        <p className="text-micro text-muted-foreground">
          Leave blank to use the detected run command. Commands run with the workspace sandbox and a
          scrubbed environment.
        </p>
      </div>

      <div className="flex flex-col gap-1.5">
        <div className="flex items-center justify-between gap-2">
          <h4 className="text-micro text-muted-foreground">Logs</h4>
          <div className="flex flex-wrap items-center gap-1.5">
            <Button
              type="button"
              variant="outline"
              size="xs"
              data-explain-error
              disabled={!previewSession || logs.length === 0}
              title={
                !previewSession
                  ? 'Open a session in this workspace to explain the error'
                  : logs.length === 0
                    ? 'No logs to explain yet'
                    : 'Explain this error in plain words (read-only)'
              }
              onClick={explainError}
            >
              <Lightbulb aria-hidden="true" className="size-3" />
              <span>Explain this error</span>
            </Button>
            <Button
              type="button"
              variant="outline"
              size="xs"
              data-fix-error
              disabled={!previewSession || logs.length === 0 || !hasErrorSignal}
              title={
                !previewSession
                  ? 'Open a session in this workspace to send the error to the agent'
                  : logs.length === 0
                    ? 'No logs to send yet'
                    : undefined
              }
              onClick={fixError}
            >
              <AlertTriangle aria-hidden="true" className="size-3" />
              <span>Fix this error</span>
            </Button>
          </div>
        </div>
        <div
          ref={logsRef}
          role="log"
          aria-label="Preview logs"
          data-preview-logs
          className="max-h-56 min-h-16 overflow-auto rounded-md border border-border bg-background p-2 font-mono text-code"
        >
          {logs.length === 0 ? (
            <p className="text-muted-foreground">No logs yet.</p>
          ) : (
            logs.map((line, index) => (
              <div
                key={`${index}-${line.slice(0, 24)}`}
                className={cn(
                  'whitespace-pre-wrap break-words',
                  isPreviewErrorLine(line) ? 'text-error-text' : 'text-foreground',
                )}
              >
                {line || ' '}
              </div>
            ))
          )}
        </div>
      </div>
    </section>
  );
}
