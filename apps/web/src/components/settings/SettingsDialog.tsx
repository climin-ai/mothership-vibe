import { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react';
import { Check, Close, Lock, Search, Plus, Trash } from '@neaticons/react';
import { Liquid } from 'liquid-gooey';
import { Spinner } from '@/components/ui/spinner';
import { Button } from '@/components/ui/button';
import {
  REASONING_EFFORTS,
  REASONING_EFFORT_LABELS,
  SESSION_MODE_LABELS,
  type ProviderModelOption,
  type ReasoningEffort,
} from '@mothership/shared';
import { ApiClientError, api, type AppSettings, type SettingsPatch } from '@/lib/api';
import {
  SETTINGS_SECTIONS,
  SETTINGS_SECTION_GROUPS,
  type SettingsSection,
} from '@/lib/settings-sections';
import { notifySettingsChanged } from '@/lib/settings-sync';
import { cn, formatBytes } from '@/lib/utils';
import {
  getThemePreference,
  setThemePreference,
  THEME_PREFERENCES,
  type ThemePreference,
} from '@/lib/theme';
import { DEFAULT_SIDEBAR_WIDTH, setPreferences, usePreferences } from '@/lib/preferences';
import {
  countModelsByPricing,
  emptyModelsMessage,
  fallbackModelOptions,
  filterModels,
  type PricingFilter,
} from '@/lib/model-filters';
import { buildProviderCreateInput } from '@/lib/provider-form';
import { shellCapability, shellPolicyHelper, shellPolicyLabel } from '@/lib/capabilities';
import { getTabbableElements, isTabbableElement, isVisibleElement } from '@/lib/focus';
import { useEscapeKey } from '@/hooks/use-escape-key';
import { resetWelcomeTour } from '@/lib/welcome-tour';
import { VibeGlyph } from '@/components/brand/VibeGlyph';
import { SHORTCUTS as SHORTCUT_DEFS, SHORTCUT_MAP_EXTRAS } from '@/lib/shortcuts';
import { RemoveWorkspaceDialog } from '@/components/modals/RemoveWorkspaceDialog';
import { useSessionStore } from '@/store/session-store';
import { useWorkspaceStore } from '@/store/workspace-store';

/**
 * G5 — full-pane Settings workspace (OpenCode-inspired).
 *
 * Replaces the small appearance popup with a responsive left rail + content
 * pane: General, Appearance, Shortcuts, AI providers, Models, Projects,
 * Commands, Security and About. The Appearance radio group preserves the E4
 * WCAG-verified ARIA/keyboard contract verbatim.
 */
const SECTIONS = SETTINGS_SECTIONS;

/** Visual grouping in the settings rail, separated by hairlines. */
const SECTION_GROUPS = SETTINGS_SECTION_GROUPS;

const OPTIONS: Array<{ value: ThemePreference; label: string; description: string }> = [
  { value: 'dark', label: 'Dark', description: 'Dark theme' },
  { value: 'light', label: 'Light', description: 'Light theme' },
  { value: 'system', label: 'System', description: 'Match your device' },
];

const POPULAR_PROVIDERS = [
  {
    name: 'Climin AI Gateway',
    baseUrl: 'https://api.climin.ai/v1',
    defaultModel: 'climin/code-fast',
  },
  {
    name: 'Fireworks Nexus',
    baseUrl: 'https://api.fireworks.ai/inference/v1',
    defaultModel: 'auto',
  },
  {
    name: 'OpenRouter',
    baseUrl: 'https://openrouter.ai/api/v1',
    defaultModel: 'openai/gpt-4o-mini',
  },
  { name: 'OpenAI', baseUrl: 'https://api.openai.com/v1', defaultModel: 'gpt-4o-mini' },
  {
    name: 'Groq',
    baseUrl: 'https://api.groq.com/openai/v1',
    defaultModel: 'llama-3.3-70b-versatile',
  },
  {
    name: 'Together AI',
    baseUrl: 'https://api.together.xyz/v1',
    defaultModel: 'meta-llama/Llama-3.3-70B-Instruct-Turbo',
  },
  {
    name: 'Custom OpenAI API',
    baseUrl: 'https://api.openai.com/v1',
    defaultModel: 'gpt-4o',
  },
];

const SHORTCUTS: Array<{ keys: string; action: string }> = [
  ...SHORTCUT_DEFS.map((shortcut) => ({ keys: shortcut.keys, action: shortcut.label })),
  ...SHORTCUT_MAP_EXTRAS.map((extra) => ({ keys: extra.keys, action: extra.label })),
];

const fieldClass =
  'min-w-0 rounded-md border border-border-strong bg-background px-2 py-1 font-mono text-code text-foreground placeholder:text-muted-foreground transition-colors duration-150 hover:border-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:bg-sidebar';

const buttonClass =
  'flex items-center justify-center gap-1.5 rounded-md border border-border bg-card px-2.5 py-1.5 text-ui text-foreground transition-colors duration-150 hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:text-muted-foreground';

export function SettingsDialog({
  onOpenTour,
}: {
  onOpenTour?: (trigger?: HTMLElement | null) => void;
}) {
  const {
    settingsOpen,
    setSettingsOpen,
    settingsTrigger,
    settingsSection,
    clearSettingsSection,
    workspaces,
    system,
    healthy,
    healthLoading,
    refreshSystem,
    openFolder,
  } = useWorkspaceStore();
  const { providers, refreshProviders, selectProvider } = useSessionStore();
  const preferences = usePreferences();

  const [activeSection, setActiveSection] = useState<SettingsSection>('preferences');
  const [sectionQuery, setSectionQuery] = useState('');
  const [preference, setPreference] = useState<ThemePreference>(() => getThemePreference());
  const labelId = useId();
  const descriptionId = useId();
  const searchId = useId();
  const optionRefs = useRef<Array<HTMLButtonElement | null>>([]);

  const [providerKeys, setProviderKeys] = useState<Record<string, string>>({});
  const [savingProviderId, setSavingProviderId] = useState<string | null>(null);
  const [providerError, setProviderError] = useState<string | null>(null);
  const [providerNotice, setProviderNotice] = useState<string | null>(null);
  const [confirmRemoveProviderId, setConfirmRemoveProviderId] = useState<string | null>(null);
  const [providerActionId, setProviderActionId] = useState<string | null>(null);
  const [providerActionKind, setProviderActionKind] = useState<
    'default' | 'remove' | 'protocol' | null
  >(null);
  const [modelActionId, setModelActionId] = useState<string | null>(null);
  const [connectOpen, setConnectOpen] = useState(false);
  const [connectName, setConnectName] = useState('');
  const [connectBaseUrl, setConnectBaseUrl] = useState('');
  const [connectDefaultModel, setConnectDefaultModel] = useState('');
  const [connectApiKey, setConnectApiKey] = useState('');
  const [connectIsDefault, setConnectIsDefault] = useState(false);
  const [connectError, setConnectError] = useState<string | null>(null);
  const [connecting, setConnecting] = useState(false);

  // P2.7 — Shell & Sandbox settings (app_settings via GET/PATCH /settings).
  const [appSettings, setAppSettings] = useState<AppSettings | null>(null);
  const [shellSaving, setShellSaving] = useState<
    'toggle' | 'timeout' | 'mode' | 'auto_compact' | null
  >(null);
  const [shellError, setShellError] = useState<string | null>(null);
  const [shellNotice, setShellNotice] = useState<string | null>(null);
  const [timeoutDraft, setTimeoutDraft] = useState('60');

  const [settingsModels, setSettingsModels] = useState<Record<string, ProviderModelOption[]>>({});
  const [settingsModelMeta, setSettingsModelMeta] = useState<
    Record<string, { source: string; warning?: string }>
  >({});
  const [settingsModelLoading, setSettingsModelLoading] = useState<Record<string, boolean>>({});
  const [modelsRefreshing, setModelsRefreshing] = useState(false);
  const settingsModelsLoadedRef = useRef<Set<string>>(new Set());
  const modelInFlightRef = useRef<Set<string>>(new Set());
  const [modelQuery, setModelQuery] = useState('');
  const [modelPricingFilter, setModelPricingFilter] = useState<PricingFilter>('all');
  const [modelError, setModelError] = useState<string | null>(null);
  const modelSeqRef = useRef<Map<string, number>>(new Map());

  const [projectQuery, setProjectQuery] = useState('');
  const [removeTarget, setRemoveTarget] = useState<(typeof workspaces)[number] | null>(null);
  const [removeOpen, setRemoveOpen] = useState(false);

  const filteredSections = useMemo(() => {
    const needle = sectionQuery.trim().toLowerCase();
    if (needle.length === 0) return SECTIONS;
    return SECTIONS.filter((section) => section.label.toLowerCase().includes(needle));
  }, [sectionQuery]);
  const groupedSections = SECTION_GROUPS.map((group) =>
    filteredSections.filter((section) => group.includes(section.id)),
  ).filter((group) => group.length > 0);
  const activeSectionVisible = filteredSections.some((section) => section.id === activeSection);
  const showSearchFallback = sectionQuery.trim().length > 0 && !activeSectionVisible;

  const loadProviderModels = useCallback(
    async (providerId: string, force = false): Promise<void> => {
      if (modelInFlightRef.current.has(providerId)) return;
      if (!force && settingsModelsLoadedRef.current.has(providerId)) return;

      modelInFlightRef.current.add(providerId);
      const sequence = (modelSeqRef.current.get(providerId) ?? 0) + 1;
      modelSeqRef.current.set(providerId, sequence);
      setSettingsModelLoading((current) => ({ ...current, [providerId]: true }));
      try {
        const response = await api.providers.models(providerId);
        if (modelSeqRef.current.get(providerId) !== sequence) return;
        settingsModelsLoadedRef.current.add(providerId);
        setSettingsModels((current) => ({ ...current, [providerId]: response.data }));
        setSettingsModelMeta((current) => ({
          ...current,
          [providerId]: {
            source: response.source,
            ...(response.warning ? { warning: response.warning } : {}),
          },
        }));
      } catch (caught) {
        if (modelSeqRef.current.get(providerId) !== sequence) return;
        settingsModelsLoadedRef.current.delete(providerId);
        setSettingsModelMeta((current) => ({
          ...current,
          [providerId]: {
            source: 'fallback',
            warning:
              caught instanceof ApiClientError
                ? caught.message
                : 'Could not load models from this provider. Showing saved models.',
          },
        }));
      } finally {
        modelInFlightRef.current.delete(providerId);
        if (modelSeqRef.current.get(providerId) === sequence) {
          setSettingsModelLoading((current) => ({ ...current, [providerId]: false }));
        }
      }
    },
    [],
  );

  async function refreshAllModels(): Promise<void> {
    if (modelsRefreshing) return;
    const connected = providers.filter((provider) => provider.has_api_key);
    if (connected.length === 0) return;
    setModelsRefreshing(true);
    try {
      await Promise.allSettled(connected.map((provider) => loadProviderModels(provider.id, true)));
    } finally {
      setModelsRefreshing(false);
    }
  }

  // Opening settings re-reads the preference so it can never show stale state.
  useEffect(() => {
    if (settingsOpen) setPreference(getThemePreference());
  }, [settingsOpen]);

  // P4.5: re-read GET /system on open so the Security section's keyring and
  // automation-sidecar reachability reflect the sidecars' current state.
  useEffect(() => {
    if (settingsOpen) void refreshSystem();
  }, [settingsOpen, refreshSystem]);

  // P3.10: the native Help → About menu opens Settings on a specific section.
  useEffect(() => {
    function onSection(event: Event): void {
      const detail = (event as CustomEvent<{ section?: string }>).detail;
      const section = SECTIONS.find((entry) => entry.id === detail?.section)?.id;
      if (section) {
        setSectionQuery('');
        setActiveSection(section);
      }
    }
    window.addEventListener('vibe:settings-section', onSection);
    return () => window.removeEventListener('vibe:settings-section', onSection);
  }, []);

  const panelRef = useRef<HTMLElement | null>(null);
  const pendingRestoreRef = useRef<HTMLElement | null>(null);

  useEffect(() => {
    if (!settingsOpen) return;
    if (settingsSection) {
      setSectionQuery('');
      setActiveSection(settingsSection);
      clearSettingsSection();
    }
    // Move focus into the full-pane Settings workspace when it opens.
    panelRef.current?.focus();
  }, [settingsOpen, settingsSection, clearSettingsSection]);

  // Escape (event.key === 'Escape') closes only the topmost Settings layer. A
  // nested confirm dialog (removeOpen) owns Escape itself; inline confirm/connect
  // forms close first.
  useEscapeKey(
    settingsOpen,
    () => {
      if (removeOpen) return false;
      if (confirmRemoveProviderId) {
        const providerId = confirmRemoveProviderId;
        setConfirmRemoveProviderId(null);
        requestAnimationFrame(() => {
          const trigger = Array.from(
            panelRef.current?.querySelectorAll<HTMLElement>('[data-provider-remove-trigger]') ?? [],
          ).find((element) => element.dataset.providerRemoveTrigger === providerId);
          trigger?.focus();
        });
        return true;
      }
      if (connectOpen) {
        setConnectOpen(false);
        setConnectApiKey('');
        setConnectError(null);
        return true;
      }
      closeSettings();
      return true;
    },
    30,
  );

  useEffect(() => {
    if (!settingsOpen) return;
    function onKeyDown(event: KeyboardEvent): void {
      if (event.key !== 'Tab' || !panelRef.current || removeOpen) return;
      const focusable = getTabbableElements(panelRef.current);
      if (focusable.length === 0) return;
      const first = focusable[0] as HTMLElement;
      const last = focusable[focusable.length - 1] as HTMLElement;
      const active = document.activeElement;
      if (event.shiftKey && (active === first || !panelRef.current.contains(active))) {
        event.preventDefault();
        last.focus();
      } else if (!event.shiftKey && (active === last || !panelRef.current.contains(active))) {
        event.preventDefault();
        first.focus();
      }
    }
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [settingsOpen, removeOpen]);

  const connectedProviderKey = providers
    .filter((provider) => provider.has_api_key)
    .map((provider) => provider.id)
    .join(',');

  useEffect(() => {
    if (!settingsOpen || activeSection !== 'models') return;
    const connected = providers.filter((provider) => provider.has_api_key);
    setSettingsModels((current) => {
      const next = { ...current };
      for (const provider of connected) {
        if (!next[provider.id]) next[provider.id] = fallbackModelOptions(provider);
      }
      return next;
    });
    for (const provider of connected) void loadProviderModels(provider.id);
  }, [settingsOpen, activeSection, connectedProviderKey, loadProviderModels]);

  function clearSensitiveDrafts(): void {
    setProviderKeys({});
    setConnectApiKey('');
    setConnectError(null);
    setConfirmRemoveProviderId(null);
  }

  function closeSettings({ restoreFocus = true }: { restoreFocus?: boolean } = {}): void {
    clearSensitiveDrafts();
    setSectionQuery('');
    pendingRestoreRef.current = restoreFocus ? settingsTrigger : null;
    setSettingsOpen(false);
  }

  // Focus restoration runs after the overlay has closed. If the opening trigger
  // was the mobile sidebar Settings button (now hidden), fall back to the
  // visible mobile sidebar trigger. A tour opened from Settings takes over focus
  // restoration instead of competing with this effect.
  useEffect(() => {
    if (settingsOpen) return;
    const pending = pendingRestoreRef.current;
    if (!pending) return;
    pendingRestoreRef.current = null;
    const frame = requestAnimationFrame(() => {
      if (isVisibleElement(settingsTrigger) && isTabbableElement(settingsTrigger)) {
        settingsTrigger?.focus();
        return;
      }
      const fallback = document.getElementById('mobile-sidebar-trigger');
      if (isVisibleElement(fallback) && isTabbableElement(fallback)) {
        fallback.focus();
        return;
      }
      if (isVisibleElement(pending) && isTabbableElement(pending)) pending.focus();
    });
    return () => cancelAnimationFrame(frame);
  }, [settingsOpen, settingsTrigger]);

  // P2.7/P6.1 — load the persisted app settings when Shell & Sandbox or
  // Providers opens (shell policy + the default provider selection).
  useEffect(() => {
    if (!settingsOpen || (activeSection !== 'server' && activeSection !== 'providers')) return;
    let cancelled = false;
    setShellError(null);
    setShellNotice(null);
    void (async () => {
      try {
        const current = await api.settings.get();
        if (cancelled) return;
        setAppSettings(current);
        setTimeoutDraft(String(current.shell_timeout_seconds));
      } catch (caught) {
        if (!cancelled) {
          setShellError(
            caught instanceof ApiClientError
              ? caught.message
              : 'Could not load the shell settings.',
          );
        }
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [settingsOpen, activeSection]);

  // Any path that closes Settings drops secret drafts from memory.
  useEffect(() => {
    if (settingsOpen) return;
    setProviderKeys({});
    setConnectApiKey('');
    setConnectError(null);
    setConfirmRemoveProviderId(null);
    setConnectOpen(false);
    setModelsRefreshing(false);
    setSectionQuery('');
  }, [settingsOpen]);

  function choose(next: ThemePreference, focus = false): void {
    setThemePreference(next);
    setPreference(getThemePreference());
    if (focus) {
      const index = THEME_PREFERENCES.indexOf(next);
      optionRefs.current[index]?.focus();
    }
  }

  const onOptionKeyDown = (event: React.KeyboardEvent<HTMLButtonElement>, index: number): void => {
    const count = OPTIONS.length;
    let next: number | null = null;
    if (event.key === 'ArrowDown' || event.key === 'ArrowRight') next = (index + 1) % count;
    else if (event.key === 'ArrowUp' || event.key === 'ArrowLeft')
      next = (index - 1 + count) % count;
    else if (event.key === 'Home') next = 0;
    else if (event.key === 'End') next = count - 1;
    if (next === null) return;
    event.preventDefault();
    const option = OPTIONS[next];
    if (option) choose(option.value, true);
  };

  function startConnect(preset: (typeof POPULAR_PROVIDERS)[number]): void {
    setConnectOpen(true);
    setConnectName(preset.name);
    setConnectBaseUrl(preset.baseUrl);
    setConnectDefaultModel(preset.defaultModel);
    setConnectApiKey('');
    setConnectIsDefault(false);
    setConnectError(null);
    setProviderError(null);
  }

  async function handleConnectSubmit(event: React.FormEvent<HTMLFormElement>): Promise<void> {
    event.preventDefault();
    if (connecting) return;
    const built = buildProviderCreateInput({
      name: connectName,
      baseUrl: connectBaseUrl,
      defaultModel: connectDefaultModel,
      apiKey: connectApiKey,
      isDefault: connectIsDefault,
    });
    if (!built.input) {
      setConnectError(built.error);
      return;
    }
    setConnecting(true);
    setConnectError(null);
    try {
      const created = await api.providers.create(built.input);
      await refreshProviders();
      if (built.input.is_default) selectProvider(created.id);
      setConnectOpen(false);
      setConnectApiKey('');
      setProviderNotice(`${connectName.trim()} connected.`);
    } catch (caught) {
      setConnectError(
        caught instanceof ApiClientError ? caught.message : 'Could not add the provider.',
      );
    } finally {
      setConnecting(false);
    }
  }

  async function handleSaveProviderKey(providerId: string): Promise<void> {
    const value = (providerKeys[providerId] ?? '').trim();
    if (value.length === 0 || savingProviderId) return;
    setSavingProviderId(providerId);
    setProviderError(null);
    try {
      await api.providers.update(providerId, { api_key: value });
      setProviderKeys((current) => ({ ...current, [providerId]: '' }));
      await refreshProviders();
    } catch (caught) {
      setProviderError(
        caught instanceof ApiClientError ? caught.message : 'Could not save the API key.',
      );
    } finally {
      setSavingProviderId(null);
    }
  }

  async function handleProviderProtocolChange(
    providerId: string,
    protocol: 'auto' | 'openai' | 'messages',
  ): Promise<void> {
    if (providerActionId) return;
    setProviderActionId(providerId);
    setProviderActionKind('protocol');
    setProviderError(null);
    try {
      await api.providers.update(providerId, { protocol });
      await refreshProviders();
    } catch (caught) {
      setProviderError(
        caught instanceof ApiClientError ? caught.message : 'Could not update the provider protocol.',
      );
    } finally {
      setProviderActionId(null);
      setProviderActionKind(null);
    }
  }

  async function handleSetDefaultProvider(providerId: string): Promise<void> {
    if (providerActionId) return;
    setProviderActionId(providerId);
    setProviderActionKind('default');
    setProviderError(null);
    try {
      await api.providers.update(providerId, { is_default: true });
      await refreshProviders();
      selectProvider(providerId);
      // The server mirrors providers.is_default into app_settings; keep the
      // Default provider select in step without waiting for a re-read.
      setAppSettings((current) =>
        current ? { ...current, default_provider_id: providerId } : current,
      );
      void refreshSystem();
    } catch (caught) {
      setProviderError(
        caught instanceof ApiClientError ? caught.message : 'Could not set the default provider.',
      );
    } finally {
      setProviderActionId(null);
      setProviderActionKind(null);
    }
  }

  /** P6.1 — change the default provider through PATCH /settings. */
  async function handleDefaultProviderChange(providerId: string): Promise<void> {
    if (providerActionId || !providerId) return;
    setProviderActionId(providerId);
    setProviderActionKind('default');
    setProviderError(null);
    setProviderNotice(null);
    try {
      const next = await api.settings.update({ default_provider_id: providerId });
      setAppSettings(next);
      await refreshProviders();
      selectProvider(providerId);
      setProviderNotice('Default provider saved.');
      void refreshSystem();
    } catch (caught) {
      setProviderError(
        caught instanceof ApiClientError
          ? caught.message
          : 'Could not save the default provider.',
      );
    } finally {
      setProviderActionId(null);
      setProviderActionKind(null);
    }
  }

  async function handleRemoveProvider(providerId: string): Promise<void> {
    if (providerActionId) return;
    setProviderActionId(providerId);
    setProviderActionKind('remove');
    setProviderError(null);
    try {
      await api.providers.remove(providerId);
      setConfirmRemoveProviderId(null);
      settingsModelsLoadedRef.current.delete(providerId);
      setProviderKeys((current) => {
        const next = { ...current };
        delete next[providerId];
        return next;
      });
      await refreshProviders();
    } catch (caught) {
      setProviderError(
        caught instanceof ApiClientError ? caught.message : 'Could not remove the provider.',
      );
    } finally {
      setProviderActionId(null);
      setProviderActionKind(null);
    }
  }

  async function handleSetDefaultModel(providerId: string, modelId: string): Promise<void> {
    if (modelActionId) return;
    setModelActionId(`${providerId}:${modelId}`);
    setModelError(null);
    try {
      await api.providers.update(providerId, { default_model: modelId, is_default: true });
      await refreshProviders();
      selectProvider(providerId);
    } catch (caught) {
      setModelError(
        caught instanceof ApiClientError ? caught.message : 'Could not set the default model.',
      );
    } finally {
      setModelActionId(null);
    }
  }

  async function applyShellPatch(
    patch: SettingsPatch,
    kind: 'toggle' | 'timeout' | 'mode' | 'auto_compact',
  ): Promise<void> {
    if (shellSaving) return;
    setShellSaving(kind);
    setShellError(null);
    setShellNotice(null);
    try {
      const next = await api.settings.update(patch);
      setAppSettings(next);
      notifySettingsChanged(next);
      setTimeoutDraft(String(next.shell_timeout_seconds));
      setShellNotice(kind === 'auto_compact' ? 'Settings saved.' : 'Shell settings saved.');
      // Refresh /system so the composer, status strip and sandbox status show
      // the new policy immediately.
      void refreshSystem();
    } catch (caught) {
      setShellError(
        caught instanceof ApiClientError ? caught.message : 'Could not save the shell settings.',
      );
    } finally {
      setShellSaving(null);
    }
  }

  function saveShellTimeout(): void {
    const parsed = Number.parseInt(timeoutDraft, 10);
    if (!Number.isFinite(parsed) || parsed < 1 || parsed > 600) {
      setShellError('Timeout must be a whole number between 1 and 600 seconds.');
      return;
    }
    void applyShellPatch({ shell_timeout_seconds: parsed }, 'timeout');
  }

  const connectedProviders = providers.filter((provider) => provider.has_api_key);
  const modelRowsByProvider = connectedProviders.map((provider) => ({
    provider,
    models: settingsModels[provider.id] ?? fallbackModelOptions(provider),
  }));
  const queryFilteredModels = modelRowsByProvider.flatMap((entry) =>
    filterModels(entry.models, { query: modelQuery, pricingFilter: 'all' }),
  );
  const modelCounts = countModelsByPricing(queryFilteredModels);
  const filteredModelCount = modelRowsByProvider.reduce(
    (total, entry) =>
      total +
      filterModels(entry.models, { query: modelQuery, pricingFilter: modelPricingFilter }).length,
    0,
  );

  const filteredProjects = workspaces.filter((workspace) => {
    const needle = projectQuery.trim().toLowerCase();
    if (needle.length === 0) return true;
    return (
      workspace.name.toLowerCase().includes(needle) ||
      workspace.slug.toLowerCase().includes(needle) ||
      workspace.local_path.toLowerCase().includes(needle) ||
      (workspace.remote_url ?? '').toLowerCase().includes(needle)
    );
  });

  if (!settingsOpen) return null;

  const ssdPercent =
    system && system.ssd.total_bytes > 0
      ? Math.min(100, Math.max(0, (system.ssd.used_bytes / system.ssd.total_bytes) * 100))
      : 0;

  return (
    <section
      ref={panelRef}
      role="dialog"
      aria-modal="true"
      aria-label="Settings"
      tabIndex={-1}
      className="fixed inset-0 z-50 flex h-dvh w-full items-center justify-center bg-backdrop p-3 focus:outline-hidden sm:p-6"
    >
      <div className="flex h-[min(780px,90dvh)] w-full max-w-[1000px] flex-col overflow-hidden rounded-xl border border-border bg-sidebar shadow-dialog">
        <header className="flex h-12 shrink-0 items-center gap-2 border-b border-border bg-sidebar px-4">
          <h1 className="truncate text-title font-semibold text-foreground">Settings</h1>
          <span className="flex-1" />
          <button
            type="button"
            aria-label="Close settings"
            title="Close"
            onClick={() => closeSettings()}
            className="flex h-8 w-8 items-center justify-center rounded-md text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
          >
            <Close aria-hidden="true" className="h-4 w-4" />
          </button>
        </header>

      <div className="flex min-h-0 flex-1 overflow-hidden bg-sidebar">
        <aside className="hidden w-56 shrink-0 flex-col gap-3 border-e border-border bg-sidebar p-3 sm:flex">
          <div className="relative">
            <Search
              aria-hidden="true"
              className="pointer-events-none absolute start-2 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground"
            />
            <input
              id={searchId}
              type="search"
              value={sectionQuery}
              onChange={(event) => setSectionQuery(event.target.value)}
              placeholder="Search settings…"
              aria-label="Search settings"
              className={cn(fieldClass, 'w-full ps-7 font-sans text-ui')}
            />
          </div>
          <nav aria-label="Settings sections" className="flex flex-col">
            {groupedSections.map((group, groupIndex) => (
              <div key={group[0]!.id} className="flex flex-col gap-0.5">
                {groupIndex > 0 ? (
                  <div role="separator" className="my-2 h-px bg-border" />
                ) : null}
                {group.map((section) => (
                  <button
                    key={section.id}
                    type="button"
                    aria-current={activeSection === section.id ? 'page' : undefined}
                    onClick={() => setActiveSection(section.id)}
                    className={cn(
                      'rounded-md px-2 py-1.5 text-start text-ui transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
                      activeSection === section.id
                        ? 'bg-muted text-foreground'
                        : 'text-muted-foreground hover:bg-muted hover:text-foreground',
                    )}
                  >
                    {section.label}
                  </button>
                ))}
              </div>
            ))}
            {filteredSections.length === 0 ? (
              <p className="px-2 py-2 text-ui text-muted-foreground">No matching settings.</p>
            ) : null}
          </nav>
        </aside>

        <div className="flex min-w-0 flex-1 flex-col overflow-hidden bg-sidebar">
          <div className="flex flex-col gap-2 border-b border-border bg-sidebar p-3 sm:hidden">
            <div className="relative">
              <Search
                aria-hidden="true"
                className="pointer-events-none absolute start-2 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground"
              />
              <input
                type="search"
                value={sectionQuery}
                onChange={(event) => setSectionQuery(event.target.value)}
                placeholder="Search settings…"
                aria-label="Search settings"
                className={cn(fieldClass, 'w-full ps-7 font-sans text-ui')}
              />
            </div>
            <label className="sr-only" htmlFor="settings-mobile-section">
              Settings section
            </label>
            <select
              id="settings-mobile-section"
              aria-label="Settings section"
              value={activeSectionVisible ? activeSection : ''}
              onChange={(event) => setActiveSection(event.target.value as SettingsSection)}
              className={cn(fieldClass, 'w-full font-sans text-ui')}
            >
              {filteredSections.length === 0 ? (
                <option value="" disabled>
                  No matching settings
                </option>
              ) : !activeSectionVisible ? (
                <option value="" disabled>
                  Select a section
                </option>
              ) : null}
              {filteredSections.map((section) => (
                <option key={section.id} value={section.id}>
                  {section.label}
                </option>
              ))}
            </select>
          </div>

          <div className="min-h-0 flex-1 overflow-y-auto p-4 sm:p-6">
            <div className="mx-auto flex w-full max-w-4xl flex-col gap-4">
              {showSearchFallback ? (
                <div className="flex flex-col gap-3">
                  <SectionHeading
                    title="Settings search"
                    description={
                      filteredSections.length === 0
                        ? 'No settings sections match that search.'
                        : 'Choose a matching section to view it.'
                    }
                  />
                  {filteredSections.length > 0 ? (
                    <div className="flex flex-wrap gap-2">
                      {filteredSections.map((section) => (
                        <button
                          key={section.id}
                          type="button"
                          onClick={() => setActiveSection(section.id)}
                          className="inline-flex min-h-8 items-center rounded-md border border-border bg-card px-3 py-1.5 text-ui text-foreground transition-colors duration-150 hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                        >
                          {section.label}
                        </button>
                      ))}
                    </div>
                  ) : null}
                </div>
              ) : null}

              {!showSearchFallback && activeSection === 'preferences' ? (
                <>
                  <SectionHeading
                    title="General"
                    description="These options change the app right away."
                  />
                  <div className="flex flex-col divide-y divide-border rounded-lg border border-border bg-card">
                    <div className="flex flex-wrap items-center justify-between gap-2 px-3 py-2">
                      <span className="text-ui text-foreground">Message width</span>
                      <Liquid
                        fill="var(--muted)"
                        blur={6}
                        contrast={18}
                        className="inline-flex items-center rounded-md border border-border bg-background p-0.5"
                      >
                        <Liquid.Item effect="move" move={{ stretch: 0.6, trail: 0.35 }}>
                          <div
                            aria-hidden="true"
                            className="pointer-events-none absolute top-0.5 left-0.5 h-7 w-[92px] rounded transition-transform duration-300 ease-out motion-reduce:transition-none"
                            style={{
                              transform: `translateX(${preferences.timelineWidth === 'wide' ? 92 : 0}px)`,
                            }}
                          />
                        </Liquid.Item>
                        {(['comfortable', 'wide'] as const).map((width) => (
                          <button
                            key={width}
                            type="button"
                            aria-pressed={preferences.timelineWidth === width}
                            onClick={() => setPreferences({ timelineWidth: width })}
                            className={cn(
                              'relative z-10 h-7 w-[92px] rounded px-2 text-ui transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
                              preferences.timelineWidth === width
                                ? 'font-medium text-foreground'
                                : 'text-muted-foreground hover:text-foreground',
                            )}
                          >
                            {width === 'comfortable' ? 'Comfortable' : 'Wide'}
                          </button>
                        ))}
                      </Liquid>
                    </div>
                    <div className="flex flex-wrap items-center justify-between gap-2 px-3 py-2">
                      <span className="text-ui text-foreground">Sidebar width</span>
                      <button
                        type="button"
                        onClick={() => setPreferences({ sidebarWidth: DEFAULT_SIDEBAR_WIDTH })}
                        className={cn(buttonClass, 'px-2 py-1 text-micro')}
                      >
                        Reset to {DEFAULT_SIDEBAR_WIDTH}px
                      </button>
                    </div>
                    <PreferenceToggle
                      label="Wrap code blocks"
                      checked={preferences.wrapCodeBlocks}
                      onChange={(checked) => setPreferences({ wrapCodeBlocks: checked })}
                    />
                    <PreferenceToggle
                      label="Collapse long replies"
                      checked={preferences.collapseLongMessages}
                      onChange={(checked) => setPreferences({ collapseLongMessages: checked })}
                    />
                    <PreferenceToggle
                      label="Expand changed files automatically"
                      checked={preferences.expandDiffViewer}
                      onChange={(checked) => setPreferences({ expandDiffViewer: checked })}
                    />
                    <PreferenceToggle
                      label="Open Cockpit on launch"
                      checked={preferences.openCockpitOnLaunch}
                      onChange={(checked) => setPreferences({ openCockpitOnLaunch: checked })}
                    />
                    <PreferenceToggle
                      label="Show welcome tour on startup"
                      checked={preferences.showWelcomeTour}
                      onChange={(checked) => setPreferences({ showWelcomeTour: checked })}
                    />
                    <PreferenceToggle
                      label="Desktop notifications"
                      checked={preferences.notifications}
                      onChange={(checked) => setPreferences({ notifications: checked })}
                    />
                    <div className="grid gap-2 px-3 py-2 sm:grid-cols-2">
                      <label className="flex flex-col gap-1 text-ui text-muted-foreground">
                        Default message mode
                        <select
                          value={preferences.defaultComposerMode}
                          onChange={(event) =>
                            setPreferences({
                              defaultComposerMode: event.target.value as 'build' | 'plan' | 'ask',
                            })
                          }
                          className={cn(fieldClass, 'font-sans text-ui')}
                        >
                          <option value="build">{SESSION_MODE_LABELS.build}</option>
                          <option value="plan">{SESSION_MODE_LABELS.plan}</option>
                          <option value="ask">{SESSION_MODE_LABELS.ask}</option>
                        </select>
                      </label>
                      <label className="flex flex-col gap-1 text-ui text-muted-foreground">
                        Default reasoning level
                        <select
                          value={preferences.defaultReasoningEffort}
                          onChange={(event) =>
                            setPreferences({
                              defaultReasoningEffort: event.target.value as ReasoningEffort,
                            })
                          }
                          className={cn(fieldClass, 'font-sans text-ui')}
                        >
                          {REASONING_EFFORTS.map((effort) => (
                            <option key={effort} value={effort}>
                              {REASONING_EFFORT_LABELS[effort]}
                            </option>
                          ))}
                        </select>
                      </label>
                    </div>
                  </div>
                </>
              ) : null}

              {!showSearchFallback && activeSection === 'appearance' ? (
                <>
                  <SectionHeading
                    title="Appearance"
                    description="Dark is the default. System matches your device."
                  />
                  <div
                    role="radiogroup"
                    aria-labelledby={labelId}
                    aria-describedby={descriptionId}
                    className="flex flex-col gap-1.5"
                  >
                    <span id={labelId} className="sr-only">
                      Appearance
                    </span>
                    <span id={descriptionId} className="sr-only">
                      Choose Dark, Light or System appearance.
                    </span>
                    {OPTIONS.map((option, index) => {
                      const selected = preference === option.value;
                      return (
                        <button
                          key={option.value}
                          ref={(element) => {
                            optionRefs.current[index] = element;
                          }}
                          type="button"
                          role="radio"
                          aria-checked={selected}
                          tabIndex={selected ? 0 : -1}
                          onClick={() => choose(option.value)}
                          onKeyDown={(event) => onOptionKeyDown(event, index)}
                          className={cn(
                            'flex items-center justify-between gap-2 rounded-md border px-3 py-2 text-start transition-colors duration-150',
                            'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
                            selected
                              ? 'border-border bg-muted text-foreground'
                              : 'border-border bg-card text-muted-foreground hover:bg-muted hover:text-foreground',
                          )}
                        >
                          <span className="flex min-w-0 flex-col">
                            <span className="text-ui font-medium">{option.label}</span>
                            <span className="truncate text-micro text-muted-foreground">
                              {option.description}
                            </span>
                          </span>
                          {selected ? (
                            <Check
                              aria-hidden="true"
                              className="h-4 w-4 shrink-0 text-foreground"
                            />
                          ) : null}
                        </button>
                      );
                    })}
                  </div>
                  {onOpenTour ? (
                    <div className="flex flex-col gap-2 border-t border-border pt-3">
                      <h3 className="text-ui font-medium text-foreground">Welcome tour</h3>
                      <p className="text-ui text-muted-foreground">
                        Open the five-step welcome tour again.
                      </p>
                      <button
                        type="button"
                        onClick={() => {
                          closeSettings({ restoreFocus: false });
                          onOpenTour?.(settingsTrigger);
                        }}
                        className={cn(buttonClass, 'w-fit')}
                      >
                        Open Welcome tour
                      </button>
                    </div>
                  ) : null}
                </>
              ) : null}

              {!showSearchFallback && activeSection === 'shortcuts' ? (
                <>
                  <SectionHeading
                    title="Shortcuts"
                    description="Keyboard shortcuts for the workspace."
                  />
                  <div className="flex flex-col divide-y divide-border rounded-lg border border-border bg-card">
                    {SHORTCUTS.map((shortcut) => (
                      <div
                        key={shortcut.keys}
                        className="flex items-center justify-between gap-2 px-3 py-2"
                      >
                        <span className="text-ui text-muted-foreground">{shortcut.action}</span>
                        <span className="shrink-0 rounded border border-border bg-muted px-1.5 py-0.5 font-mono text-code text-foreground">
                          {shortcut.keys}
                        </span>
                      </div>
                    ))}
                  </div>
                </>
              ) : null}

              {!showSearchFallback && activeSection === 'providers' ? (
                <>
                  <SectionHeading
                    title="AI providers"
                    description="Connected AI services, saved API keys, and common presets."
                  />
                  <div className="mb-2 rounded-lg border border-border bg-card p-3">
                    <label htmlFor="settings-default-provider" className="label-micro">
                      Default provider
                    </label>
                    <select
                      id="settings-default-provider"
                      aria-label="Default provider"
                      value={
                        providers.some((provider) => provider.id === appSettings?.default_provider_id)
                          ? (appSettings?.default_provider_id ?? '')
                          : (providers.find((provider) => provider.is_default)?.id ??
                            providers[0]?.id ??
                            '')
                      }
                      disabled={providers.length === 0 || providerActionId !== null}
                      onChange={(event) => void handleDefaultProviderChange(event.target.value)}
                      className={cn(fieldClass, 'mt-1.5 w-full sm:w-72')}
                    >
                      {providers.length === 0 ? <option value="">No providers yet</option> : null}
                      {providers.map((provider) => (
                        <option key={provider.id} value={provider.id}>
                          {provider.name}
                          {provider.has_api_key ? '' : ' (no key)'}
                        </option>
                      ))}
                    </select>
                    <p className="mt-1 text-micro text-muted-foreground">
                      Used for new sessions, /next runs and Force runs unless a session picks another
                      provider. Saved in app settings and mirrored to the active provider.
                    </p>
                  </div>
                  {providerError ? (
                    <p role="alert" className="text-ui text-error-text">
                      {providerError}
                    </p>
                  ) : null}
                  {providerNotice ? (
                    <p role="status" className="text-ui text-success-text">
                      {providerNotice}
                    </p>
                  ) : null}

                  <div className="flex flex-col gap-2">
                    <p className="label-micro">Connected services</p>
                    {providers.map((provider) => {
                      const isBuiltIn =
                        provider.id === 'prov_fireworks' || provider.id === 'prov_climin';
                      return (
                        <div
                          key={provider.id}
                          className="flex flex-col gap-2 rounded-lg border border-border bg-card p-3"
                        >
                          <div className="flex flex-wrap items-center justify-between gap-2">
                            <div className="min-w-0">
                              <p
                                className="truncate text-ui font-medium text-foreground"
                                title={provider.name}
                              >
                                {provider.name}
                              </p>
                              <p className="truncate font-mono text-code text-muted-foreground">
                                {provider.base_url}
                              </p>
                            </div>
                            <div className="flex flex-wrap items-center gap-1.5">
                              {provider.effective_protocol === 'messages' ? (
                                <span className="rounded border border-border bg-background px-1.5 py-0.5 font-mono text-micro text-muted-foreground">
                                  messages
                                </span>
                              ) : null}
                              <label htmlFor={`settings-provider-protocol-${provider.id}`} className="sr-only">
                                {provider.name} protocol
                              </label>
                              <select
                                id={`settings-provider-protocol-${provider.id}`}
                                value={provider.protocol ?? 'auto'}
                                disabled={providerActionId !== null}
                                onChange={(event) => {
                                  void handleProviderProtocolChange(
                                    provider.id,
                                    event.target.value as 'auto' | 'openai' | 'messages',
                                  );
                                }}
                                className="rounded-md border border-border bg-background px-1.5 py-0.5 font-mono text-micro text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-60"
                              >
                                <option value="auto">auto</option>
                                <option value="openai">openai</option>
                                <option value="messages">messages</option>
                              </select>
                              <span
                                className={cn(
                                  'rounded border px-1.5 py-0.5 font-mono text-micro',
                                  provider.has_api_key
                                    ? 'border-success-border bg-success-bg text-success-text'
                                    : 'border-border bg-background text-muted-foreground',
                                )}
                              >
                                {provider.has_api_key ? 'key saved' : 'no key'}
                              </span>
                              {provider.is_default ? (
                                <span className="rounded border border-border bg-muted px-1.5 py-0.5 font-mono text-micro text-foreground">
                                  default
                                </span>
                              ) : (
                                <button
                                  type="button"
                                  disabled={providerActionId !== null}
                                  onClick={() => void handleSetDefaultProvider(provider.id)}
                                  className={cn(buttonClass, 'px-2 py-1 text-micro')}
                                >
                                  {providerActionId === provider.id &&
                                  providerActionKind === 'default'
                                    ? 'Saving…'
                                    : 'Set default'}
                                </button>
                              )}
                            </div>
                          </div>

                          <div className="flex flex-wrap items-center gap-1.5">
                            <label
                              htmlFor={`settings-provider-key-${provider.id}`}
                              className="sr-only"
                            >
                              {provider.name} API key
                            </label>
                            <input
                              id={`settings-provider-key-${provider.id}`}
                              type="password"
                              autoComplete="off"
                              value={providerKeys[provider.id] ?? ''}
                              onChange={(event) =>
                                setProviderKeys((current) => ({
                                  ...current,
                                  [provider.id]: event.target.value,
                                }))
                              }
                              placeholder="Paste a new API key"
                              className={cn(fieldClass, 'min-w-0 flex-1')}
                            />
                            <button
                              type="button"
                              disabled={
                                savingProviderId === provider.id ||
                                (providerKeys[provider.id] ?? '').trim().length === 0
                              }
                              onClick={() => void handleSaveProviderKey(provider.id)}
                              className={buttonClass}
                            >
                              {savingProviderId === provider.id ? (
                                <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
                              ) : (
                                <Lock aria-hidden="true" className="h-3.5 w-3.5" />
                              )}
                              <span>Save key</span>
                            </button>
                            {!isBuiltIn ? (
                              confirmRemoveProviderId === provider.id ? (
                                <>
                                  <button
                                    type="button"
                                    disabled={providerActionId !== null}
                                    onClick={() => void handleRemoveProvider(provider.id)}
                                    className="rounded-md border border-error-border bg-error-bg px-2 py-1 text-micro text-error-text focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:text-muted-foreground"
                                  >
                                    {providerActionId === provider.id &&
                                    providerActionKind === 'remove'
                                      ? 'Removing…'
                                      : 'Confirm remove'}
                                  </button>
                                  <button
                                    type="button"
                                    onClick={() => setConfirmRemoveProviderId(null)}
                                    className={cn(buttonClass, 'px-2 py-1 text-micro')}
                                  >
                                    Cancel
                                  </button>
                                </>
                              ) : (
                                <button
                                  type="button"
                                  data-provider-remove-trigger={provider.id}
                                  onClick={() => setConfirmRemoveProviderId(provider.id)}
                                  className={cn(
                                    buttonClass,
                                    'border-error-border text-error-text hover:bg-error-bg',
                                  )}
                                >
                                  <Trash aria-hidden="true" className="h-3.5 w-3.5" />
                                  <span>Remove</span>
                                </button>
                              )
                            ) : null}
                          </div>
                        </div>
                      );
                    })}
                  </div>

                  <div className="flex flex-col gap-2 border-t border-border pt-3">
                    <p className="label-micro">Popular providers</p>
                    <div className="grid gap-2 sm:grid-cols-2">
                      {POPULAR_PROVIDERS.map((preset) => (
                        <div
                          key={preset.name}
                          className="flex items-center justify-between gap-2 rounded-md border border-border bg-card p-2.5"
                        >
                          <div className="min-w-0">
                            <p className="truncate text-ui text-foreground">{preset.name}</p>
                            <p className="truncate font-mono text-code text-muted-foreground">
                              {preset.baseUrl}
                            </p>
                          </div>
                          <button
                            type="button"
                            onClick={() => startConnect(preset)}
                            aria-label={`Connect ${preset.name}`}
                            className={cn(buttonClass, 'shrink-0')}
                          >
                            <Plus aria-hidden="true" className="h-3 w-3" />
                            <span>+ Connect</span>
                          </button>
                        </div>
                      ))}
                    </div>
                  </div>

                  {connectOpen ? (
                    <form
                      onSubmit={(event) => void handleConnectSubmit(event)}
                      className="flex flex-col gap-2 rounded-lg border border-border bg-card p-3"
                    >
                      <p className="text-ui font-medium text-foreground">Add provider</p>
                      <div className="grid gap-2 sm:grid-cols-2">
                        <label className="flex flex-col gap-1 text-micro text-muted-foreground">
                          Name
                          <input
                            value={connectName}
                            disabled={connecting}
                            onChange={(event) => setConnectName(event.target.value)}
                            className={fieldClass}
                          />
                        </label>
                        <label className="flex flex-col gap-1 text-micro text-muted-foreground">
                          API URL
                          <input
                            value={connectBaseUrl}
                            disabled={connecting}
                            onChange={(event) => setConnectBaseUrl(event.target.value)}
                            className={fieldClass}
                          />
                        </label>
                        <label className="flex flex-col gap-1 text-micro text-muted-foreground">
                          Default model
                          <input
                            value={connectDefaultModel}
                            disabled={connecting}
                            onChange={(event) => setConnectDefaultModel(event.target.value)}
                            className={fieldClass}
                          />
                        </label>
                        <label className="flex flex-col gap-1 text-micro text-muted-foreground">
                          API key (optional)
                          <input
                            type="password"
                            autoComplete="off"
                            value={connectApiKey}
                            disabled={connecting}
                            onChange={(event) => setConnectApiKey(event.target.value)}
                            className={fieldClass}
                          />
                        </label>
                      </div>
                      <label className="flex items-center gap-2 text-ui text-muted-foreground">
                        <input
                          type="checkbox"
                          checked={connectIsDefault}
                          disabled={connecting}
                          onChange={(event) => setConnectIsDefault(event.target.checked)}
                          className="h-3.5 w-3.5 rounded border border-border-strong bg-background accent-primary"
                        />
                        <span>Set as default</span>
                      </label>
                      {connectError ? (
                        <p role="alert" className="text-micro text-error-text">
                          {connectError}
                        </p>
                      ) : null}
                      <div className="flex items-center gap-2">
                        <Button type="submit" size="sm" disabled={connecting}>
                          {connecting ? (
                            <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
                          ) : null}
                          <span>{connecting ? 'Adding…' : 'Add provider'}</span>
                        </Button>
                        <button
                          type="button"
                          onClick={() => {
                            setConnectOpen(false);
                            setConnectApiKey('');
                            setConnectError(null);
                          }}
                          className={buttonClass}
                        >
                          Cancel
                        </button>
                      </div>
                    </form>
                  ) : null}
                </>
              ) : null}

              {!showSearchFallback && activeSection === 'models' ? (
                <>
                  <SectionHeading
                    title="Models"
                    description="Models from your connected services."
                  />
                  {modelError ? (
                    <p role="alert" className="text-ui text-error-text">
                      {modelError}
                    </p>
                  ) : null}
                  <div className="flex flex-wrap items-center gap-2">
                    <label htmlFor="settings-models-search" className="sr-only">
                      Search models
                    </label>
                    <input
                      id="settings-models-search"
                      type="search"
                      value={modelQuery}
                      onChange={(event) => setModelQuery(event.target.value)}
                      placeholder="Search models…"
                      className={cn(fieldClass, 'min-w-0 flex-1 font-sans text-ui')}
                    />
                    <button
                      type="button"
                      disabled={
                        modelsRefreshing ||
                        connectedProviders.some((provider) => settingsModelLoading[provider.id])
                      }
                      onClick={() => void refreshAllModels()}
                      className={buttonClass}
                    >
                      {modelsRefreshing ||
                      connectedProviders.some((provider) => settingsModelLoading[provider.id]) ? (
                        <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
                      ) : null}
                      <span>{modelsRefreshing ? 'Refreshing…' : 'Refresh'}</span>
                    </button>
                  </div>
                  <div
                    role="group"
                    aria-label="Filter models by pricing"
                    className="flex flex-wrap items-center gap-1.5"
                  >
                    {(['all', 'free', 'paid'] as const).map((filter) => {
                      const label = filter === 'all' ? 'All' : filter === 'free' ? 'Free' : 'Paid';
                      return (
                        <button
                          key={filter}
                          type="button"
                          aria-pressed={modelPricingFilter === filter}
                          onClick={() => setModelPricingFilter(filter)}
                          className={cn(
                            'rounded-md border px-2 py-1 text-micro transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
                            modelPricingFilter === filter
                              ? 'border-border bg-muted text-foreground'
                              : 'border-border bg-card text-muted-foreground hover:bg-muted hover:text-foreground',
                          )}
                        >
                          {label} ({modelCounts[filter]})
                        </button>
                      );
                    })}
                  </div>

                  {connectedProviders.length === 0 ? (
                    <p className="text-ui text-muted-foreground">
                      Connect a provider to browse models.
                    </p>
                  ) : null}

                  {(() => {
                    const failed = connectedProviders.filter(
                      (provider) => settingsModelMeta[provider.id]?.warning,
                    );
                    if (failed.length === 0) return null;
                    return (
                      <p role="status" className="text-ui text-warning-text">
                        {failed.length === connectedProviders.length
                          ? 'Could not refresh models from any provider. Showing saved models.'
                          : `Showing saved models for ${failed.length} of ${connectedProviders.length} providers: ${failed.map((provider) => provider.name).join(', ')}.`}
                      </p>
                    );
                  })()}

                  {modelRowsByProvider.map(({ provider, models }) => {
                    const filtered = filterModels(models, {
                      query: modelQuery,
                      pricingFilter: modelPricingFilter,
                    });
                    const meta = settingsModelMeta[provider.id];
                    if (filtered.length === 0 && models.length > 0) return null;
                    return (
                      <div key={provider.id} className="flex flex-col gap-1.5">
                        <div className="flex items-center justify-between gap-2">
                          <p className="label-micro">{provider.name}</p>
                          {meta?.warning ? (
                            <span role="status" className="text-micro text-warning-text">
                              {meta.warning}
                            </span>
                          ) : null}
                        </div>
                        {filtered.map((model) => (
                          <div
                            key={`${provider.id}:${model.id}`}
                            className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border bg-card px-2.5 py-1.5"
                          >
                            <div className="min-w-0">
                              <p className="flex flex-wrap items-center gap-1.5 text-ui text-foreground">
                                <span className="truncate" title={model.label}>
                                  {model.label}
                                </span>
                                {model.supports_vision ? (
                                  <span className="rounded border border-border bg-muted px-1 font-mono text-micro text-muted-foreground">
                                    Images
                                  </span>
                                ) : null}
                                {model.pricing_tier === 'free' ? (
                                  <span className="rounded border border-success-border bg-success-bg px-1 font-mono text-micro text-success-text">
                                    Free
                                  </span>
                                ) : null}
                                {model.pricing_tier === 'paid' ? (
                                  <span className="rounded border border-warning-border bg-warning-bg px-1 font-mono text-micro text-warning-text">
                                    Paid
                                  </span>
                                ) : null}
                              </p>
                              <p
                                className="truncate font-mono text-code text-muted-foreground"
                                title={model.id}
                              >
                                {model.id}
                                {model.context_limit
                                  ? ` · ${Math.round(model.context_limit / 1000).toLocaleString('en-US')}k tokens`
                                  : ''}
                              </p>
                            </div>
                            {provider.default_model === model.id && provider.is_default ? (
                              <span className="rounded border border-border bg-muted px-1.5 py-0.5 font-mono text-micro text-foreground">
                                Default
                              </span>
                            ) : (
                              <button
                                type="button"
                                disabled={modelActionId !== null}
                                onClick={() => void handleSetDefaultModel(provider.id, model.id)}
                                className={cn(buttonClass, 'px-2 py-1 text-micro')}
                              >
                                {modelActionId === `${provider.id}:${model.id}`
                                  ? 'Saving…'
                                  : 'Set default'}
                              </button>
                            )}
                          </div>
                        ))}
                      </div>
                    );
                  })}

                  {connectedProviders.length > 0 && filteredModelCount === 0 ? (
                    <p className="text-ui text-muted-foreground">
                      {emptyModelsMessage(modelPricingFilter, modelQuery)}
                    </p>
                  ) : null}
                </>
              ) : null}

              {!showSearchFallback && activeSection === 'projects' ? (
                <>
                  <SectionHeading
                    title="Projects"
                    description="Folders you have opened."
                  />
                  <div className="flex flex-wrap items-center gap-2">
                    <input
                      type="search"
                      value={projectQuery}
                      onChange={(event) => setProjectQuery(event.target.value)}
                      placeholder="Search projects…"
                      aria-label="Search projects"
                      className={cn(fieldClass, 'min-w-0 flex-1 font-sans text-ui')}
                    />
                    <button
                      type="button"
                      onClick={() => {
                        closeSettings();
                        void openFolder();
                      }}
                      className={buttonClass}
                    >
                      <Plus aria-hidden="true" className="h-3.5 w-3.5" />
                      <span>+ Open Folder</span>
                    </button>
                  </div>
                  {filteredProjects.length === 0 ? (
                    <p className="text-ui text-muted-foreground">No projects match that search.</p>
                  ) : (
                    <div className="flex flex-col gap-2">
                      {filteredProjects.map((workspace) => (
                        <div
                          key={workspace.id}
                          className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-card p-3"
                        >
                          <div className="min-w-0">
                            <p className="flex items-center gap-1.5 text-ui font-medium text-foreground">
                              <span className="truncate">{workspace.name}</span>
                              {workspace.has_plan_md ? (
                                <span className="rounded border border-border bg-muted px-1 font-mono text-micro text-muted-foreground">
                                  PLAN.md
                                </span>
                              ) : null}
                            </p>
                            <p className="truncate font-mono text-code text-muted-foreground">
                              {workspace.local_path}
                            </p>
                          </div>
                          <button
                            type="button"
                            onClick={() => {
                              setRemoveTarget(workspace);
                              setRemoveOpen(true);
                            }}
                            className={cn(
                              buttonClass,
                              'border-error-border text-error-text hover:bg-error-bg',
                            )}
                          >
                            <Trash aria-hidden="true" className="h-3.5 w-3.5" />
                            <span>Remove</span>
                          </button>
                        </div>
                      ))}
                    </div>
                  )}
                </>
              ) : null}

              {!showSearchFallback && activeSection === 'server' ? (
                <>
                  <SectionHeading
                    title="Commands"
                    description="Let the agent run terminal commands, with a timeout and sandbox."
                  />
                  <div className="mb-2 grid gap-2 sm:grid-cols-2">
                    <div className="rounded-md border border-border bg-card p-3 sm:col-span-2">
                      <div className="flex flex-wrap items-center justify-between gap-3">
                        <div className="min-w-0">
                          <p className="label-micro">Shell execution</p>
                          <p className="mt-1 text-ui text-foreground">
                            {appSettings
                              ? appSettings.shell_enabled
                                ? 'Commands on'
                                : 'Commands off'
                              : 'Loading…'}
                          </p>
                          <p className="mt-1 text-micro text-muted-foreground">
                            Allow the agent to run commands with run_command. Off by default; every
                            call is still governed by the permission mode, ruleset, sandbox and
                            approvals.
                          </p>
                        </div>
                        <button
                          type="button"
                          role="switch"
                          aria-checked={Boolean(appSettings?.shell_enabled)}
                          aria-label="Allow shell commands"
                          disabled={!appSettings || shellSaving !== null}
                          onClick={() => {
                            if (appSettings) {
                              void applyShellPatch(
                                { shell_enabled: !appSettings.shell_enabled },
                                'toggle',
                              );
                            }
                          }}
                          className={cn(
                            'relative inline-flex h-6 w-11 shrink-0 items-center rounded-full border transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-60',
                            appSettings?.shell_enabled
                              ? 'border-primary-border bg-primary'
                              : 'border-border bg-muted',
                          )}
                        >
                          <span
                            aria-hidden="true"
                            className={cn(
                              'inline-block h-4 w-4 rounded-full bg-card shadow-highlight transition-transform duration-150',
                              appSettings?.shell_enabled ? 'translate-x-5' : 'translate-x-1',
                            )}
                          />
                        </button>
                      </div>
                    </div>

                    <div className="rounded-md border border-border bg-card p-3">
                      <label htmlFor="settings-shell-timeout" className="label-micro">
                        Shell timeout (seconds)
                      </label>
                      <div className="mt-1.5 flex items-center gap-2">
                        <input
                          id="settings-shell-timeout"
                          type="number"
                          min={1}
                          max={600}
                          value={timeoutDraft}
                          onChange={(event) => setTimeoutDraft(event.target.value)}
                          disabled={!appSettings || shellSaving !== null}
                          className={cn(fieldClass, 'w-24')}
                        />
                        <button
                          type="button"
                          className={buttonClass}
                          disabled={
                            !appSettings ||
                            shellSaving !== null ||
                            timeoutDraft === String(appSettings.shell_timeout_seconds)
                          }
                          onClick={saveShellTimeout}
                        >
                          {shellSaving === 'timeout' ? (
                            <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
                          ) : null}
                          <span>Save</span>
                        </button>
                      </div>
                      <p className="mt-1 text-micro text-muted-foreground">
                        Per-call limit (1–600 s, default 60).
                      </p>
                    </div>

                    <div className="rounded-md border border-border bg-card p-3">
                      <p className="label-micro">Sandbox mode</p>
                      <div
                        role="radiogroup"
                        aria-label="Sandbox mode"
                        className="mt-1.5 flex flex-wrap gap-1.5"
                      >
                        {(['auto', 'off', 'bwrap'] as const).map((mode) => {
                          const selected = appSettings?.sandbox_mode === mode;
                          return (
                            <button
                              key={mode}
                              type="button"
                              role="radio"
                              aria-checked={selected}
                              disabled={!appSettings || shellSaving !== null}
                              onClick={() => {
                                if (appSettings && !selected) {
                                  void applyShellPatch({ sandbox_mode: mode }, 'mode');
                                }
                              }}
                              className={cn(
                                'rounded-md border px-2.5 py-1 font-mono text-code transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-60',
                                selected
                                  ? 'border-primary-border bg-primary-surface text-primary-text'
                                  : 'border-border bg-background text-muted-foreground hover:bg-muted',
                              )}
                            >
                              {mode}
                            </button>
                          );
                        })}
                      </div>
                      <p className="mt-1 text-micro text-muted-foreground">
                        auto wraps commands in bubblewrap + Landlock + seccomp where available.
                      </p>
                    </div>

                    <div className="rounded-md border border-border bg-card p-3 sm:col-span-2">
                      <p className="label-micro">Sandbox status</p>
                      <p className="mt-1 font-mono text-code text-foreground">
                        {system?.shell
                          ? `mode ${system.shell.sandbox_mode} · layers ${system.shell.layers.length > 0 ? system.shell.layers.join(' + ') : 'none'}`
                          : 'unavailable'}
                      </p>
                      {system?.shell ? (
                        <p
                          data-shell-layers
                          className="mt-1 flex flex-wrap items-center gap-1 text-micro text-muted-foreground"
                        >
                          <span>Engaged layers:</span>
                          {system.shell.layers.length > 0 ? (
                            system.shell.layers.map((layer) => (
                              <span
                                key={layer}
                                className="rounded border border-border bg-background px-1 font-mono text-foreground"
                              >
                                {layer}
                              </span>
                            ))
                          ) : (
                            <span>none</span>
                          )}
                        </p>
                      ) : null}
                      <p className="mt-1 text-micro text-muted-foreground">
                        {system?.shell
                          ? `Available on this host: ${system.shell.available.length > 0 ? system.shell.available.join(', ') : 'none'}`
                          : 'Could not read the sandbox capabilities.'}
                      </p>
                    </div>

                    <div className="mt-3 sm:col-span-2">
                      <SectionHeading
                        title="Context"
                        description="Control how long conversations stay within the model context window."
                      />
                    </div>

                    <div className="rounded-md border border-border bg-card p-3 sm:col-span-2">
                      <div className="flex flex-wrap items-center justify-between gap-3">
                        <div className="min-w-0">
                          <p className="label-micro">Auto-compact</p>
                          <p className="mt-1 text-ui text-foreground">
                            {appSettings
                              ? appSettings.auto_compact_enabled
                                ? 'Automatic mid-run compaction on'
                                : 'Recommend only (off)'
                              : 'Loading…'}
                          </p>
                          <p className="mt-1 text-micro text-muted-foreground">
                            Summarize older messages automatically when a turn approaches the
                            configured threshold. Off by default — you still get a warning banner to
                            compact manually.
                          </p>
                        </div>
                        <button
                          type="button"
                          role="switch"
                          aria-checked={Boolean(appSettings?.auto_compact_enabled)}
                          aria-label="Automatically compact context mid-run"
                          disabled={!appSettings || shellSaving !== null}
                          onClick={() => {
                            if (appSettings) {
                              void applyShellPatch(
                                { auto_compact_enabled: !appSettings.auto_compact_enabled },
                                'auto_compact',
                              );
                            }
                          }}
                          className={cn(
                            'relative inline-flex h-6 w-11 shrink-0 items-center rounded-full border transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-60',
                            appSettings?.auto_compact_enabled
                              ? 'border-primary-border bg-primary'
                              : 'border-border bg-muted',
                          )}
                        >
                          <span
                            aria-hidden="true"
                            className={cn(
                              'inline-block h-4 w-4 rounded-full bg-card shadow-highlight transition-transform duration-150',
                              appSettings?.auto_compact_enabled
                                ? 'translate-x-5'
                                : 'translate-x-1',
                            )}
                          />
                        </button>
                      </div>

                      <div className="mt-3 border-t border-border pt-3">
                        <p className="label-micro">Compaction threshold</p>
                        <p className="mt-1 text-micro text-muted-foreground">
                          Triggers auto-compaction when enabled, or the warning banner when off.
                        </p>
                        <div
                          role="radiogroup"
                          aria-label="Compaction threshold"
                          className="mt-1.5 flex flex-wrap gap-1.5"
                        >
                          {[0.7, 0.8, 0.85, 0.9].map((ratio) => {
                            const selected =
                              Math.abs((appSettings?.auto_compact_ratio ?? 0.85) - ratio) < 0.01;
                            return (
                              <button
                                key={ratio}
                                type="button"
                                role="radio"
                                aria-checked={selected}
                                disabled={!appSettings || shellSaving !== null}
                                onClick={() => {
                                  if (appSettings && !selected) {
                                    void applyShellPatch(
                                      { auto_compact_ratio: ratio },
                                      'auto_compact',
                                    );
                                  }
                                }}
                                className={cn(
                                  'rounded-md border px-2.5 py-1 font-mono text-code transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-60',
                                  selected
                                    ? 'border-primary-border bg-primary-surface text-primary-text'
                                    : 'border-border bg-background text-muted-foreground hover:bg-muted',
                                )}
                              >
                                {Math.round(ratio * 100)}%
                              </button>
                            );
                          })}
                        </div>
                      </div>
                    </div>

                    {shellError ? (
                      <p
                        role="alert"
                        className="rounded-md border border-error-border bg-error-bg px-3 py-2 text-ui text-error-text sm:col-span-2"
                      >
                        {shellError}
                      </p>
                    ) : null}
                    {shellNotice ? (
                      <p role="status" className="text-ui text-success-text sm:col-span-2">
                        {shellNotice}
                      </p>
                    ) : null}
                  </div>

                  <div className="grid gap-2 sm:grid-cols-2">
                    <div className="rounded-md border border-border bg-card p-3">
                      <p className="label-micro">Server hostname</p>
                      <p className="mt-1 truncate font-mono text-code text-foreground">
                        {system?.hostname ?? 'unavailable'}
                      </p>
                    </div>
                    <div className="rounded-md border border-border bg-card p-3">
                      <p className="label-micro">Service status</p>
                      <p
                        className={cn(
                          'mt-1 font-mono text-code',
                          healthLoading
                            ? 'text-muted-foreground'
                            : healthy
                              ? 'text-success-text'
                              : 'text-error-text',
                        )}
                      >
                        {healthLoading ? 'checking…' : healthy ? 'healthy' : 'unavailable'}
                      </p>
                    </div>
                    <div className="rounded-md border border-border bg-card p-3 sm:col-span-2">
                      <p className="label-micro">Server storage</p>
                      <div className="mt-2 h-2 w-full overflow-hidden rounded-full bg-muted">
                        <div
                          className="h-full bg-success-text"
                          style={{ width: `${ssdPercent}%` }}
                        />
                      </div>
                      <p className="mt-1 font-mono text-code text-muted-foreground">
                        {system
                          ? `${formatBytes(system.ssd.used_bytes)} / ${formatBytes(system.ssd.total_bytes)}`
                          : 'unavailable'}
                      </p>
                    </div>
                    <div className="rounded-md border border-border bg-card p-3">
                      <p className="label-micro">Command access</p>
                      <p
                        className={cn(
                          'mt-1 text-ui',
                          shellCapability(system) === 'disabled'
                            ? 'text-warning-text'
                            : 'text-foreground',
                        )}
                      >
                        {shellPolicyLabel(system)}
                      </p>
                      <p className="mt-1 break-words text-micro text-muted-foreground">
                        {shellPolicyHelper(system)}
                      </p>
                    </div>
                  </div>
                </>
              ) : null}

              {!showSearchFallback && activeSection === 'security' ? (
                <>
                  <SectionHeading
                    title="Security"
                    description="Keyring status, master key, and secrets encrypted at rest."
                  />
                  <div className="mb-2 grid gap-2 sm:grid-cols-2">
                    <div className="rounded-md border border-border bg-card p-3">
                      <p className="label-micro">Keyring</p>
                      <p
                        className={cn(
                          'mt-1 text-ui',
                          system?.keyring?.available === false
                            ? 'text-warning-text'
                            : 'text-foreground',
                        )}
                      >
                        {system?.keyring === undefined
                          ? 'unavailable'
                          : system.keyring.available
                            ? 'available'
                            : 'unavailable'}
                      </p>
                      <p className="mt-1 text-micro text-muted-foreground">
                        Master key stored in the system keyring; secrets are encrypted with
                        AES-256-GCM.
                      </p>
                    </div>
                    <div className="rounded-md border border-border bg-card p-3">
                      <p className="label-micro">Master key</p>
                      <p className="mt-1 font-mono text-code text-foreground">
                        {system?.keyring?.master_key_created_at ?? '—'}
                      </p>
                      <p className="mt-1 text-micro text-muted-foreground">
                        {system?.keyring
                          ? `${system.keyring.encrypted_secret_count} encrypted secret(s)`
                          : 'Encrypted secret count unavailable'}
                      </p>
                    </div>
                    <div className="rounded-md border border-border bg-card p-3">
                      <p className="label-micro">Automation sidecar</p>
                      <p
                        className={cn(
                          'mt-1 text-ui',
                          system?.automation === undefined
                            ? 'text-muted-foreground'
                            : system.automation.reachable
                              ? 'text-foreground'
                              : 'text-warning-text',
                        )}
                      >
                        {system?.automation === undefined
                          ? 'unavailable'
                          : system.automation.reachable
                            ? 'reachable'
                            : 'unreachable'}
                      </p>
                      <p className="mt-1 text-micro text-muted-foreground">
                        The Python automation sidecar that runs PLAN.md /next slices and future
                        workflows.
                      </p>
                    </div>
                    <div className="rounded-md border border-border bg-card p-3">
                      <p className="label-micro">Encryption at rest</p>
                      <p className="mt-1 text-ui text-foreground">AES-256-GCM</p>
                      <p className="mt-1 text-micro text-muted-foreground">
                        API keys are encrypted with the keyring-backed master key. Plaintext
                        secrets are never written to SQLite or returned by the API.
                      </p>
                    </div>
                  </div>
                </>
              ) : null}

              {!showSearchFallback && activeSection === 'usage' ? (
                <>
                  <SectionHeading
                    title="Usage"
                    description="Local token usage across sessions and providers."
                  />
                  <div className="rounded-lg border border-border bg-card p-4">
                    <p className="font-mono text-title tabular-nums text-foreground">—</p>
                    <p className="mt-1 text-ui text-muted-foreground">
                      No usage yet. Start a session to see it here.
                    </p>
                  </div>
                </>
              ) : null}

              {!showSearchFallback && activeSection === 'about' ? (
                <div className="mx-auto flex w-full max-w-2xl flex-col gap-4 py-6">
                  <div className="flex flex-col items-center gap-3 text-center">
                    <VibeGlyph className="h-12 w-12" title="Mothership Vibe" />
                    <h2 className="text-display text-foreground">Mothership Vibe</h2>
                    <p className="font-mono text-code text-muted-foreground">Version {__APP_VERSION__}</p>
                    <p className="text-body text-muted-foreground">
                      Tauri 2 · Rust · Go · Python · React 19 · Tailwind CSS · SQLite WAL
                    </p>
                    <p className="text-ui text-muted-foreground">
                      A local-first AI coding agent for your desktop.
                    </p>
                    <div className="flex flex-wrap items-center justify-center gap-2 text-ui">
                      <a
                        href="https://github.com/climin-ai/mothership-vibe"
                        target="_blank"
                        rel="noreferrer"
                        className="rounded-md border border-border bg-card px-2.5 py-1.5 text-foreground underline-offset-2 hover:bg-muted hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                      >
                        GitHub
                      </a>
                      <a
                        href="https://github.com/climin-ai/mothership-vibe/tree/main/docs"
                        target="_blank"
                        rel="noreferrer"
                        className="rounded-md border border-border bg-card px-2.5 py-1.5 text-foreground underline-offset-2 hover:bg-muted hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                      >
                        Docs
                      </a>
                    </div>
                    {onOpenTour ? (
                      <button
                        type="button"
                        onClick={() => {
                          resetWelcomeTour();
                          setPreferences({ showWelcomeTour: true });
                          closeSettings({ restoreFocus: false });
                          onOpenTour?.(settingsTrigger);
                        }}
                        className={buttonClass}
                      >
                        Open Welcome tour
                      </button>
                    ) : null}
                  </div>

                  <section className="rounded-xl border border-border bg-card p-4">
                    <div className="flex items-start gap-3">
                      <img
                        src="/zvirox-logo.png"
                        alt="Zvirox"
                        className="h-9 w-auto object-contain"
                      />
                      <div className="min-w-0">
                        <h3 className="text-title text-foreground">Maintainer &amp; Builder</h3>
                        <p className="mt-1 text-ui font-medium text-foreground">
                          Prakashpuri Gauswami (@zvirox)
                        </p>
                        <p className="mt-1 text-micro text-muted-foreground">
                          Cybersecurity Analyst &amp; SOC Practitioner · AI Builder · Gujarat, India
                        </p>
                      </div>
                    </div>
                    <p className="mt-3 text-ui text-muted-foreground">
                      Builds privacy-first Linux, web, and Android tools with AI coding agents under
                      the Zvirox open-source project.
                    </p>
                    <div className="mt-3 flex flex-wrap items-center gap-2 text-ui">
                      <a
                        href="https://zvirox.in"
                        target="_blank"
                        rel="noreferrer"
                        className="rounded-md border border-border bg-muted px-2.5 py-1.5 text-foreground underline-offset-2 hover:bg-card hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                      >
                        zvirox.in
                      </a>
                      <a
                        href="https://github.com/zvirox"
                        target="_blank"
                        rel="noreferrer"
                        className="rounded-md border border-border bg-muted px-2.5 py-1.5 text-foreground underline-offset-2 hover:bg-card hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                      >
                        GitHub
                      </a>
                      <a
                        href="mailto:info@zvirox.in"
                        className="rounded-md border border-border bg-muted px-2.5 py-1.5 text-foreground underline-offset-2 hover:bg-card hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                      >
                        info@zvirox.in
                      </a>
                      <a
                        href="mailto:zvirox@proton.me"
                        className="rounded-md border border-border bg-muted px-2.5 py-1.5 text-foreground underline-offset-2 hover:bg-card hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                      >
                        zvirox@proton.me
                      </a>
                    </div>
                  </section>

                  <section className="rounded-xl border border-border bg-card p-4">
                    <div className="flex items-start gap-3">
                      <div className="shrink-0 rounded-md border border-border bg-muted p-1">
                        <img
                          src="/climin-logo.png"
                          alt="Climin AI"
                          className="h-8 w-8 object-contain"
                        />
                      </div>
                      <div className="min-w-0">
                        <h3 className="text-title text-foreground">Native AI Gateway</h3>
                        <p className="mt-1 text-ui font-medium text-foreground">
                          Climin AI Gateway
                        </p>
                        <p className="mt-1 font-mono text-code text-muted-foreground">
                          climin-ai-gateway
                        </p>
                      </div>
                    </div>
                    <p className="mt-3 text-ui text-muted-foreground">
                      The AI gateway built for Mothership Vibe. It handles model access, billing,
                      and model checks for developers.
                    </p>
                    <div className="mt-3 flex flex-wrap items-center gap-2 text-ui">
                      <a
                        href="https://github.com/climin-ai"
                        target="_blank"
                        rel="noreferrer"
                        className="rounded-md border border-border bg-muted px-2.5 py-1.5 text-foreground underline-offset-2 hover:bg-card hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                      >
                        github.com/climin-ai
                      </a>
                    </div>
                  </section>

                  <p className="border-t border-border pt-4 text-center text-micro text-muted-foreground">
                    Nexus Auto is a trademark of Fireworks AI, Inc. Used for API integration
                    attribution; Mothership Vibe is an independent project. © 2026 Mothership Vibe.
                  </p>
                </div>
              ) : null}
            </div>
          </div>
        </div>
      </div>
      </div>

      <RemoveWorkspaceDialog
        workspace={removeTarget}
        open={removeOpen}
        onOpenChange={setRemoveOpen}
      />
    </section>
  );
}

function SectionHeading({ title, description }: { title: string; description: string }) {
  return (
    <div className="flex flex-col gap-1">
      <h2 className="text-title font-semibold text-foreground">{title}</h2>
      <p className="text-ui text-muted-foreground">{description}</p>
    </div>
  );
}

function PreferenceToggle({
  label,
  checked,
  onChange,
}: {
  label: string;
  checked: boolean;
  onChange: (checked: boolean) => void;
}) {
  return (
    <label className="flex items-center justify-between gap-3 px-3 py-2 text-ui text-foreground">
      <span>{label}</span>
      <input
        type="checkbox"
        checked={checked}
        onChange={(event) => onChange(event.target.checked)}
        className="h-3.5 w-3.5 rounded border border-border-strong bg-background accent-primary focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
      />
    </label>
  );
}
