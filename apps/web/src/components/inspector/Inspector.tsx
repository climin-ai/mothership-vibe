import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type CSSProperties,
  type KeyboardEvent as ReactKeyboardEvent,
  type PointerEvent as ReactPointerEvent,
} from 'react';
import { Close } from '@neaticons/react';
import type { DocumentDraft } from '@/lib/document-draft';
import { cn } from '@/lib/utils';
import { useEscapeKey } from '@/hooks/use-escape-key';
import { useSessionStore } from '@/store/session-store';
import { useForceStore } from '@/store/force-store';
import { useWorkspaceStore, type InspectorTab } from '@/store/workspace-store';
import { ContextPanel } from '@/components/inspector/ContextPanel';
import { FilesPanel } from '@/components/inspector/FilesPanel';
import { DocumentPanel } from '@/components/inspector/DocumentPanel';
import { TimelinePanel } from '@/components/inspector/TimelinePanel';
import { PreviewPanel } from '@/components/inspector/PreviewPanel';
import { ForcePanel } from '@/components/inspector/ForcePanel';

const MIN_INSPECTOR_WIDTH = 300;
const MAX_INSPECTOR_WIDTH = 560;
const DEFAULT_INSPECTOR_WIDTH = 360;
const DOCUMENT_INSPECTOR_WIDTH = 440;

const FOCUS_RING =
  'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring';

function clampInspectorWidth(value: number): number {
  return Math.min(MAX_INSPECTOR_WIDTH, Math.max(MIN_INSPECTOR_WIDTH, Math.round(value)));
}

/**
 * Right inspector (DESIGN.md §5.6): docked inside the main panel at `xl+`
 * (`w-[360px]`, `w-[440px]` on Document, resizable 300–560) and an overlay
 * below `xl`. Tabs: Context · Preview (Code/Vibe) · Files · Timeline ·
 * Document (Chat only) · Force (when a Force run exists).
 */
export function Inspector({
  draft,
  onDraftChange,
}: {
  draft: DocumentDraft;
  onDraftChange: (next: DocumentDraft | ((current: DocumentDraft) => DocumentDraft)) => void;
}) {
  const {
    inspectorOpen,
    inspectorTab,
    setInspectorTab,
    closeInspector,
    appMode,
    activeWorkspace,
    openInspector,
  } = useWorkspaceStore();
  const { sessions, activeSession } = useSessionStore();
  const timelineSession = appMode === 'code' && activeWorkspace?.is_git_repo &&
    activeSession?.workspace_id === activeWorkspace.id ? activeSession.id : null;
  const { run: forceRun, runs: forceRuns } = useForceStore();

  const [width, setWidth] = useState(DEFAULT_INSPECTOR_WIDTH);
  const asideRef = useRef<HTMLElement>(null);
  const stopResizeRef = useRef<(() => void) | null>(null);

  useEscapeKey(
    inspectorOpen,
    () => {
      closeInspector();
      return true;
    },
    5,
  );

  useEffect(() => () => stopResizeRef.current?.(), []);

  // Switching to Chat Mode closes the Files/Preview tabs; Code Mode closes Document.
  useEffect(() => {
    if (inspectorTab === 'timeline' && !timelineSession) setInspectorTab('context');
    if (appMode === 'chat' && (inspectorTab === 'files' || inspectorTab === 'preview')) {
      setInspectorTab('context');
    }
    if (inspectorTab === 'preview' && !activeWorkspace) setInspectorTab('context');
    if (appMode === 'code' && inspectorTab === 'document') setInspectorTab('context');
  }, [activeWorkspace, appMode, inspectorTab, setInspectorTab, timelineSession]);

  const isRtl = useCallback((): boolean => {
    const aside = asideRef.current;
    return aside ? getComputedStyle(aside).direction === 'rtl' : false;
  }, []);

  function handleResizePointerDown(event: ReactPointerEvent<HTMLDivElement>): void {
    if (event.button !== 0) return;
    event.preventDefault();
    stopResizeRef.current?.();
    const pointerId = event.pointerId;
    const startX = event.clientX;
    const startWidth = width;
    const rtl = isRtl();
    const previousUserSelect = document.body.style.userSelect;
    document.body.style.userSelect = 'none';

    function onPointerMove(moveEvent: PointerEvent): void {
      if (moveEvent.pointerId !== pointerId) return;
      // Dragging the start edge outward (left in LTR) widens the inspector.
      const delta = (startX - moveEvent.clientX) * (rtl ? -1 : 1);
      setWidth(clampInspectorWidth(startWidth + delta));
    }

    function stop(): void {
      window.removeEventListener('pointermove', onPointerMove);
      window.removeEventListener('pointerup', stop);
      window.removeEventListener('pointercancel', stop);
      document.body.style.userSelect = previousUserSelect;
      if (stopResizeRef.current === stop) stopResizeRef.current = null;
    }

    stopResizeRef.current = stop;
    window.addEventListener('pointermove', onPointerMove);
    window.addEventListener('pointerup', stop);
    window.addEventListener('pointercancel', stop);
  }

  function handleResizeKeyDown(event: ReactKeyboardEvent<HTMLDivElement>): void {
    const rtl = isRtl();
    let next: number | null = null;
    if (event.key === 'ArrowLeft') next = width + (rtl ? -16 : 16);
    else if (event.key === 'ArrowRight') next = width + (rtl ? 16 : -16);
    else if (event.key === 'Home') next = MIN_INSPECTOR_WIDTH;
    else if (event.key === 'End') next = MAX_INSPECTOR_WIDTH;
    if (next === null) return;
    event.preventDefault();
    setWidth(clampInspectorWidth(next));
  }

  if (!inspectorOpen) return null;

  const hasForce =
    forceRun !== null ||
    forceRuns.length > 0 ||
    sessions.some((session) => session.kind === 'force') ||
    activeSession?.kind === 'force';
  const tabs: Array<{ id: InspectorTab; label: string }> = [
    { id: 'context', label: 'Context' },
    ...(appMode === 'code' && activeWorkspace
      ? [{ id: 'preview' as const, label: 'Preview' }]
      : []),
    ...(appMode === 'code' ? [{ id: 'files' as const, label: 'Files' }] : []),
    ...(appMode === 'chat' ? [{ id: 'document' as const, label: 'Document' }] : []),
    ...(timelineSession ? [{ id: 'timeline' as const, label: 'Timeline' }] : []),
    ...(hasForce ? [{ id: 'force' as const, label: 'Force' }] : []),
  ];
  const effectiveWidth = inspectorTab === 'document' ? DOCUMENT_INSPECTOR_WIDTH : width;

  return (
    <aside
      ref={asideRef}
      aria-label="Inspector"
      data-inspector
      style={{ '--inspector-width': `${effectiveWidth}px` } as CSSProperties}
      className={cn(
        'relative flex w-[var(--inspector-width)] shrink-0 flex-col border-s border-border bg-sidebar',
        'max-w-full max-xl:absolute max-xl:inset-y-0 max-xl:end-0 max-xl:z-30 max-xl:shadow-popover',
      )}
    >
      <div className="flex min-h-9 shrink-0 items-center gap-1 border-b border-border px-2">
        <div
          role="tablist"
          aria-label="Inspector tabs"
          className="flex min-w-0 flex-1 flex-wrap items-center gap-1 p-1"
        >
          {tabs.map((tab) => {
            const active = inspectorTab === tab.id;
            return (
              <button
                key={tab.id}
                type="button"
                role="tab"
                id={`inspector-tab-${tab.id}`}
                aria-controls="inspector-panel"
                aria-selected={active}
                tabIndex={active ? 0 : -1}
                onKeyDown={(event) => {
                  const index = tabs.indexOf(tab);
                  const forward = isRtl() ? -1 : 1;
                  const next = event.key === 'Home' ? 0 : event.key === 'End' ? tabs.length - 1
                    : event.key === 'ArrowLeft' ? index - forward
                    : event.key === 'ArrowRight' ? index + forward : null;
                  if (next === null) return;
                  event.preventDefault();
                  const destination = tabs[(next + tabs.length) % tabs.length]!;
                  setInspectorTab(destination.id);
                  document.getElementById(`inspector-tab-${destination.id}`)?.focus();
                }}
                onClick={() => setInspectorTab(tab.id)}
                className={cn(
                  'relative h-7 shrink-0 rounded-md px-1.5 text-ui transition-colors duration-150',
                  active
                    ? 'bg-muted font-medium text-foreground'
                    : 'text-muted-foreground hover:bg-muted hover:text-foreground',
                  FOCUS_RING,
                )}
              >
                {tab.label}
                {active ? (
                  <span
                    aria-hidden="true"
                    className="absolute inset-x-1.5 bottom-0 h-0.5 rounded-full bg-primary-text"
                  />
                ) : null}
              </button>
            );
          })}
        </div>
        <button
          type="button"
          aria-label="Close inspector"
          title="Close inspector (Ctrl Shift I)"
          onClick={closeInspector}
          className={cn(
            'flex h-7 w-7 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground',
            FOCUS_RING,
          )}
        >
          <Close aria-hidden="true" className="h-3.5 w-3.5" />
        </button>
      </div>

      <div key={inspectorTab} id="inspector-panel" role="tabpanel" aria-labelledby={`inspector-tab-${inspectorTab}`} className="min-h-0 min-w-0 flex-1 overflow-y-auto overscroll-contain p-3 [overflow-wrap:anywhere]">
        {inspectorTab === 'context' ? (
          <ContextPanel />
        ) : inspectorTab === 'preview' ? (
          <PreviewPanel />
        ) : inspectorTab === 'files' ? (
          <FilesPanel onOpenDocument={() => openInspector('document')} />
        ) : inspectorTab === 'timeline' && timelineSession ? (
          <TimelinePanel key={timelineSession} sessionId={timelineSession} />
        ) : inspectorTab === 'document' ? (
          <DocumentPanel draft={draft} onDraftChange={onDraftChange} />
        ) : (
          <ForcePanel />
        )}
      </div>

      {inspectorTab !== 'document' ? (
        <div
          role="separator"
          aria-orientation="vertical"
          aria-label="Resize inspector"
          aria-valuemin={MIN_INSPECTOR_WIDTH}
          aria-valuemax={MAX_INSPECTOR_WIDTH}
          aria-valuenow={width}
          tabIndex={0}
          onPointerDown={handleResizePointerDown}
          onKeyDown={handleResizeKeyDown}
          onDoubleClick={() => setWidth(DEFAULT_INSPECTOR_WIDTH)}
          className={cn(
            'absolute inset-y-0 start-0 z-20 flex w-2 cursor-col-resize touch-none items-center justify-center transition-colors duration-150 hover:bg-ring',
            FOCUS_RING,
          )}
        >
          <span aria-hidden="true" className="h-8 w-0.5 rounded-full bg-border" />
        </div>
      ) : null}

      {!activeWorkspace && inspectorTab === 'files' ? (
        <span className="sr-only">No workspace open</span>
      ) : null}
    </aside>
  );
}
