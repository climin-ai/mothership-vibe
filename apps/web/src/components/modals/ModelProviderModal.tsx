import { useCallback, useEffect, useId, useMemo, useRef, useState, type FormEvent } from 'react';
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Refresh, Check, Lock, Search, Close } from '@neaticons/react';
import { Spinner } from '@/components/ui/spinner';
import { Button } from '@/components/ui/button';
import { StatefulButton } from '@/components/motion/button';
import { Alert, AlertContent, AlertDescription, AlertIcon } from '@/components/motion/alert';
import { AnimatedBadge } from '@/components/motion/animated-badge';
import { Checkbox } from '@/components/motion/checkbox';
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/motion/collapsible';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/motion/select';
import {
  REASONING_EFFORTS,
  REASONING_EFFORT_LABELS,
  type ProviderDto,
  type ProviderModelOption,
  type ReasoningEffort,
} from '@mothership/shared';
import { ApiClientError, api } from '@/lib/api';
import {
  canUseModelSelection,
  defaultDraftModelForProvider,
  PROVIDER_KEY_LOCK_NOTE,
} from '@/lib/model-selection';
import {
  countModelsByPricing,
  emptyModelsMessage,
  fallbackModelOptions,
  filterModels,
  type PricingFilter,
} from '@/lib/model-filters';
import { providerTier } from '@/lib/provider-presets';
import { buildProviderCreateInput } from '@/lib/provider-form';
import { cn } from '@/lib/utils';
import { isVisibleElement } from '@/lib/focus';
import { useSessionStore } from '@/store/session-store';
import { ModelRolesConfig } from '@/components/roles/ModelRolesConfig';
import { inferRolePreset, ROLE_PRESET_LABELS } from '@/lib/model-roles-ui';

/**
 * Provider & Model selector (DESIGN.md §6.4).
 *
 * `max-w-2xl`, a searchable grouped provider/model list on the left and a fixed
 * `208px` Reasoning Effort column on the right, plus inline API-key management,
 * live model discovery with Refresh, All/Free/Paid filters and + Add provider.
 */
export function ModelProviderModal() {
  const {
    providers,
    providerModalOpen,
    setProviderModalOpen,
    providerModalTrigger,
    selectedProvider,
    selectedModelId,
    reasoningEffort,
    selectModel,
    persistSelection,
    setReasoningEffort,
    refreshProviders,
    activeSession,
    updateSessionRoles,
  } = useSessionStore();

  const [query, setQuery] = useState('');
  const [pricingFilter, setPricingFilter] = useState<PricingFilter>('all');
  const [draftProviderId, setDraftProviderId] = useState<string | null>(null);
  const [draftModelId, setDraftModelId] = useState<string | null>(null);
  const [draftEffort, setDraftEffort] = useState<ReasoningEffort>(reasoningEffort);
  const [apiKey, setApiKey] = useState('');
  const [savingKey, setSavingKey] = useState(false);
  const [savingSelection, setSavingSelection] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [addOpen, setAddOpen] = useState(false);
  const [addName, setAddName] = useState('');
  const [addBaseUrl, setAddBaseUrl] = useState('');
  const [addProtocol, setAddProtocol] = useState<'auto' | 'openai' | 'messages'>('auto');
  const [addDefaultModel, setAddDefaultModel] = useState('');
  const [addApiKey, setAddApiKey] = useState('');
  const [addIsDefault, setAddIsDefault] = useState(false);
  const [addError, setAddError] = useState<string | null>(null);
  const [addingProvider, setAddingProvider] = useState(false);
  const [providerModels, setProviderModels] = useState<Record<string, ProviderModelOption[]>>({});
  const [modelMeta, setModelMeta] = useState<Record<string, { source: string; warning?: string }>>(
    {},
  );
  const [loadingModels, setLoadingModels] = useState<Record<string, boolean>>({});

  const searchId = useId();
  const keyId = useId();
  const errorId = useId();
  const loadedModelsRef = useRef<Set<string>>(new Set());
  const requestSeqRef = useRef<Map<string, number>>(new Map());
  const providersRef = useRef(providers);
  providersRef.current = providers;
  const wasOpenRef = useRef(false);

  // Restore focus after the UI-SDK dialog has unmounted, so its own restore
  // cannot override the stored trigger.
  useEffect(() => {
    if (providerModalOpen) {
      wasOpenRef.current = true;
      return;
    }
    if (!wasOpenRef.current) return;
    wasOpenRef.current = false;
    const frame = requestAnimationFrame(() => {
      if (isVisibleElement(providerModalTrigger)) providerModalTrigger?.focus();
    });
    return () => cancelAnimationFrame(frame);
  }, [providerModalOpen, providerModalTrigger]);

  const fetchModels = useCallback(async (providerId: string, force = false): Promise<void> => {
    if (!force && loadedModelsRef.current.has(providerId)) return;

    const sequence = (requestSeqRef.current.get(providerId) ?? 0) + 1;
    requestSeqRef.current.set(providerId, sequence);
    setLoadingModels((current) => ({ ...current, [providerId]: true }));

    try {
      const response = await api.providers.models(providerId, force);
      if (requestSeqRef.current.get(providerId) !== sequence) return;
      loadedModelsRef.current.add(providerId);
      const provider = providersRef.current.find((entry) => entry.id === providerId);
      const models = response.source === 'fallback' && provider && !response.data.length
        ? fallbackModelOptions(provider)
        : response.data;
      setProviderModels((current) => ({ ...current, [providerId]: models }));
      setModelMeta((current) => ({
        ...current,
        [providerId]: {
          source: response.source,
          ...(response.warning ? { warning: response.warning } : {}),
        },
      }));
    } catch (caught) {
      if (requestSeqRef.current.get(providerId) !== sequence) return;
      const provider = providersRef.current.find((entry) => entry.id === providerId);
      if (provider) {
        setProviderModels((current) => ({
          ...current,
          [providerId]: fallbackModelOptions(provider),
        }));
      }
      setModelMeta((current) => ({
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
      if (requestSeqRef.current.get(providerId) === sequence) {
        setLoadingModels((current) => ({ ...current, [providerId]: false }));
      }
    }
  }, []);

  // Re-seed the draft every time the modal opens.
  useEffect(() => {
    if (!providerModalOpen) return;
    setDraftProviderId(selectedProvider?.id ?? null);
    setDraftModelId(selectedModelId);
    setDraftEffort(reasoningEffort);
    setQuery('');
    setPricingFilter('all');
    setApiKey('');
    setError(null);
    setSavingKey(false);
    setSavingSelection(false);
    setAddOpen(false);
    setAddName('');
    setAddBaseUrl('');
    setAddProtocol('auto');
    setAddDefaultModel('');
    setAddApiKey('');
    setAddIsDefault(false);
    setAddError(null);
    setAddingProvider(false);
  }, [providerModalOpen, selectedProvider, selectedModelId, reasoningEffort]);

  // G4: fetch live models for configured providers on modal open.
  useEffect(() => {
    if (!providerModalOpen) return;

    loadedModelsRef.current.clear();
    // Keep request generations monotonic across closes and reopens.
    setProviderModels({});
    setModelMeta({});
    setLoadingModels({});

    const initial: Record<string, ProviderModelOption[]> = {};
    for (const provider of providersRef.current) {
      if (!provider.has_api_key) continue;
      initial[provider.id] = fallbackModelOptions(provider);
    }
    setProviderModels(initial);

    for (const provider of providersRef.current) {
      if (provider.has_api_key) void fetchModels(provider.id);
    }
  }, [providerModalOpen, fetchModels]);

  const draftProvider = useMemo(
    () => providers.find((provider) => provider.id === draftProviderId) ?? null,
    [providers, draftProviderId],
  );

  const modelsForProvider = (provider: ProviderDto): ProviderModelOption[] => {
    if (!provider.has_api_key) return [];
    return filterModels(providerModels[provider.id] ?? fallbackModelOptions(provider), { pricingFilter: providerTier(provider.id) });
  };

  const grouped = useMemo(() => {
    const needle = query.trim().toLowerCase();

    return providers
      .map((provider) => {
        const allModels = provider.has_api_key
          ? modelsForProvider(provider)
          : [];
        const models = filterModels(allModels, { query, pricingFilter });
        const providerNameMatch =
          needle.length === 0 || provider.name.toLowerCase().includes(needle);
        const visible = provider.has_api_key
          ? models.length > 0 || (needle.length > 0 && providerNameMatch)
          : providerNameMatch;
        return { provider, models, visible };
      })
      .filter((group) => group.visible);
  }, [providers, providerModels, query, pricingFilter]);

  const queryFilteredModels = useMemo(
    () =>
      providers
        .filter((provider) => provider.has_api_key)
        .flatMap((provider) =>
          filterModels(modelsForProvider(provider), {
            query,
            pricingFilter: 'all',
          }),
        ),
    [providers, providerModels, query],
  );
  const counts = useMemo(() => countModelsByPricing(queryFilteredModels), [queryFilteredModels]);
  const filteredModelCount = grouped.reduce((total, group) => total + group.models.length, 0);
  const showEmpty =
    (draftProvider?.has_api_key || pricingFilter !== 'all' || query.trim().length > 0) && filteredModelCount === 0;
  const emptyText =
    providers.length === 0 ? 'No providers added yet.' : emptyModelsMessage(pricingFilter, query);

  function resetAddForm(): void {
    setAddName('');
    setAddBaseUrl('');
    setAddProtocol('auto');
    setAddDefaultModel('');
    setAddApiKey('');
    setAddIsDefault(false);
    setAddError(null);
  }

  async function handleAddProvider(event: FormEvent<HTMLFormElement>): Promise<void> {
    event.preventDefault();
    if (addingProvider) return;

    const built = buildProviderCreateInput({
      name: addName,
      baseUrl: addBaseUrl,
      protocol: addProtocol,
      defaultModel: addDefaultModel,
      apiKey: addApiKey,
      isDefault: addIsDefault,
    });

    if (!built.input) {
      setAddError(built.error);
      return;
    }

    setAddingProvider(true);
    setAddError(null);

    try {
      const created = await api.providers.create(built.input);
      await refreshProviders();
      resetAddForm();
      setAddOpen(false);
      setDraftProviderId(created.id);
      setDraftModelId(created.default_model);
      setDraftEffort('default');
      selectModel(created.id, created.default_model);
      setProviderModels((current) => ({
        ...current,
        [created.id]: fallbackModelOptions(created),
      }));
      loadedModelsRef.current.delete(created.id);
      await fetchModels(created.id, true);
    } catch (caught) {
      setAddError(
        caught instanceof ApiClientError
          ? caught.message
          : 'Could not add the provider. Check the server and retry.',
      );
    } finally {
      setAddingProvider(false);
    }
  }

  async function handleProtocolChange(protocol: 'auto' | 'openai' | 'messages'): Promise<void> {
    if (!draftProvider || savingKey) return;
    setSavingKey(true);
    setError(null);
    try {
      await api.providers.update(draftProvider.id, { protocol });
      await refreshProviders();
      loadedModelsRef.current.delete(draftProvider.id);
      await fetchModels(draftProvider.id, true);
    } catch (caught) {
      setError(
        caught instanceof ApiClientError ? caught.message : 'Could not update the provider protocol.',
      );
    } finally {
      setSavingKey(false);
    }
  }

  async function handleSaveKey(): Promise<void> {
    if (!draftProvider || apiKey.trim().length === 0 || savingKey) return;

    setSavingKey(true);
    setError(null);

    try {
      await api.providers.update(draftProvider.id, { api_key: apiKey.trim() });
      setApiKey('');
      await refreshProviders();
      setProviderModels((current) => ({
        ...current,
        [draftProvider.id]: fallbackModelOptions(draftProvider),
      }));
      loadedModelsRef.current.delete(draftProvider.id);
      await fetchModels(draftProvider.id, true);
    } catch (caught) {
      setError(
        caught instanceof ApiClientError
          ? caught.message
          : 'Could not save the API key. Check the server and retry.',
      );
    } finally {
      setSavingKey(false);
    }
  }

  async function handleApply(): Promise<void> {
    if (
      savingSelection ||
      !draftProvider ||
      !draftModel ||
      !canUseModelSelection(draftProvider, draftModelId) ||
      !draftModelId
    ) {
      return;
    }

    setSavingSelection(true);
    setError(null);

    try {
      await persistSelection(draftProvider.id, draftModelId, effectiveEffort);
      selectModel(draftProvider.id, draftModelId);
      setReasoningEffort(effectiveEffort);
      setProviderModalOpen(false);
    } catch (caught) {
      setError(
        caught instanceof ApiClientError
          ? caught.message
          : 'Could not save the model selection. Check the server and retry.',
      );
    } finally {
      setSavingSelection(false);
    }
  }

  function handleOpenChange(open: boolean): void {
    if (!open && providerModalTrigger) providerModalTrigger.focus();
    setProviderModalOpen(open);
  }

  const draftModels = draftProvider ? modelsForProvider(draftProvider) : [];
  const draftModel = draftModelId
    ? draftModels.find((model) => model.id === draftModelId)
    : undefined;
  const advertisedLevels = draftModel?.reasoning_levels ?? [];
  const effectiveEffort = advertisedLevels.includes(draftEffort) ? draftEffort : 'default';

  return (
    <Dialog open={providerModalOpen} onOpenChange={handleOpenChange}>
      <DialogContent
        className="flex max-h-[90dvh] w-[calc(100%-2rem)] max-w-2xl flex-col gap-0 overflow-hidden p-0 sm:max-w-2xl"
        showCloseButton={false}
      >
        <DialogHeader className="flex flex-row items-center justify-between gap-2 border-b border-border px-4 py-3 shrink-0">
          <DialogTitle className="text-title">Provider &amp; Model</DialogTitle>
          <DialogClose render={<Button variant="ghost" size="icon-sm" aria-label="Close" />}>
            <Close aria-hidden="true" />
          </DialogClose>
        </DialogHeader>

        <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
          <div className="border-b border-border px-4 py-3">
            <label htmlFor={searchId} className="sr-only">
              Search providers and models
            </label>
            <div className="relative">
              <Search
                aria-hidden="true"
                className="pointer-events-none absolute start-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-text-muted"
              />
              <input
                id={searchId}
                type="search"
                autoFocus
                value={query}
                onChange={(event) => setQuery(event.target.value)}
                placeholder="Search providers or models…"
                className="w-full rounded-md border border-border-strong bg-background py-2 ps-8 pe-3 text-ui text-foreground placeholder:text-muted-foreground transition-colors duration-150 hover:border-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
              />
            </div>

            <div
              role="group"
              aria-label="Filter models by pricing"
              className="mt-2 flex flex-wrap items-center gap-1.5"
            >
              {(['all', 'free', 'paid'] as const).map((filter) => {
                const label = filter === 'all' ? 'All' : filter === 'free' ? 'Free' : 'Paid';
                return (
                  <button
                    key={filter}
                    type="button"
                    aria-pressed={pricingFilter === filter}
                    onClick={() => setPricingFilter(filter)}
                    className={cn(
                      'rounded-md border px-2 py-1 text-micro transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
                      pricingFilter === filter
                        ? 'border-border bg-muted text-foreground'
                        : 'border-border bg-card text-muted-foreground hover:bg-muted hover:text-foreground',
                    )}
                  >
                    {label} ({counts[filter]})
                  </button>
                );
              })}
            </div>
          </div>

          <div className="border-b border-border px-4 py-3">
            <button
              type="button"
              aria-expanded={addOpen}
              onClick={() => {
                setAddOpen((open) => !open);
                setAddError(null);
              }}
              className="flex items-center gap-1.5 rounded-md border border-border bg-card px-2.5 py-1.5 text-ui text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
            >
              <span>+ Add provider</span>
            </button>

            {addOpen ? (
              <form
                onSubmit={(event) => void handleAddProvider(event)}
                className="mt-3 flex flex-col gap-2"
              >
                <div className="grid gap-2 sm:grid-cols-2">
                  <label className="flex min-w-0 flex-col gap-1 text-micro text-muted-foreground">
                    Name
                    <input
                      value={addName}
                      disabled={addingProvider}
                      onChange={(event) => setAddName(event.target.value)}
                      placeholder="Local vLLM"
                      className="min-w-0 rounded-md border border-border-strong bg-background px-2 py-1 font-mono text-code text-foreground placeholder:text-muted-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:bg-sidebar"
                    />
                  </label>
                  <label className="flex min-w-0 flex-col gap-1 text-micro text-muted-foreground">
                    API URL
                    <input
                      value={addBaseUrl}
                      disabled={addingProvider}
                      onChange={(event) => setAddBaseUrl(event.target.value)}
                      placeholder="https://api.example.com/v1"
                      className="min-w-0 rounded-md border border-border-strong bg-background px-2 py-1 font-mono text-code text-foreground placeholder:text-muted-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:bg-sidebar"
                    />
                  </label>
                  <div className="flex min-w-0 flex-col gap-1 text-micro text-muted-foreground">
                    <span>Protocol</span>
                    <Select
                      value={addProtocol}
                      disabled={addingProvider}
                      onValueChange={(next) =>
                        setAddProtocol(next as 'auto' | 'openai' | 'messages')
                      }
                    >
                      <SelectTrigger
                        aria-label="Provider protocol"
                        className="h-8 px-3 font-mono text-code"
                      >
                        <SelectValue placeholder="Protocol" />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="auto">auto (detect from URL)</SelectItem>
                        <SelectItem value="openai">openai (/chat/completions)</SelectItem>
                        <SelectItem value="messages">messages (/v1/messages)</SelectItem>
                      </SelectContent>
                    </Select>
                  </div>
                  <label className="flex min-w-0 flex-col gap-1 text-micro text-muted-foreground">
                    Default model
                    <input
                      value={addDefaultModel}
                      disabled={addingProvider}
                      onChange={(event) => setAddDefaultModel(event.target.value)}
                      placeholder="qwen3-coder"
                      className="min-w-0 rounded-md border border-border-strong bg-background px-2 py-1 font-mono text-code text-foreground placeholder:text-muted-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:bg-sidebar"
                    />
                  </label>
                  <label className="flex min-w-0 flex-col gap-1 text-micro text-muted-foreground">
                    API key (optional)
                    <input
                      type="password"
                      autoComplete="off"
                      value={addApiKey}
                      disabled={addingProvider}
                      onChange={(event) => setAddApiKey(event.target.value)}
                      placeholder="Stored encrypted"
                      className="min-w-0 rounded-md border border-border-strong bg-background px-2 py-1 font-mono text-code text-foreground placeholder:text-muted-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:bg-sidebar"
                    />
                  </label>
                </div>

                <Checkbox
                  checked={addIsDefault}
                  disabled={addingProvider}
                  onCheckedChange={setAddIsDefault}
                  label="Set as default"
                  className="gap-2 text-ui text-muted-foreground"
                />

                {addError ? (
                  <Alert variant="destructive" role="alert" className="rounded-lg px-3 py-2 text-micro">
                    <AlertIcon />
                    <AlertContent>
                      <AlertDescription className="text-current">{addError}</AlertDescription>
                    </AlertContent>
                  </Alert>
                ) : null}

                <div className="flex items-center gap-2">
                  <StatefulButton
                    type="submit"
                    size="sm"
                    state={addingProvider ? 'loading' : 'idle'}
                    disabled={addingProvider}
                    loadingText="Adding…"
                  >
                    Add provider
                  </StatefulButton>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    disabled={addingProvider}
                    onClick={() => {
                      setAddOpen(false);
                      resetAddForm();
                    }}
                  >
                    Cancel
                  </Button>
                </div>
              </form>
            ) : null}
          </div>

          <div className="flex flex-col sm:flex-row">
            <div
              role="group"
              aria-label="Providers and models"
              className="min-w-0 flex-1 px-2 py-2"
            >
              {grouped.map(({ provider, models }) => {
                const meta = modelMeta[provider.id];
                return (
                  <section key={provider.id} className="mb-2">
                    <div className="flex items-center gap-1.5">
                      <button
                        type="button"
                        aria-pressed={draftProviderId === provider.id}
                        onClick={() => {
                          if (draftProviderId !== provider.id) setDraftEffort('default');
                          setDraftProviderId(provider.id);
                          setDraftModelId((current) =>
                            draftProviderId === provider.id && current
                              ? current
                              : defaultDraftModelForProvider(
                                  provider,
                                  current,
                                  modelsForProvider(provider).map((model) => model.id),
                                ),
                          );
                        }}
                        className="flex min-w-0 flex-1 items-center rounded-md px-2 py-1.5 text-start label-micro transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                      >
                        <span className="min-w-0 truncate" title={provider.name}>
                          {provider.name}
                        </span>
                        {provider.effective_protocol === 'messages' ? (
                          <span className="ms-1.5 rounded border border-border bg-background px-1 py-0.5 font-mono text-micro text-muted-foreground">
                            messages
                          </span>
                        ) : null}
                        {provider.is_default ? (
                          <span className="ms-1.5 rounded border border-primary bg-primary-surface px-1 py-0.5 text-primary-text">
                            default
                          </span>
                        ) : null}
                      </button>

                      {provider.has_api_key ? (
                        <button
                          type="button"
                          aria-label={`Refresh ${provider.name} models`}
                          disabled={Boolean(loadingModels[provider.id])}
                          onClick={() => {
                            loadedModelsRef.current.delete(provider.id);
                            void fetchModels(provider.id, true);
                          }}
                          className="inline-flex min-h-6 shrink-0 items-center gap-1 rounded-md border border-border bg-card px-2 py-1 text-micro text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:text-muted-foreground"
                        >
                          <Refresh
                            aria-hidden="true"
                            className={cn('h-3 w-3', loadingModels[provider.id] && 'animate-spin')}
                          />
                          <span>Refresh</span>
                        </button>
                      ) : null}
                    </div>

                    {!provider.has_api_key ? (
                      <p className="px-2 pb-1 text-micro text-muted-foreground">
                        {PROVIDER_KEY_LOCK_NOTE}
                      </p>
                    ) : null}

                    {meta?.warning ? (
                      <p role="status" className="px-2 pb-1 text-micro text-warning-text">
                        {meta.warning}
                      </p>
                    ) : null}

                    {models.map((model) => {
                      const locked = !provider.has_api_key;
                      const isSelected =
                        draftProviderId === provider.id && draftModelId === model.id;

                      return (
                        <button
                          key={`${provider.id}:${model.id}`}
                          type="button"
                          disabled={locked}
                          aria-pressed={isSelected}
                          onClick={() => {
                            if (locked) return;
                            setDraftProviderId(provider.id);
                            if (model.id !== draftModelId || draftProviderId !== provider.id) setDraftEffort('default');
                            setDraftModelId(model.id);
                          }}
                          className={cn(
                            'flex w-full items-center justify-between gap-2 rounded-md px-2 py-1.5 text-start text-ui transition-colors duration-150',
                            locked
                              ? 'cursor-not-allowed text-muted-foreground disabled:text-muted-foreground'
                              : isSelected
                                ? 'bg-primary-surface text-primary-text'
                                : 'text-muted-foreground hover:bg-muted hover:text-foreground',
                          )}
                        >
                          <span className="min-w-0">
                            <span className="flex items-center gap-1.5">
                              <span className="truncate" title={model.id}>
                                {model.label}
                              </span>
                              {model.supports_vision === true ? (
                                <AnimatedBadge
                                  status="neutral"
                                  size="sm"
                                  showIcon={false}
                                  className="h-5 shrink-0 px-1.5 font-mono text-micro"
                                >
                                  Images
                                </AnimatedBadge>
                              ) : null}
                              {model.supported_inputs?.includes('audio') && <span className="text-micro">Audio</span>}
                              {model.context_limit && <span className="text-micro">{model.context_limit.toLocaleString()} tokens</span>}
                              {model.pricing_tier === 'free' ? (
                                <AnimatedBadge
                                  status="success"
                                  size="sm"
                                  showIcon={false}
                                  className="h-5 shrink-0 px-1.5 font-mono text-micro"
                                >
                                  Free
                                </AnimatedBadge>
                              ) : null}
                              {model.pricing_tier === 'paid' ? (
                                <AnimatedBadge
                                  status="warning"
                                  size="sm"
                                  showIcon={false}
                                  className="h-5 shrink-0 px-1.5 font-mono text-micro"
                                >
                                  Paid
                                </AnimatedBadge>
                              ) : null}
                            </span>
                          </span>
                          {isSelected && !locked ? (
                            <Check aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />
                          ) : null}
                        </button>
                      );
                    })}
                  </section>
                );
              })}

              {showEmpty || grouped.length === 0 ? (
                <p className="px-2 py-6 text-center text-ui text-muted-foreground">{emptyText}</p>
              ) : null}
            </div>

            <div className="w-full border-t border-border px-3 py-3 sm:w-[208px] sm:shrink-0 sm:border-t-0 sm:border-s">
              <p className="label-micro">Reasoning level</p>
              <div className="mt-1.5 flex flex-col gap-1">
                {REASONING_EFFORTS.filter((level) => level === 'default' || advertisedLevels.includes(level)).map((effort) => {
                  const isSelected = effectiveEffort === effort;
                  const isAdvertised = advertisedLevels.includes(effort);

                  return (
                    <button
                      key={effort}
                      type="button"
                      aria-pressed={isSelected}
                      title={isAdvertised ? 'Listed by the provider' : undefined}
                      onClick={() => setDraftEffort(effort)}
                      className={cn(
                        'flex items-center justify-between rounded-md px-2 py-1.5 text-ui transition-colors duration-150',
                        isSelected
                          ? 'bg-primary-surface text-primary-text'
                          : 'text-muted-foreground hover:bg-muted hover:text-foreground',
                      )}
                    >
                      <span className="flex items-center gap-1.5">
                        <span>{REASONING_EFFORT_LABELS[effort]}</span>
                        {isAdvertised ? (
                          <span
                            aria-hidden="true"
                            className="h-1.5 w-1.5 rounded-full bg-muted-foreground"
                          />
                        ) : null}
                      </span>
                      {isSelected ? <Check aria-hidden="true" className="h-3.5 w-3.5" /> : null}
                    </button>
                  );
                })}
              </div>

              {draftProvider ? (
                <>
                  <div className="mt-4 border-t border-border pt-3">
                    <p className="label-micro">Reasoning support</p>
                    <p className="mt-1 font-mono text-code text-foreground">
                      {formatReasoningSummary(draftModel)}
                    </p>
                  </div>
                  <div className="mt-4 border-t border-border pt-3">
                    <p className="label-micro">Context size</p>
                    <p className="mt-1 font-mono text-code text-foreground">
                      {formatCapacity(draftModelId, draftModels, draftProvider.slug)}
                    </p>
                  </div>
                  <div className="mt-4 border-t border-border pt-3">
                    <p className="label-micro">Accepts</p>
                    <div className="mt-1.5 flex flex-wrap gap-1">
                      {formatSupportedInputs(draftModel).map((input) => (
                        <span
                          key={input}
                          className="rounded border border-border bg-muted px-1.5 py-0.5 font-mono text-micro text-muted-foreground"
                        >
                          {input}
                        </span>
                      ))}
                    </div>
                  </div>
                </>
              ) : null}
            </div>
          </div>

          {draftProvider ? (
            <div className="border-t border-border px-4 py-3">
              <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
                <label htmlFor={keyId} className="flex items-center gap-2 text-ui text-muted-foreground">
                  <span>{draftProvider.name} API key</span>
                  <AnimatedBadge
                    status={draftProvider.has_api_key ? 'success' : 'neutral'}
                    size="sm"
                    showIcon={false}
                    className="h-5 px-1.5 font-mono text-micro"
                  >
                    {draftProvider.has_api_key ? 'key saved' : 'no key'}
                  </AnimatedBadge>
                </label>
                <div className="flex items-center gap-1.5 text-micro text-muted-foreground">
                  <span>Protocol</span>
                  <Select
                    value={draftProvider.protocol ?? 'auto'}
                    disabled={savingKey}
                    onValueChange={(next) => {
                      void handleProtocolChange(next as 'auto' | 'openai' | 'messages');
                    }}
                  >
                    <SelectTrigger
                      aria-label={`${draftProvider.name} protocol`}
                      className="h-7 min-w-[112px] px-2.5 font-mono text-micro"
                    >
                      <SelectValue placeholder="Protocol" />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="auto">auto</SelectItem>
                      <SelectItem value="openai">openai</SelectItem>
                      <SelectItem value="messages">messages</SelectItem>
                    </SelectContent>
                  </Select>
                </div>
              </div>

              <div className="flex gap-2">
                <input
                  id={keyId}
                  type="password"
                  autoComplete="off"
                  value={apiKey}
                  disabled={savingKey}
                  onChange={(event) => setApiKey(event.target.value)}
                  placeholder="Paste an API key"
                  className="min-w-0 flex-1 rounded-md border border-border-strong bg-background px-3 py-1.5 font-mono text-code text-foreground placeholder:text-muted-foreground transition-colors duration-150 hover:border-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:bg-sidebar"
                />
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={() => void handleSaveKey()}
                  disabled={savingKey || apiKey.trim().length === 0}
                >
                  {savingKey ? (
                    <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <Lock aria-hidden="true" className="h-3.5 w-3.5" />
                  )}
                  <span>Save</span>
                </Button>
              </div>

              <p className="mt-1.5 text-micro text-muted-foreground">
                Stored encrypted and never shown again.
              </p>
            </div>
          ) : null}

          {activeSession?.kind === 'code' ? (
            <section
              data-role-config-section
              className="border-t border-border px-4 py-3"
            >
              <Collapsible defaultOpen={Boolean(activeSession.model_roles)}>
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="min-w-0 flex-1">
                    <p className="label-micro text-muted-foreground">Model roles</p>
                    <p className="mt-0.5 text-micro text-muted-foreground">
                      Optional for this Code session. The single model stays the default; roles never change permissions.
                    </p>
                  </div>
                  <CollapsibleTrigger
                    aria-label={`Model roles: ${ROLE_PRESET_LABELS[inferRolePreset(activeSession.model_roles)]}`}
                    className="rounded-md border border-border bg-card px-2.5 py-1 text-ui text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                  >
                    <span>{ROLE_PRESET_LABELS[inferRolePreset(activeSession.model_roles)]}</span>
                  </CollapsibleTrigger>
                </div>
                <CollapsibleContent>
                  <div className="mt-3">
                    <ModelRolesConfig
                      key={activeSession.id}
                      mode="session"
                      providers={providers}
                      modelsByProvider={providerModels}
                      roles={activeSession.model_roles ?? null}
                      executor={
                        activeSession.provider_id && activeSession.model_id
                          ? { provider_id: activeSession.provider_id, model_id: activeSession.model_id }
                          : selectedProvider && selectedModelId
                            ? { provider_id: selectedProvider.id, model_id: selectedModelId }
                            : null
                      }
                      onSave={async (roles) => {
                        await updateSessionRoles(activeSession.id, roles);
                      }}
                    />
                  </div>
                </CollapsibleContent>
              </Collapsible>
            </section>
          ) : null}
        </div>

        {error ? (
          <Alert
            id={errorId}
            variant="destructive"
            role="alert"
            className="shrink-0 rounded-none border-t border-destructive/20 px-4 py-2 text-micro"
          >
            <AlertIcon />
            <AlertContent>
              <AlertDescription className="text-current">{error}</AlertDescription>
            </AlertContent>
          </Alert>
        ) : null}

        <div className="flex shrink-0 items-center justify-end gap-2 border-t border-border bg-sidebar px-4 py-3">
          <Button type="button" variant="outline" onClick={() => handleOpenChange(false)}>
            Cancel
          </Button>
          <Button
            type="button"
            size="sm"
            onClick={() => void handleApply()}
            disabled={
              savingSelection ||
              !draftProvider ||
              !draftModel ||
              !canUseModelSelection(draftProvider, draftModelId)
            }
          >
            {savingSelection ? (
              <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
            ) : null}
            <span>{savingSelection ? 'Saving…' : 'Use this model'}</span>
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}

/** Context capacity from the live/catalog model option, or unavailable. */
function formatCapacity(
  modelId: string | null,
  models: ProviderModelOption[],
  providerSlug?: string,
): string {
  if (!modelId) return 'Not available';
  const model = models.find((entry) => entry.id === modelId);
  if (model?.context_limit) {
    if (model.context_limit >= 1_000_000) {
      const millions = Number((model.context_limit / 1_000_000).toFixed(1));
      return `${millions.toLocaleString('en-US')}M tokens`;
    }
    return `${Math.round(model.context_limit / 1000).toLocaleString('en-US')}k tokens`;
  }
  if (
    providerSlug === 'fireworks' &&
    (modelId === 'auto' || modelId === 'accounts/fireworks/routers/nexus')
  ) {
    return 'Provider-managed';
  }
  return 'Not available';
}

function formatReasoningSummary(model: ProviderModelOption | undefined): string {
  if (!model) return 'Not confirmed';
  const levels = model.reasoning_levels ?? [];
  if (levels.length > 0) {
    return `Available: ${levels.map((level) => REASONING_EFFORT_LABELS[level]).join(' · ')}`;
  }
  if (model.supports_reasoning === true) return 'Set by the model';
  return 'Not confirmed';
}

function formatSupportedInputs(model: ProviderModelOption | undefined): string[] {
  const inputs = model?.supported_inputs;
  if (!inputs || inputs.length === 0) return ['Text'];
  return inputs.map((input) => (input === 'text' ? 'Text' : input === 'image' ? 'Image' : input === 'audio' ? 'Audio' : 'Tools'));
}
