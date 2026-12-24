import {
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type RefObject,
  type ClipboardEvent,
  type DragEvent,
  type FormEvent,
  type KeyboardEvent,
} from 'react';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { ArrowUp, ChevronDown, Image, Sparkles, Plus, Stop } from '@neaticons/react';
import { BorderBeam } from 'border-beam';
import { MetalFx, useMetalBend } from 'metal-fx';
import {
  getContextLimit,
  isVisionSupported,
  REASONING_EFFORT_LABELS,
  SESSION_MODE_LABELS,
  type PermissionMode,
  type ReasoningEffort,
  type SessionMode,
} from '@mothership/shared';
import { cn } from '@/lib/utils';
import { CANVAS_MAX_WIDTH } from '@/lib/preferences';
import { api } from '@/lib/api';
import { subscribeSettingsChanged } from '@/lib/settings-sync';
import { visibleCodeModes } from '@/lib/next-slice';
import { fallbackModelOptions } from '@/lib/model-filters';
import {
  filterFileMentions,
  filterSlashCommands,
  findFileMention,
  findSlashQuery,
  inferTextEdit,
  reconcileCompletedMentions,
  selectFileMention,
  shellDisabledSubmissionError,
  shellSubmissionError,
  type CompletedMention,
  type SlashCommand,
} from '@/lib/composer-menus';
import { shellStateFromCapability } from '@/lib/capabilities';
import { useEscapeKey } from '@/hooks/use-escape-key';
import { ContextMeter } from '@/components/agents/context-meter';
import { useInspectorStore } from '@/store/inspector-store';
import { useSessionStore } from '@/store/session-store';
import type { ProviderModelOption } from '@mothership/shared';
import { latestCompletedRun, latestRunContext } from '@/lib/utils';
import { PermissionSelector } from '@/components/composer/PermissionSelector';
import { Button } from '@/components/ui/button';
import { Textarea } from '@/components/ui/textarea';
import { AttachmentBar } from '@/components/composer/AttachmentBar';
import { ForceLaunchRow } from '@/components/composer/ForceLaunchRow';
import { ATTACHMENT_ACCEPT, pastedImageName, renamedFile } from '@/lib/attachments';
import {
  attachmentsBlockReason,
  buildMatchDesignPrompt,
  findVisionModel,
  hasImageAttachment,
  hasReadyAttachments,
  MATCH_DESIGN_ACCEPT,
  visionGateMessage,
  type DraftAttachment,
} from '@/lib/attachment-drafts';

/**
 * Zone 5 — floating bottom composer (DESIGN.md §6.2, §5.2).
 *
 * Auto-growing textarea, Enter to submit, Shift+Enter for a newline. While a run
 * streams the Send button becomes the solid Stop square and the textarea stays
 * editable so the next prompt can be queued.
 */
/** P5.7: Force launch configuration shown inside the composer in Force mode. */
export interface ComposerForceConfig {
  workerCount: number;
  onWorkerCountChange: (value: number) => void;
  maxTurns: number;
  onMaxTurnsChange: (value: number) => void;
  wallClockSeconds: number;
  maxWorkers?: number;
  /** Why launching is blocked (not a git repo, no provider, …). */
  disabledReason: string | null;
  launching: boolean;
}

interface FloatingComposerProps {
  value: string;
  onChange: (value: string) => void;
  onSubmit: (text: string) => void;
  onStop: () => void;
  streaming: boolean;
  disabled: boolean;
  mode: SessionMode;
  onModeChange: (mode: SessionMode) => void;
  /** G9: repo-free Chat Mode hides coding modes, permission selector and repo triggers. */
  chatMode?: boolean;
  /** VB-0: Vibe mode — the guided flow picks the mode; pickers and Force hidden. */
  vibeMode?: boolean;
  /** P4.4: `Run /next` is offered in Code Mode only when the workspace has a runnable PLAN.md. */
  hasPlanMd?: boolean;
  permissionMode: PermissionMode;
  onPermissionChange: (mode: PermissionMode) => void;
  /** A permission save is in flight; overlapping changes are refused. */
  permissionDisabled?: boolean;
  reasoningEffort: ReasoningEffort;
  providerLabel: string;
  /** R2: the active provider has no stored API key; offer a shortcut to add one. */
  providerNeedsKey?: boolean;
  modelLabel: string;
  onOpenProviderModal: (trigger: HTMLElement) => void;
  /** G2: workspace id for @file mentions; changing it clears/caches the file list. */
  workspaceId?: string | null;
  /** Deployment shell policy: true/false, or null while unknown (fail closed). */
  runCommandEnabled?: boolean | null;
  /** G2/G3 slash-command actions. */
  onOpenFilesDrawer?: () => void;
  onNewSession?: () => void;
  onCompact?: () => void;
  compacting?: boolean;
  /** Validation message, announced inline (no toast accompanies it). */
  error: string | null;
  /** A run failed: border turns crimson, the toast carries the message. */
  failed: boolean;
  /** F5: the draft attachments for the active session. */
  drafts?: DraftAttachment[];
  /** F5/VB-10: picked, dropped or pasted files to upload (design purpose for Match this design). */
  onAddFiles?: (files: File[], options?: { purpose?: 'design' }) => void;
  onRemoveAttachment?: (localId: string) => void;
  onRetryAttachment?: (localId: string) => void;
  /** P5.7: Force launch row (worker stepper, budgets) shown in Force mode. */
  force?: ComposerForceConfig;
  /** Phase 9 MR-5: active model-role preset label (null keeps single-model chip unchanged). */
  rolePresetLabel?: string | null;
}

/** Resolved appearance ('dark' | 'light') observed from the document root class. */
function useResolvedTheme(): 'dark' | 'light' {
  const [theme, setTheme] = useState<'dark' | 'light'>(() =>
    typeof document !== 'undefined' && document.documentElement.classList.contains('dark')
      ? 'dark'
      : 'light',
  );

  useEffect(() => {
    const root = document.documentElement;
    const read = () => setTheme(root.classList.contains('dark') ? 'dark' : 'light');
    read();
    const observer = new MutationObserver(read);
    observer.observe(root, { attributes: true, attributeFilter: ['class'] });
    return () => observer.disconnect();
  }, []);

  return theme;
}

/** Rotate-family beams do not honour reduced motion, so turn them off ourselves. */
function usePrefersReducedMotion(): boolean {
  const [reduced, setReduced] = useState(() =>
    typeof window !== 'undefined' && typeof window.matchMedia === 'function'
      ? window.matchMedia('(prefers-reduced-motion: reduce)').matches
      : false,
  );

  useEffect(() => {
    if (typeof window.matchMedia !== 'function') return;
    const media = window.matchMedia('(prefers-reduced-motion: reduce)');
    setReduced(media.matches);
    const onChange = (event: MediaQueryListEvent) => setReduced(event.matches);
    media.addEventListener('change', onChange);
    return () => media.removeEventListener('change', onChange);
  }, []);

  return reduced;
}

/**
 * Circular liquid-metal send button (Libraries.dev metal-fx): the composer's
 * send action, with the cursor dent (`useMetalBend`) and a reflection on the
 * model chip. Mounted only in the idle state, so its bend hook always sees a
 * mounted node; the shader pauses under reduced motion and the package falls
 * back to the plain child without WebGL2.
 */
function MetalSendButton({
  disabled,
  theme,
  reducedMotion,
  reflectionTargets,
}: {
  disabled: boolean;
  theme: 'dark' | 'light';
  reducedMotion: boolean;
  reflectionTargets: ReadonlyArray<{ ref: RefObject<HTMLElement | null>; strength?: number }>;
}) {
  const ref = useRef<HTMLDivElement>(null);
  useMetalBend(ref as RefObject<HTMLElement | null>);
  return (
    <span
      className={cn(
        'inline-flex shrink-0 rounded-full transition-opacity duration-150',
        disabled && 'opacity-75',
      )}
    >
      <MetalFx
        ref={ref}
        variant="circle"
        preset="silver"
        theme={theme}
        strength={0.5}
        innerShadow
        paused={disabled || reducedMotion}
        disableGlow
        reflectionTargets={reflectionTargets}
      >
        <button
          type="submit"
          disabled={disabled}
          aria-label="Send prompt"
          className="flex h-8 w-8 items-center justify-center rounded-full text-foreground transition-opacity duration-150 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:text-muted-foreground"
        >
          <ArrowUp aria-hidden="true" className="h-4 w-4" />
        </button>
      </MetalFx>
    </span>
  );
}

export function FloatingComposer({
  value,
  onChange,
  onSubmit,
  onStop,
  streaming,
  disabled,
  mode,
  onModeChange,
  chatMode = false,
  vibeMode = false,
  hasPlanMd = true,
  permissionMode,
  onPermissionChange,
  permissionDisabled = false,
  reasoningEffort,
  providerLabel,
  providerNeedsKey = false,
  modelLabel,
  onOpenProviderModal,
  workspaceId = null,
  runCommandEnabled = null,
  onOpenFilesDrawer,
  onNewSession,
  onCompact,
  compacting = false,
  error,
  failed,
  drafts = [],
  onAddFiles,
  onRemoveAttachment,
  onRetryAttachment,
  force,
  rolePresetLabel = null,
}: FloatingComposerProps) {
  const { telemetry, telemetryLoaded, telemetryLoading, refreshTelemetry } = useInspectorStore();
  const { selectedProvider, selectedModelId, selectModel } = useSessionStore();

  // The meter is always visible, so the composer needs the run telemetry even
  // when the inspector has never been opened: fetch it once (the store caches).
  useEffect(() => {
    if (!telemetryLoaded && !telemetryLoading) void refreshTelemetry();
  }, [telemetryLoaded, telemetryLoading, refreshTelemetry]);
  const providerId = selectedProvider?.has_api_key ? selectedProvider.id : null;
  const [catalog, setCatalog] = useState<{ id: string; data: ProviderModelOption[] } | null>(null);
  useEffect(() => {
    setCatalog(null);
    if (!providerId) return;
    function receive(event: Event) {
      const { detail } = event as CustomEvent<{ id: string; data: ProviderModelOption[] }>;
      if (detail.id === providerId) setCatalog(detail);
    }
    window.addEventListener('vibe:catalog', receive);
    void api.providers.models(providerId).catch(() => undefined);
    return () => window.removeEventListener('vibe:catalog', receive);
  }, [providerId]);
  const liveModel = catalog?.id === providerId
    ? catalog.data.find((item) => item.id === selectedModelId)
    : undefined;
  // VB-10 vision gate: live `/models` list wins; the shared static catalog is
  // the fail-closed fallback (unknown/custom models cannot accept images).
  const modelOptions = catalog?.id === providerId
    ? catalog.data
    : selectedProvider
      ? fallbackModelOptions(selectedProvider)
      : [];
  const visionSupported = liveModel?.supports_vision ??
    (selectedProvider && selectedModelId
      ? isVisionSupported(selectedProvider.slug, selectedModelId)
      : false);
  const imageAttached = hasImageAttachment(drafts);
  const visionBlocked = imageAttached && !visionSupported;
  const visionCandidate = findVisionModel(modelOptions, selectedModelId);
  const modelName = liveModel?.label ?? modelLabel;
  const lastRun = latestCompletedRun(telemetry?.runs);
  const sameModel = lastRun?.model_id === selectedModelId &&
    (!lastRun?.provider_id || lastRun.provider_id === providerId);
  const latestContext = sameModel ? latestRunContext(telemetry) : null;
  const limit = liveModel?.context_limit ?? latestContext?.limit ??
    (selectedProvider && selectedModelId ? getContextLimit(selectedProvider.slug, selectedModelId) : undefined);
  const context = limit ? { tokens: sameModel ? lastRun?.context_tokens ?? 0 : 0, limit } : null;

  // The meter's warning color follows the auto-compact threshold so it turns
  // amber exactly when compaction is due. Settings-synced like ContextPanel.
  const [autoCompactRatio, setAutoCompactRatio] = useState(0.8);
  useEffect(() => {
    const applySettings = (settings: { auto_compact_ratio?: number }): void => {
      if (
        typeof settings.auto_compact_ratio === 'number' &&
        settings.auto_compact_ratio >= 0.5 &&
        settings.auto_compact_ratio <= 0.95
      ) {
        setAutoCompactRatio(settings.auto_compact_ratio);
      }
    };
    void api.settings.get().then(applySettings).catch(() => {});
    return subscribeSettingsChanged(applySettings);
  }, []);
  const beamTheme = useResolvedTheme();
  const reducedMotion = usePrefersReducedMotion();
  const textareaRef = useRef<HTMLTextAreaElement>(null);
  const modelChipRef = useRef<HTMLButtonElement>(null);
  const metalReflectionTargets = useMemo(
    () => [{ ref: modelChipRef as RefObject<HTMLElement | null>, strength: 0.64 }],
    [],
  );
  const fileInputRef = useRef<HTMLInputElement>(null);
  const designInputRef = useRef<HTMLInputElement>(null);
  const menuId = useId();
  const optionRefs = useRef<Array<HTMLButtonElement | null>>([]);
  /** Enter/leave depth so moving over a child element does not flicker the hint. */
  const dragDepth = useRef(0);
  const fileCacheRef = useRef<Map<string, string[]>>(new Map());
  const pendingCaretRef = useRef<number | null>(null);
  const [dragging, setDragging] = useState(false);
  const [workspaceFiles, setWorkspaceFiles] = useState<string[]>([]);
  const [caret, setCaret] = useState(0);
  const [menuIndex, setMenuIndex] = useState(0);
  const [menuDismissed, setMenuDismissed] = useState(false);
  const [completedMentions, setCompletedMentions] = useState<CompletedMention[]>([]);
  const [slashCompleted, setSlashCompleted] = useState<string | null>(null);
  const [shellError, setShellError] = useState<string | null>(null);
  const composingRef = useRef(false);
  const previousValueRef = useRef(value);
  const pendingEditRef = useRef<{ start: number; end: number } | null>(null);

  // Auto-grow up to a cap so the canvas keeps most of the viewport.
  useEffect(() => {
    const element = textareaRef.current;
    if (!element) return;
    const resize = () => {
      element.style.height = 'auto';
      element.style.height = `${Math.min(element.scrollHeight, 180)}px`;
    };
    resize();
    let width = element.clientWidth;
    const observer = new ResizeObserver(() => {
      if (element.clientWidth === width) return;
      width = element.clientWidth;
      resize();
    });
    observer.observe(element);
    return () => observer.disconnect();
  }, [value]);

  // G2: fetch workspace files once per workspace; a switch clears stale files
  // immediately and ignores late responses from the previous workspace.
  useEffect(() => {
    if (chatMode || !workspaceId) {
      setWorkspaceFiles([]);
      return;
    }

    const cached = fileCacheRef.current.get(workspaceId);
    if (cached) {
      setWorkspaceFiles(cached);
      return;
    }

    setWorkspaceFiles([]);
    let cancelled = false;

    void api.workspaces
      .files(workspaceId, { max_depth: 4 })
      .then((result) => {
        const paths = result.files.filter((file) => file.type === 'file').map((file) => file.path);
        fileCacheRef.current.set(workspaceId, paths);
        if (!cancelled) setWorkspaceFiles(paths);
      })
      .catch(() => {
        if (!cancelled) setWorkspaceFiles([]);
      });

    return () => {
      cancelled = true;
    };
  }, [workspaceId, chatMode]);

  useEffect(() => {
    const pending = pendingCaretRef.current;
    if (pending === null || !textareaRef.current) return;
    pendingCaretRef.current = null;
    textareaRef.current.focus();
    textareaRef.current.setSelectionRange(pending, pending);
  }, [value]);

  useEffect(() => {
    setMenuIndex(0);
    setMenuDismissed(false);
  }, [value]);

  // Rebase or invalidate completed mention metadata as the draft changes, and
  // clear a completed slash command once the operator edits or replaces it.
  useEffect(() => {
    const previous = previousValueRef.current;
    if (previous === value) return;
    previousValueRef.current = value;
    const edit = pendingEditRef.current;
    pendingEditRef.current = null;
    setCompletedMentions((current) =>
      reconcileCompletedMentions(previous, value, current, edit ?? undefined),
    );
    setSlashCompleted((current) => (current !== null && value !== current ? null : current));
  }, [value]);

  // Mention/slash completion metadata is scoped to the current workspace.
  useEffect(() => {
    setCompletedMentions([]);
    setSlashCompleted(null);
    pendingEditRef.current = null;
    previousValueRef.current = value;
  }, [workspaceId]);

  const mention = useMemo(
    () => (chatMode ? null : findFileMention(value, caret, completedMentions)),
    [chatMode, value, caret, completedMentions],
  );
  const slash = useMemo(
    () =>
      slashCompleted !== null && value === slashCompleted ? null : findSlashQuery(value, caret),
    [value, caret, slashCompleted],
  );
  const fileMatches = useMemo(
    () => (mention ? filterFileMentions(workspaceFiles, mention.query) : []),
    [mention, workspaceFiles],
  );
  const slashMatches = useMemo(() => {
    const allCommands = slash ? filterSlashCommands(slash.query, hasPlanMd) : [];
    const commands = allCommands.filter(
      (command) => command.action !== 'direct' || (!chatMode && !vibeMode),
    );
    if (!chatMode) return commands;
    const chatCommands = commands.filter(
      (command) => command.command === '/compact' || command.command === '/clear',
    );
    return [...chatCommands, ...commands.filter((command) => command.command === '/explain')];
  }, [slash, chatMode, hasPlanMd]);
  const menuKind: 'file' | 'slash' | null = menuDismissed
    ? null
    : slash && slashMatches.length > 0
      ? 'slash'
      : mention && fileMatches.length > 0
        ? 'file'
        : null;
  const menuCount =
    menuKind === 'slash' ? slashMatches.length : menuKind === 'file' ? fileMatches.length : 0;
  const safeMenuIndex = menuCount > 0 ? Math.min(menuIndex, menuCount - 1) : 0;
  const menuOpen = Boolean(menuKind && menuCount > 0);

  // A composer suggestion palette sits above any open docked drawer on the
  // shared Escape stack, so Escape dismisses only the palette first.
  useEscapeKey(
    menuOpen,
    () => {
      setMenuDismissed(true);
      return true;
    },
    20,
  );

  useEffect(() => {
    if (!menuKind || menuCount === 0) return;
    optionRefs.current[safeMenuIndex]?.scrollIntoView?.({ block: 'nearest' });
  }, [menuKind, menuCount, safeMenuIndex]);

  useEffect(() => {
    setShellError(null);
  }, [mode, permissionMode, runCommandEnabled]);

  const shell = shellStateFromCapability(
    runCommandEnabled === null || runCommandEnabled === undefined
      ? 'unknown'
      : runCommandEnabled
        ? 'enabled'
        : 'disabled',
    mode,
    permissionMode,
  );
  const attachmentBlock = attachmentsBlockReason(drafts);
  // P5.7: Force mode launches a run with the composer text as the goal.
  const forceMode = !chatMode && !vibeMode && mode === 'force';
  const forceBlocked = forceMode && Boolean(force?.launching || force?.disabledReason);
  const canSendAttachments =
    hasReadyAttachments(drafts) && !attachmentBlock && !disabled && !streaming && !forceMode;
  // P4.4: in `Run /next` mode the prompt comes from PLAN.md, so Send works with
  // an empty composer (when the workspace has a runnable plan).
  const nextMode = !chatMode && mode === 'next' && hasPlanMd;
  const canSubmit =
    (value.trim().length > 0 || canSendAttachments || nextMode) &&
    !disabled &&
    !streaming &&
    !attachmentBlock &&
    !forceBlocked &&
    !visionBlocked;

  const attachmentsDisabled = disabled || streaming || forceMode;

  function handleSubmit(event?: FormEvent): void {
    event?.preventDefault();
    if (!canSubmit) return;
    const trimmed = value.trim();
    const deploymentMessage =
      !chatMode && !forceMode && shell.capability === 'disabled'
        ? shellDisabledSubmissionError(trimmed, false)
        : null;
    const disabledMessage =
      chatMode || forceMode ? null : (deploymentMessage ?? shellSubmissionError(trimmed, shell));
    if (disabledMessage) {
      setShellError(disabledMessage);
      return;
    }
    setShellError(null);
    onSubmit(trimmed);
  }

  function selectFile(path: string): void {
    if (!mention) return;
    const selected = selectFileMention(value, mention, path, completedMentions);
    pendingCaretRef.current = selected.caret;
    setCompletedMentions(selected.completed);
    setCaret(selected.caret);
    setMenuDismissed(false);
    pendingEditRef.current = null;
    previousValueRef.current = selected.value;
    onChange(selected.value);
    textareaRef.current?.focus();
  }

  function executeSlash(command: SlashCommand): void {
    setMenuDismissed(false);
    setShellError(null);
    setCompletedMentions([]);
    pendingEditRef.current = null;

    if (command.action === 'next') {
      const completed = '/next';
      pendingCaretRef.current = completed.length;
      setCaret(completed.length);
      setSlashCompleted(completed);
      previousValueRef.current = completed;
      onChange(completed);
    } else if (command.action === 'explain') {
      // VB-9: prefill the command so the user can type a file path or paste
      // an error after it; submitting /explain sends a read-only explain turn.
      const next = '/explain ';
      pendingCaretRef.current = next.length;
      setCaret(next.length);
      setSlashCompleted(next);
      previousValueRef.current = next;
      onChange(next);
    } else if (command.action === 'direct') {
      // Phase 9 MR-3/MR-5: `/direct <request>` runs one turn without planning.
      const next = '/direct ';
      pendingCaretRef.current = next.length;
      setCaret(next.length);
      setSlashCompleted(next);
      previousValueRef.current = next;
      onChange(next);
    } else {
      setSlashCompleted(null);
      setCaret(0);
      previousValueRef.current = '';
      onChange('');
      if (command.action === 'compact') {
        onCompact?.();
      } else if (command.action === 'diff') {
        onOpenFilesDrawer?.();
      } else if (command.action === 'clear') {
        onNewSession?.();
      } else if (command.action === 'mode' && command.mode) {
        onModeChange(command.mode);
      }
    }
    textareaRef.current?.focus();
  }

  function selectMenuItem(index: number): void {
    if (menuKind === 'slash') {
      const command = slashMatches[index];
      if (command) executeSlash(command);
      return;
    }
    if (menuKind === 'file') {
      const path = fileMatches[index];
      if (path) selectFile(path);
    }
  }

  function handleKeyDown(event: KeyboardEvent<HTMLTextAreaElement>): void {
    // Never hijack keys while an IME composition is active (e.g. CJK input).
    if (composingRef.current || event.nativeEvent.isComposing || event.keyCode === 229) {
      return;
    }

    // Shift+Enter always inserts a newline, even while a palette is open; it
    // never accepts a suggestion, runs a slash command, or submits.
    if (event.key === 'Enter' && event.shiftKey) return;

    if (menuKind && menuCount > 0) {
      if (event.key === 'ArrowDown') {
        event.preventDefault();
        setMenuIndex((current) => (current + 1) % menuCount);
        return;
      }
      if (event.key === 'ArrowUp') {
        event.preventDefault();
        setMenuIndex((current) => (current - 1 + menuCount) % menuCount);
        return;
      }
      if (event.key === 'Enter' || event.key === 'Tab') {
        event.preventDefault();
        selectMenuItem(safeMenuIndex);
        return;
      }
      if (event.key === 'Escape') {
        event.preventDefault();
        setMenuDismissed(true);
        return;
      }
    }

    if (event.key === 'Enter' && !event.shiftKey) {
      event.preventDefault();
      handleSubmit();
    }
  }

  function pickFiles(files: FileList | null): void {
    if (!files || files.length === 0 || !onAddFiles) return;
    onAddFiles(Array.from(files));
  }

  /** VB-10: attach the chosen design screenshot and set the prompt template. */
  function pickDesignFile(files: FileList | null): void {
    if (!files || files.length === 0 || !onAddFiles) return;
    const file = files[0];
    if (!file) return;
    onAddFiles([file], { purpose: 'design' });
    onChange(buildMatchDesignPrompt(value));
    textareaRef.current?.focus();
  }

  function switchToVisionModel(): void {
    if (visionCandidate && selectedProvider) {
      selectModel(selectedProvider.id, visionCandidate.id);
      return;
    }
    if (modelChipRef.current) onOpenProviderModal(modelChipRef.current);
  }

  /** F5: drop is scoped to the composer; anything dropped outside is ignored. */
  function handleDragEnter(event: DragEvent<HTMLFormElement>): void {
    if (attachmentsDisabled || !onAddFiles) return;
    if (!event.dataTransfer.types.includes('Files')) return;
    event.preventDefault();
    dragDepth.current += 1;
    setDragging(true);
  }

  function handleDragOver(event: DragEvent<HTMLFormElement>): void {
    if (attachmentsDisabled || !onAddFiles) return;
    if (!event.dataTransfer.types.includes('Files')) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = 'copy';
  }

  function handleDragLeave(event: DragEvent<HTMLFormElement>): void {
    if (!onAddFiles) return;
    event.preventDefault();
    dragDepth.current = Math.max(0, dragDepth.current - 1);
    if (dragDepth.current === 0) setDragging(false);
  }

  function handleDrop(event: DragEvent<HTMLFormElement>): void {
    if (attachmentsDisabled || !onAddFiles) return;
    event.preventDefault();
    dragDepth.current = 0;
    setDragging(false);
    pickFiles(event.dataTransfer.files);
  }

  /** F5: an image pasted into the textarea uploads like a picked screenshot. */
  function handlePaste(event: ClipboardEvent<HTMLTextAreaElement>): void {
    if (attachmentsDisabled || !onAddFiles) return;

    const items = Array.from(event.clipboardData?.items ?? []);
    const images = items
      .filter((item) => item.kind === 'file' && item.type.startsWith('image/'))
      .map((item) => item.getAsFile())
      .filter((file): file is File => file !== null);

    if (images.length === 0) return;

    event.preventDefault();
    onAddFiles(images.map((file, index) => renamedFile(file, pastedImageName(file, index))));
  }

  return (
    <div
      className={cn(
        'mx-auto flex w-full min-w-0 flex-col gap-2 px-6 pb-[max(1rem,env(safe-area-inset-bottom))] max-sm:px-3 sm:px-8 @container/composer',
        CANVAS_MAX_WIDTH,
      )}
    >
      {providerNeedsKey ? (
        <div
          role="status"
          className="flex flex-wrap items-center justify-between gap-2 rounded-lg bg-primary-surface px-3 py-2 text-ui text-foreground [overflow-wrap:anywhere]"
        >
          <span>Add an API key to use {providerLabel}.</span>
          <button
            type="button"
            onClick={(event) => onOpenProviderModal(event.currentTarget)}
            className="rounded-md border border-primary-border px-2.5 py-1 text-ui font-medium text-primary-text transition-colors duration-150 hover:bg-card focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
          >
            Add key
          </button>
        </div>
      ) : null}
      {visionBlocked ? (
        <div
          data-vision-gate
          role="alert"
          className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-warning-border bg-warning-bg px-3 py-2 text-ui text-warning-text"
        >
          <span className="min-w-0 flex-1 [overflow-wrap:anywhere]">
            {visionGateMessage(modelName)}
          </span>
          <button
            type="button"
            data-switch-vision-model
            onClick={switchToVisionModel}
            className="shrink-0 rounded-md border border-warning-border bg-card px-2.5 py-1 text-ui font-medium text-warning-text transition-colors duration-150 hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
          >
            {visionCandidate ? `Switch to ${visionCandidate.label}` : 'Choose a vision model'}
          </button>
        </div>
      ) : null}
      {menuKind && menuCount > 0 ? (
        <div
          id={menuId}
          role="listbox"
          aria-label={menuKind === 'file' ? 'File mentions' : 'Slash commands'}
          className="max-h-64 overflow-y-auto overscroll-contain rounded-lg border border-border bg-popover p-1"
        >
          {menuKind === 'file'
            ? fileMatches.map((path, index) => (
                <button
                  key={path}
                  id={`${menuId}-option-${index}`}
                  ref={(element) => {
                    optionRefs.current[index] = element;
                  }}
                  type="button"
                  role="option"
                  tabIndex={-1}
                  aria-selected={index === safeMenuIndex}
                  onMouseDown={(event) => event.preventDefault()}
                  onClick={() => selectFile(path)}
                  className={cn(
                    'flex w-full items-center rounded-md px-2 py-1.5 text-start font-mono text-code transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
                    index === safeMenuIndex
                      ? 'bg-muted text-foreground'
                      : 'text-muted-foreground hover:bg-muted hover:text-foreground',
                  )}
                >
                  <span className="truncate">@{path}</span>
                </button>
              ))
            : slashMatches.map((command, index) => (
                <button
                  key={command.command}
                  id={`${menuId}-option-${index}`}
                  ref={(element) => {
                    optionRefs.current[index] = element;
                  }}
                  type="button"
                  role="option"
                  tabIndex={-1}
                  aria-selected={index === safeMenuIndex}
                  onMouseDown={(event) => event.preventDefault()}
                  onClick={() => executeSlash(command)}
                  className={cn(
                    'flex w-full items-center justify-between gap-2 rounded-md px-2 py-1.5 text-start transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
                    index === safeMenuIndex
                      ? 'bg-muted text-foreground'
                      : 'text-muted-foreground hover:bg-muted hover:text-foreground',
                  )}
                >
                  <span className="shrink-0 font-mono text-code text-foreground">
                    {command.command}
                  </span>
                  <span className="min-w-0 truncate text-micro text-muted-foreground">
                    {command.action === 'compact' && compacting
                      ? 'Summarizing…'
                      : command.description}
                  </span>
                </button>
              ))}
        </div>
      ) : null}
      <BorderBeam
        size="md"
        colorVariant="mono"
        strength={0.4}
        theme={beamTheme}
        active={streaming && !reducedMotion}
        borderRadius={19}
        className="-m-[3px] p-[3px]"
      >
      <form
        onSubmit={handleSubmit}
        onDragEnter={handleDragEnter}
        onDragOver={handleDragOver}
        onDragLeave={handleDragLeave}
        onDrop={handleDrop}
        className={cn(
          'composer-surface relative rounded-2xl border bg-card transition-colors duration-150',
          error || failed ? 'border-error-border' : 'border-border focus-within:border-ring',
          dragging && 'border-ring',
        )}
      >
        {dragging ? (
          <div
            aria-hidden="true"
            className="pointer-events-none absolute inset-0 z-10 flex items-center justify-center rounded-2xl bg-muted"
          >
            <span className="text-ui text-muted-foreground">Drop to attach</span>
          </div>
        ) : null}

        {forceMode && force ? (
          <ForceLaunchRow
            workerCount={force.workerCount}
            onWorkerCountChange={force.onWorkerCountChange}
            maxTurns={force.maxTurns}
            onMaxTurnsChange={force.onMaxTurnsChange}
            wallClockSeconds={force.wallClockSeconds}
            maxWorkers={force.maxWorkers}
            disabledReason={force.disabledReason}
            launching={force.launching}
            disabled={disabled}
          />
        ) : null}
        <AttachmentBar
          drafts={drafts}
          onRemove={(localId) => onRemoveAttachment?.(localId)}
          onRetry={(localId) => onRetryAttachment?.(localId)}
          disabled={attachmentsDisabled}
        />
        <label htmlFor="composer-input" className="sr-only">
          Prompt the agent
        </label>

        <Textarea
          id="composer-input"
          ref={textareaRef}
          aria-autocomplete="list"
          aria-haspopup="listbox"
          aria-controls={menuKind && menuCount > 0 ? menuId : undefined}
          aria-activedescendant={
            menuKind && menuCount > 0 ? `${menuId}-option-${safeMenuIndex}` : undefined
          }
          value={value}
          onChange={(event) => {
            const next = event.target.value;
            const selectionStart = event.target.selectionStart ?? next.length;
            const native = event.nativeEvent as InputEvent;
            pendingEditRef.current = inferTextEdit(
              value,
              next,
              selectionStart,
              native.inputType,
              native.data,
            );
            setCaret(selectionStart);
            setShellError(null);
            onChange(next);
          }}
          onSelect={(event) => setCaret(event.currentTarget.selectionStart ?? 0)}
          onKeyDown={handleKeyDown}
          onCompositionStart={() => {
            composingRef.current = true;
          }}
          onCompositionEnd={() => {
            composingRef.current = false;
          }}
          onPaste={handlePaste}
          rows={1}
          placeholder={
            chatMode
              ? 'Ask anything…'
              : forceMode
                ? 'Describe what you want the team to do…'
                : nextMode
                  ? 'Run the next task from PLAN.md'
                  : 'Ask anything, @ to mention files, / for commands'
          }
          className="composer-input max-h-[min(180px,28dvh)] min-h-12 resize-none border-0 bg-transparent px-3.5 pt-3 text-body shadow-none focus-visible:ring-0"
        />

        {shellError ? (
          <p role="alert" className="px-3.5 pb-1 pt-0.5 text-micro text-error-text">
            {shellError}
          </p>
        ) : null}

        {error ? (
          <p role="alert" className="px-3.5 pb-1 pt-0.5 text-micro text-error-text">
            {error}
          </p>
        ) : null}

        <div className="flex flex-wrap items-center gap-x-1.5 gap-y-2 px-2.5 pb-2.5 pt-1">
          <div className="flex shrink-0 items-center gap-1.5">
            <input
              ref={fileInputRef}
              type="file"
              multiple
              accept={ATTACHMENT_ACCEPT}
              className="sr-only"
              aria-label="Attach files"
              tabIndex={-1}
              disabled={attachmentsDisabled}
              onChange={(event) => {
                pickFiles(event.target.files);
                // Reset so picking the same file again still fires `change`.
                event.target.value = '';
              }}
            />
            <button
              type="button"
              aria-label="Attach files"
              disabled={attachmentsDisabled}
              onClick={() => fileInputRef.current?.click()}
              className="flex h-8 w-8 shrink-0 items-center justify-center rounded-full border border-border text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-60"
            >
              <Plus aria-hidden="true" className="h-4 w-4" />
            </button>

            {!chatMode ? (
              <>
                <input
                  ref={designInputRef}
                  type="file"
                  accept={MATCH_DESIGN_ACCEPT}
                  className="sr-only"
                  aria-label="Choose a design screenshot"
                  tabIndex={-1}
                  disabled={attachmentsDisabled || !onAddFiles}
                  onChange={(event) => {
                    pickDesignFile(event.target.files);
                    event.target.value = '';
                  }}
                />
                <button
                  type="button"
                  data-match-design
                  aria-label="Match this design"
                  title="Attach a screenshot and set a prompt to match it"
                  disabled={attachmentsDisabled || !onAddFiles}
                  onClick={() => designInputRef.current?.click()}
                  className="flex h-8 shrink-0 items-center gap-1.5 rounded-full border border-border px-3 text-ui text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-60"
                >
                  <Image aria-hidden="true" className="h-4 w-4" />
                  <span className="hidden sm:inline">Match this design</span>
                </button>
              </>
            ) : null}

            {!chatMode && vibeMode ? (
              <span
                aria-label={`Mode: ${SESSION_MODE_LABELS[mode]}`}
                className="flex h-8 shrink-0 items-center gap-1.5 rounded-full border border-border bg-muted px-3 text-ui text-foreground"
              >
                <span>{SESSION_MODE_LABELS[mode]}</span>
              </span>
            ) : null}
            {!chatMode && !vibeMode ? (
              <DropdownMenu>
                <DropdownMenuTrigger
                  aria-label={`Mode: ${SESSION_MODE_LABELS[mode]}`}
                  className="flex h-8 shrink-0 items-center gap-1.5 rounded-full border border-border bg-muted px-3 text-ui text-foreground transition-colors duration-150 hover:border-border-strong data-open:border-border-strong data-open:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                >
                  <span>{SESSION_MODE_LABELS[mode]}</span>
                  <ChevronDown aria-hidden="true" className="h-3 w-3 opacity-70" />
                </DropdownMenuTrigger>

                <DropdownMenuContent side="top" align="start" className="min-w-[160px]">
                  <DropdownMenuRadioGroup
                    value={mode}
                    onValueChange={(next) => onModeChange(next as SessionMode)}
                  >
                    {visibleCodeModes(hasPlanMd).map((option) => (
                      <DropdownMenuRadioItem
                        key={option}
                        value={option}
                        className="text-muted-foreground"
                      >
                        {SESSION_MODE_LABELS[option]}
                      </DropdownMenuRadioItem>
                    ))}
                  </DropdownMenuRadioGroup>
                </DropdownMenuContent>
              </DropdownMenu>
            ) : null}
          </div>

          <div className="order-last flex w-full min-w-0 flex-wrap items-center gap-1.5 @lg/composer:order-none @lg/composer:w-auto @lg/composer:flex-auto">
            {!chatMode && !vibeMode ? (
              <PermissionSelector
                value={permissionMode}
                onChange={onPermissionChange}
                disabled={streaming || permissionDisabled}
              />
            ) : null}

            <button
              ref={modelChipRef}
              type="button"
              onClick={(event) => onOpenProviderModal(event.currentTarget)}
              aria-label={`Provider and model: ${providerLabel}, ${modelLabel}, reasoning effort ${REASONING_EFFORT_LABELS[reasoningEffort]}`}
              className="flex h-8 min-w-0 max-w-full shrink-0 items-center gap-1.5 rounded-full border border-border bg-muted px-3 text-ui text-muted-foreground transition-colors duration-150 hover:border-border-strong hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
              title={`Choose provider, model and reasoning effort — ${providerLabel} · ${liveModel?.label ?? modelLabel}`}
            >
              <Sparkles aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />
              <span className="min-w-0 max-w-[140px] truncate font-mono text-code text-foreground">
                {liveModel?.label ?? modelLabel}
              </span>
              {rolePresetLabel ? (
                <span
                  data-role-preset-label
                  className="hidden shrink-0 rounded-full border border-primary-border bg-primary-surface px-1.5 py-0.5 text-micro text-primary-text @xl/composer:inline"
                >
                  {rolePresetLabel}
                </span>
              ) : null}
              <span className="hidden shrink-0 text-code text-muted-foreground @2xl/composer:inline">
                {REASONING_EFFORT_LABELS[reasoningEffort]}
              </span>
            </button>
          </div>

          <div className="ms-auto flex shrink-0 items-center gap-3">
            {context ? (
              <ContextMeter
                segments={[{ key: 'conversation', label: 'Conversation', tokens: context.tokens }]}
                limit={context.limit}
                align="end"
                warnAt={autoCompactRatio}
                onCompact={onCompact ?? undefined}
                compacting={compacting}
              />
            ) : null}
            {forceMode ? (
              <Button
                type="submit"
                disabled={!canSubmit}
                aria-label="Launch force"
                aria-busy={force?.launching || undefined}
                size="sm"
                className="bg-primary text-primary-foreground hover:bg-primary-hover"
              >
                {force?.launching ? (
                  <span
                    aria-hidden="true"
                    className="h-3 w-3 animate-spin rounded-full border-2 border-current border-t-transparent motion-reduce:animate-none"
                  />
                ) : null}
                <span>{force?.launching ? 'Launching…' : 'Launch force'}</span>
              </Button>
            ) : streaming ? (
              <Button
                type="button"
                onClick={onStop}
                aria-label="Stop the run"
                size="icon-sm"
                className="bg-primary text-primary-foreground hover:bg-primary-hover"
              >
                <Stop aria-hidden="true" className="fill-current" />
              </Button>
            ) : (
              <MetalSendButton
                disabled={!canSubmit}
                theme={beamTheme}
                reducedMotion={reducedMotion}
                reflectionTargets={metalReflectionTargets}
              />
            )}
          </div>
        </div>
      </form>
      </BorderBeam>
    </div>
  );
}
