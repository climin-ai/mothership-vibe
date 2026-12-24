import {
  useCallback,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type ComponentType,
  type FormEvent,
} from 'react';
import {
  Bot,
  ChartBar,
  Close,
  Command,
  Folder,
  InfoCircle,
  Layers,
  Palette,
  Search,
  Shield,
  Sliders,
  Sparkles,
  Terminal,
} from '@neaticons/react';
import type { ProviderModelOption, WorkspaceDto } from '@mothership/shared';
import { ApiClientError, api, type AppSettings, type SettingsPatch } from '@/lib/api';
import {
  SETTINGS_SECTIONS,
  SETTINGS_SECTION_GROUPS,
  type SettingsSection,
} from '@/lib/settings-sections';
import { notifySettingsChanged } from '@/lib/settings-sync';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/motion/input';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/motion/select';
import { SectionHeading } from '@/components/settings/SectionHeading';
import { GeneralSection } from '@/components/settings/GeneralSection';
import { AppearanceSection } from '@/components/settings/AppearanceSection';
import { ShortcutsSection } from '@/components/settings/ShortcutsSection';
import { ProvidersSection } from '@/components/settings/ProvidersSection';
import { providerTier, saveProviderTier, type PopularProviderPreset } from '@/lib/provider-presets';
import { ModelsSection } from '@/components/settings/ModelsSection';
import { ModelRolesSection } from '@/components/settings/ModelRolesSection';
import { ProjectsSection } from '@/components/settings/ProjectsSection';
import { CommandsSection } from '@/components/settings/CommandsSection';
import { SecuritySection } from '@/components/settings/SecuritySection';
import { UsageSection } from '@/components/settings/UsageSection';
import { AboutSection } from '@/components/settings/AboutSection';
import { getThemePreference, setThemePreference, type ThemePreference } from '@/lib/theme';
import { setPreferences } from '@/lib/preferences';
import {
  countModelsByPricing,
  fallbackModelOptions,
  filterModels,
  type PricingFilter,
} from '@/lib/model-filters';
import { buildProviderCreateInput } from '@/lib/provider-form';
import { getTabbableElements, isTabbableElement, isVisibleElement } from '@/lib/focus';
import { useEscapeKey } from '@/hooks/use-escape-key';
import { resetWelcomeTour } from '@/lib/welcome-tour';
import { RemoveWorkspaceDialog } from '@/components/modals/RemoveWorkspaceDialog';
import { useSessionStore } from '@/store/session-store';
import { useWorkspaceStore } from '@/store/workspace-store';
import { cn } from '@/lib/utils';

const SECTIONS = SETTINGS_SECTIONS;
const SECTION_GROUPS = SETTINGS_SECTION_GROUPS;

const SECTION_ICONS: Record<
  SettingsSection,
  ComponentType<{ className?: string; 'aria-hidden'?: boolean }>
> = {
  preferences: Sliders,
  appearance: Palette,
  shortcuts: Command,
  providers: Sparkles,
  models: Layers,
  roles: Bot,
  projects: Folder,
  server: Terminal,
  security: Shield,
  usage: ChartBar,
  about: InfoCircle,
};

/**
 * Full-pane Settings workspace with a `bg-sidebar` nav rail, a contrasting
 * `bg-background` content canvas (DESIGN.md §2.1), and modular section panels
 * powered by adopted beUI motion primitives.
 */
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

  const [activeSection, setActiveSection] = useState<SettingsSection>('preferences');
  const [sectionQuery, setSectionQuery] = useState('');
  const [preference, setPreference] = useState<ThemePreference>(() => getThemePreference());
  const searchId = useId();

  const [providerError, setProviderError] = useState<string | null>(null);
  const [providerNotice, setProviderNotice] = useState<string | null>(null);
  const [confirmRemoveProviderId, setConfirmRemoveProviderId] = useState<string | null>(null);
  const [providerActionId, setProviderActionId] = useState<string | null>(null);
  const [providerActionKind, setProviderActionKind] = useState<
    'default' | 'remove' | 'protocol' | null
  >(null);
  const [modelActionId, setModelActionId] = useState<string | null>(null);
  const [preset, setPreset] = useState<PopularProviderPreset | null>(null);
  const [tier, setTier] = useState<PricingFilter>('all');
  const [protocol, setProtocol] = useState<PopularProviderPreset['protocol']>('openai');
  const [connectOpen, setConnectOpen] = useState(false);
  const [connectName, setConnectName] = useState('');
  const [connectBaseUrl, setConnectBaseUrl] = useState('');
  const [connectDefaultModel, setConnectDefaultModel] = useState('');
  const [connectApiKey, setConnectApiKey] = useState('');
  const [connectIsDefault, setConnectIsDefault] = useState(false);
  const [connectError, setConnectError] = useState<string | null>(null);
  const [connecting, setConnecting] = useState(false);

  const [appSettings, setAppSettings] = useState<AppSettings | null>(null);
  const [shellSaving, setShellSaving] = useState<
    'toggle' | 'timeout' | 'mode' | 'auto_compact' | 'questions' | 'budget' | null
  >(null);
  const [shellError, setShellError] = useState<string | null>(null);
  const [shellNotice, setShellNotice] = useState<string | null>(null);
  const [rolesSettingsError, setRolesSettingsError] = useState<string | null>(null);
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

  const [removeTarget, setRemoveTarget] = useState<WorkspaceDto | null>(null);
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
    async (providerId: string, force = false) => {
      if (!force && modelInFlightRef.current.has(providerId)) return;
      if (!force && settingsModelsLoadedRef.current.has(providerId)) return;

      modelInFlightRef.current.add(providerId);
      const sequence = (modelSeqRef.current.get(providerId) ?? 0) + 1;
      modelSeqRef.current.set(providerId, sequence);
      setSettingsModelLoading((current) => ({ ...current, [providerId]: true }));
      try {
        const response = await api.providers.models(providerId, force);
        if (modelSeqRef.current.get(providerId) !== sequence) return;
        settingsModelsLoadedRef.current.add(providerId);
        setSettingsModels((current) => ({
          ...current,
          [providerId]: response.source === 'live' ? response.data : current[providerId] ?? response.data,
        }));
        setSettingsModelMeta((current) => ({
          ...current,
          [providerId]: {
            source: response.source,
            ...(response.warning ? { warning: response.warning } : {}),
          },
        }));
        return response;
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
        if (modelSeqRef.current.get(providerId) === sequence) {
          modelInFlightRef.current.delete(providerId);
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

  useEffect(() => {
    if (settingsOpen) setPreference(getThemePreference());
  }, [settingsOpen]);

  useEffect(() => {
    if (settingsOpen) void refreshSystem();
  }, [settingsOpen, refreshSystem]);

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
    panelRef.current?.focus();
  }, [settingsOpen, settingsSection, clearSettingsSection]);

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
        if (connecting) return true;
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
      if (event.key !== 'Tab' || !panelRef.current || removeOpen || connectOpen) return;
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
  }, [settingsOpen, removeOpen, connectOpen]);

  const connectedProviderKey = providers
    .filter((provider) => provider.has_api_key)
    .map((provider) => provider.id)
    .join(',');

  useEffect(() => {
    if (!settingsOpen || (activeSection !== 'models' && activeSection !== 'roles')) {
      settingsModelsLoadedRef.current.clear();
      return;
    }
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

  useEffect(() => {
    if (!settingsOpen || activeSection !== 'roles') return;
    let cancelled = false;
    setRolesSettingsError(null);
    void (async () => {
      try {
        const current = await api.settings.get();
        if (!cancelled) setAppSettings(current);
      } catch (caught) {
        if (!cancelled) {
          setRolesSettingsError(
            caught instanceof ApiClientError
              ? caught.message
              : 'Could not load the model role defaults.',
          );
        }
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [settingsOpen, activeSection]);

  useEffect(() => {
    if (settingsOpen) return;
    setConnectApiKey('');
    setConnectError(null);
    setConfirmRemoveProviderId(null);
    setConnectOpen(false);
    setModelsRefreshing(false);
    setSectionQuery('');
  }, [settingsOpen]);

  function chooseTheme(next: ThemePreference): void {
    setThemePreference(next);
    setPreference(getThemePreference());
  }

  function startConnect(preset: PopularProviderPreset): void {
    setConnectOpen(true);
    setProviderNotice(null);
    setPreset(preset);
    setProtocol(preset.protocol);
    setTier(preset.id ? providerTier(preset.id) : 'all');
    setConnectName(!preset.id && preset.name === 'Custom provider' ? '' : preset.name);
    setConnectBaseUrl(preset.baseUrl);
    setConnectDefaultModel(preset.defaultModel);
    setConnectApiKey('');
    setConnectIsDefault(false);
    setConnectError(null);
    setProviderError(null);
  }

  async function handleConnectSubmit(event: FormEvent<HTMLFormElement>): Promise<void> {
    event.preventDefault();
    if (connecting) return;
    if (/[{}]/.test(connectBaseUrl) || /%7[bd]/i.test(connectBaseUrl)) {
      setConnectError('Replace the placeholders in the base URL.');
      return;
    }
    if (!connectApiKey.trim() && !providers.some((p) => p.id === preset?.id && p.has_api_key)) {
      setConnectError('Enter your API key.');
      return;
    }
    const built = buildProviderCreateInput({
      protocol,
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
      const created = preset?.id
        ? await api.providers.update(preset.id, {
            protocol,
            default_model: built.input.default_model,
            ...(built.input.api_key ? { api_key: built.input.api_key } : {}),
            ...(built.input.is_default ? { is_default: true } : {}),
          })
        : await api.providers.create(built.input);
      setConnectApiKey('');
      forgetModels(created.id);
      saveProviderTier(created.id, tier);
      setModelPricingFilter('all');
      const catalog = await loadProviderModels(created.id, true);
      const matches = filterModels(catalog?.data ?? [], { pricingFilter: tier });
      if (catalog?.source === 'live' && tier === 'free' && matches[0] &&
          !matches.some((model) => model.id === created.default_model)) {
        await api.providers.update(created.id, { default_model: matches[0].id });
      }
      const notice = catalog?.source !== 'live'
        ? 'Model discovery failed. Check the key and URL, then refresh Models.'
        : !matches.length ? 'No models match this filter. Try Both.'
        : `${matches.length} models available.`;
      await refreshProviders();
      if (built.input.is_default) selectProvider(created.id);
      setConnectOpen(false);
      setConnectApiKey('');
      setProviderNotice(`${created.name} saved. ${notice}`);
    } catch (caught) {
      setConnectError(
        caught instanceof ApiClientError ? caught.message : 'Could not add the provider.',
      );
    } finally {
      setConnecting(false);
    }
  }

  async function clearProviderKey(id: string): Promise<void> {
    if (providerActionId) return;
    setProviderActionId(id);
    setProviderError(null);
    setProviderNotice(null);
    try {
      await api.providers.update(id, { api_key: '' });
      forgetModels(id);
      await refreshProviders();
      setProviderNotice('API key removed.');
    } catch {
      setProviderError('Could not remove the API key.');
    } finally {
      setProviderActionId(null);
    }
  }

  function forgetModels(id: string): void {
    modelSeqRef.current.set(id, (modelSeqRef.current.get(id) ?? 0) + 1);
    modelInFlightRef.current.delete(id);
    settingsModelsLoadedRef.current.delete(id);
    setSettingsModelLoading((current) => ({ ...current, [id]: false }));
    setSettingsModels((current) => {
      const next = { ...current };
      delete next[id];
      return next;
    });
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
      forgetModels(providerId);
      await loadProviderModels(providerId, true);
      await refreshProviders();
    } catch (caught) {
      setProviderError(
        caught instanceof ApiClientError
          ? caught.message
          : 'Could not update the provider protocol.',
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
      forgetModels(providerId);
      saveProviderTier(providerId, 'all');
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
    kind: 'toggle' | 'timeout' | 'mode' | 'auto_compact' | 'questions' | 'budget',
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
      setShellNotice(
        kind === 'auto_compact' || kind === 'questions' || kind === 'budget'
          ? 'Settings saved.'
          : 'Shell settings saved.',
      );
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
    models: filterModels(
      settingsModelMeta[provider.id]?.source === 'fallback' && !settingsModels[provider.id]?.length
        ? fallbackModelOptions(provider)
        : settingsModels[provider.id] ?? fallbackModelOptions(provider), {
      pricingFilter: providerTier(provider.id),
    }),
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

  if (!settingsOpen) return null;

  return (
    <section
      ref={panelRef}
      role="dialog"
      aria-modal="true"
      aria-label="Settings"
      tabIndex={-1}
      className="fixed inset-0 z-50 flex h-dvh w-full items-center justify-center bg-backdrop p-3 focus:outline-hidden sm:p-6"
    >
      <div className="flex h-[min(780px,90dvh)] w-full max-w-[1040px] flex-col overflow-hidden rounded-xl border border-border bg-sidebar shadow-dialog">
        <header className="flex h-12 shrink-0 items-center gap-2 border-b border-border bg-sidebar px-4">
          <h1 className="truncate text-title font-semibold text-foreground">Settings</h1>
          <span className="flex-1" />
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            aria-label="Close settings"
            title="Close"
            onClick={() => closeSettings()}
          >
            <Close aria-hidden="true" className="h-4 w-4" />
          </Button>
        </header>

        <div className="flex min-h-0 flex-1 overflow-hidden">
          <aside className="hidden w-56 shrink-0 flex-col gap-3 overflow-y-auto overscroll-contain border-e border-border bg-sidebar p-3 sm:flex">
            <Input
              id={searchId}
              type="search"
              value={sectionQuery}
              onChange={setSectionQuery}
              placeholder="Search settings…"
              aria-label="Search settings"
              leftIcon={<Search aria-hidden="true" className="h-3.5 w-3.5" />}
            />
            <nav aria-label="Settings sections" className="flex flex-col">
              {groupedSections.map((group, groupIndex) => (
                <div key={group[0]!.id} className="flex flex-col gap-1">
                  {groupIndex > 0 ? (
                    <div role="separator" className="my-2 h-px bg-border" />
                  ) : null}
                  {group.map((section) => {
                    const Icon = SECTION_ICONS[section.id];
                    const active = activeSection === section.id;
                    return (
                      <button
                        key={section.id}
                        type="button"
                        data-active={active || undefined}
                        aria-current={active ? 'page' : undefined}
                        onClick={() => setActiveSection(section.id)}
                        className={cn(
                          'relative flex min-h-9 w-full items-center gap-3 rounded-md px-3 py-2 text-start text-ui transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
                          active
                            ? 'bg-primary-surface font-medium text-primary-text'
                            : 'text-muted-foreground hover:bg-muted hover:text-foreground',
                        )}
                      >
                        <Icon aria-hidden={true} className="h-4 w-4 shrink-0" />
                        <span className="truncate">{section.label}</span>
                      </button>
                    );
                  })}
                </div>
              ))}
              {filteredSections.length === 0 ? (
                <p className="px-2 py-2 text-ui text-muted-foreground">No matching settings.</p>
              ) : null}
            </nav>
          </aside>

          <div className="flex min-w-0 flex-1 flex-col overflow-hidden bg-background">
            <div className="flex flex-col gap-2 border-b border-border bg-sidebar p-3 sm:hidden">
              <Input
                type="search"
                value={sectionQuery}
                onChange={setSectionQuery}
                placeholder="Search settings…"
                aria-label="Search settings"
                leftIcon={<Search aria-hidden="true" className="h-3.5 w-3.5" />}
              />
              <Select
                value={activeSectionVisible ? activeSection : ''}
                onValueChange={(value) => {
                  if (value) setActiveSection(value as SettingsSection);
                }}
              >
                <SelectTrigger aria-label="Settings section" className="h-8 rounded-md bg-background text-ui">
                  <SelectValue placeholder="Select a section" />
                </SelectTrigger>
                <SelectContent>
                  {filteredSections.map((section) => (
                    <SelectItem key={section.id} value={section.id}>
                      {section.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>

            <div key={activeSection} className="@container/settings min-h-0 flex-1 overflow-y-auto overscroll-contain p-4 sm:p-6">
              <div className="mx-auto flex w-full min-w-0 max-w-4xl flex-col gap-5 [overflow-wrap:anywhere]">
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
                          <Button
                            key={section.id}
                            type="button"
                            variant="outline"
                            size="sm"
                            onClick={() => setActiveSection(section.id)}
                          >
                            {section.label}
                          </Button>
                        ))}
                      </div>
                    ) : null}
                  </div>
                ) : null}

                {!showSearchFallback && activeSection === 'preferences' ? <GeneralSection /> : null}

                {!showSearchFallback && activeSection === 'appearance' ? (
                  <AppearanceSection
                    preference={preference}
                    onChoose={chooseTheme}
                    onOpenTour={
                      onOpenTour
                        ? () => {
                            closeSettings({ restoreFocus: false });
                            onOpenTour(settingsTrigger);
                          }
                        : undefined
                    }
                  />
                ) : null}

                {!showSearchFallback && activeSection === 'shortcuts' ? (
                  <ShortcutsSection />
                ) : null}

                {!showSearchFallback && activeSection === 'providers' ? (
                  <ProvidersSection
                    providers={providers}
                    appSettings={appSettings}
                    preset={preset}
                    protocol={protocol}
                    onProtocolChange={setProtocol}
                    tier={tier}
                    onTierChange={setTier}
                    onClearKey={(id) => void clearProviderKey(id)}
                    providerError={providerError}
                    providerNotice={providerNotice}
                    confirmRemoveProviderId={confirmRemoveProviderId}
                    onConfirmRemoveProviderIdChange={setConfirmRemoveProviderId}
                    providerActionId={providerActionId}
                    providerActionKind={providerActionKind}
                    onDefaultProviderChange={(id) => void handleDefaultProviderChange(id)}
                    onSetDefaultProvider={(id) => void handleSetDefaultProvider(id)}
                    onProviderProtocolChange={(id, protocol) =>
                      void handleProviderProtocolChange(id, protocol)
                    }
                    onRemoveProvider={(id) => void handleRemoveProvider(id)}
                    connectOpen={connectOpen}
                    onConnectOpenChange={(open) => {
                      setConnectOpen(open);
                      if (!open) setConnectError(null);
                    }}
                    connectName={connectName}
                    onConnectNameChange={setConnectName}
                    connectBaseUrl={connectBaseUrl}
                    onConnectBaseUrlChange={setConnectBaseUrl}
                    connectDefaultModel={connectDefaultModel}
                    onConnectDefaultModelChange={setConnectDefaultModel}
                    connectApiKey={connectApiKey}
                    onConnectApiKeyChange={setConnectApiKey}
                    connectIsDefault={connectIsDefault}
                    onConnectIsDefaultChange={setConnectIsDefault}
                    connectError={connectError}
                    connecting={connecting}
                    onStartConnect={startConnect}
                    onConnectSubmit={(event) => void handleConnectSubmit(event)}
                  />
                ) : null}

                {!showSearchFallback && activeSection === 'models' ? (
                  <ModelsSection
                    connectedProviders={connectedProviders}
                    modelRowsByProvider={modelRowsByProvider}
                    settingsModelMeta={settingsModelMeta}
                    settingsModelLoading={settingsModelLoading}
                    modelsRefreshing={modelsRefreshing}
                    modelQuery={modelQuery}
                    onModelQueryChange={setModelQuery}
                    modelPricingFilter={modelPricingFilter}
                    onModelPricingFilterChange={setModelPricingFilter}
                    modelCounts={modelCounts}
                    filteredModelCount={filteredModelCount}
                    modelActionId={modelActionId}
                    modelError={modelError}
                    onRefreshAll={() => void refreshAllModels()}
                    onSetDefaultModel={(providerId, modelId) =>
                      void handleSetDefaultModel(providerId, modelId)
                    }
                  />
                ) : null}

                {!showSearchFallback && activeSection === 'roles' ? (
                  <ModelRolesSection
                    providers={providers}
                    modelsByProvider={settingsModels}
                    appSettings={appSettings}
                    loadError={rolesSettingsError}
                    onSaved={(next) => setAppSettings(next)}
                  />
                ) : null}

                {!showSearchFallback && activeSection === 'projects' ? (
                  <ProjectsSection
                    workspaces={workspaces}
                    onOpenFolder={() => {
                      closeSettings();
                      void openFolder();
                    }}
                    onRemove={(workspace) => {
                      setRemoveTarget(workspace);
                      setRemoveOpen(true);
                    }}
                  />
                ) : null}

                {!showSearchFallback && activeSection === 'server' ? (
                  <CommandsSection
                    appSettings={appSettings}
                    system={system}
                    healthy={healthy}
                    healthLoading={healthLoading}
                    timeoutDraft={timeoutDraft}
                    onTimeoutDraftChange={setTimeoutDraft}
                    shellSaving={shellSaving}
                    shellError={shellError}
                    shellNotice={shellNotice}
                    onApplyPatch={(patch, kind) => void applyShellPatch(patch, kind)}
                    onSaveTimeout={saveShellTimeout}
                  />
                ) : null}

                {!showSearchFallback && activeSection === 'security' ? (
                  <SecuritySection system={system} />
                ) : null}

                {!showSearchFallback && activeSection === 'usage' ? <UsageSection /> : null}

                {!showSearchFallback && activeSection === 'about' ? (
                  <AboutSection
                    onOpenTour={
                      onOpenTour
                        ? () => {
                            resetWelcomeTour();
                            setPreferences({ showWelcomeTour: true });
                            closeSettings({ restoreFocus: false });
                            onOpenTour(settingsTrigger);
                          }
                        : undefined
                    }
                  />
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
