import { Refresh, Search } from '@neaticons/react';
import { providerTier } from '@/lib/provider-presets';
import type { ProviderDto, ProviderModelOption } from '@mothership/shared';
import { Button } from '@/components/ui/button';
import { StatefulButton } from '@/components/motion/button';
import { Alert, AlertDescription } from '@/components/motion/alert';
import { AnimatedBadge } from '@/components/motion/animated-badge';
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/motion/collapsible';
import { Input } from '@/components/motion/input';
import { Tabs, TabsList, TabsTrigger } from '@/components/motion/tabs';
import { SectionHeading } from '@/components/settings/SectionHeading';
import { formatProviderName, SettingCard } from '@/components/settings/SettingsPrimitives';
import {
  effectivePricingTier,
  emptyModelsMessage,
  filterModels,
  type PricingFilter,
} from '@/lib/model-filters';

export interface ModelsSectionProps {
  connectedProviders: ProviderDto[];
  modelRowsByProvider: Array<{ provider: ProviderDto; models: ProviderModelOption[] }>;
  settingsModelMeta: Record<string, { source: string; warning?: string }>;
  settingsModelLoading: Record<string, boolean>;
  modelsRefreshing: boolean;
  modelQuery: string;
  onModelQueryChange: (value: string) => void;
  modelPricingFilter: PricingFilter;
  onModelPricingFilterChange: (value: PricingFilter) => void;
  modelCounts: Record<PricingFilter, number>;
  filteredModelCount: number;
  modelActionId: string | null;
  modelError: string | null;
  onRefreshAll: () => void;
  onSetDefaultModel: (providerId: string, modelId: string) => void;
}

export function ModelsSection({
  connectedProviders,
  modelRowsByProvider,
  settingsModelMeta,
  settingsModelLoading,
  modelsRefreshing,
  modelQuery,
  onModelQueryChange,
  modelPricingFilter,
  onModelPricingFilterChange,
  modelCounts,
  filteredModelCount,
  modelActionId,
  modelError,
  onRefreshAll,
  onSetDefaultModel,
}: ModelsSectionProps) {
  const busy =
    modelsRefreshing || connectedProviders.some((provider) => settingsModelLoading[provider.id]);
  const failed = connectedProviders.filter((provider) => settingsModelMeta[provider.id]?.warning);

  return (
    <div className="flex flex-col gap-5">
      <SectionHeading
        title="Models"
        description="Browse and set default models from your connected AI providers."
      />

      {modelError ? (
        <Alert variant="destructive">
          <AlertDescription>{modelError}</AlertDescription>
        </Alert>
      ) : null}

      <div className="flex flex-wrap items-center gap-2">
        <div className="min-w-0 flex-1 basis-44">
          <Input
            id="settings-models-search"
            type="search"
            value={modelQuery}
            onChange={onModelQueryChange}
            placeholder="Search models…"
            aria-label="Search models"
            leftIcon={<Search aria-hidden="true" className="h-3.5 w-3.5" />}
          />
        </div>
        <StatefulButton
          type="button"
          variant="outline"
          size="sm"
          state={busy ? 'loading' : 'idle'}
          disabled={busy}
          loadingText="Refreshing…"
          onClick={onRefreshAll}
        >
          <Refresh aria-hidden="true" className="me-1.5 inline h-3.5 w-3.5" />
          Refresh
        </StatefulButton>
      </div>

      <Tabs
        value={modelPricingFilter}
        onValueChange={(value) => onModelPricingFilterChange(value as PricingFilter)}
      >
        <TabsList aria-label="Filter models by pricing" className="max-w-full w-fit overflow-x-auto overscroll-contain">
          {(['all', 'free', 'paid'] as const).map((filter) => {
            const label = filter === 'all' ? 'All' : filter === 'free' ? 'Free' : 'Paid';
            return (
              <TabsTrigger key={filter} value={filter} disabled={filter !== 'all' && modelCounts[filter] === 0}>
                {label} ({modelCounts[filter].toLocaleString()})
              </TabsTrigger>
            );
          })}
        </TabsList>
      </Tabs>

      {connectedProviders.length === 0 ? (
        <SettingCard className="p-6 text-center">
          <p className="text-ui text-muted-foreground">Connect a provider to browse models.</p>
        </SettingCard>
      ) : null}

      {failed.length > 0 ? (
        <Alert variant="warning">
          <AlertDescription>
            {failed.length === connectedProviders.length
              ? 'Could not refresh models from any provider. Showing saved models.'
              : `Showing saved models for ${failed.length} of ${connectedProviders.length} providers: ${failed.map((provider) => formatProviderName(provider.name)).join(', ')}.`}
          </AlertDescription>
        </Alert>
      ) : null}

      <div className="flex flex-col gap-3">
        {modelRowsByProvider.map(({ provider, models }) => {
          const filtered = filterModels(models, {
            query: modelQuery,
            pricingFilter: modelPricingFilter,
          });
          const meta = settingsModelMeta[provider.id];
          if (filtered.length === 0 && models.length > 0) return null;
          const displayName = formatProviderName(provider.name);

          return (
            <SettingCard key={provider.id}>
              <Collapsible defaultOpen>
                <div className="flex items-center justify-between gap-2 border-b border-border px-4 py-2.5">
                  <CollapsibleTrigger className="min-w-0 flex-1 flex-wrap px-0 py-0 text-start">
                    <span className="label-micro">{displayName}</span>
                    {providerTier(provider.id) !== 'all' && (
                      <span className="ms-2 text-micro text-muted-foreground">{providerTier(provider.id)} only</span>
                    )}
                    <span className="ms-2 font-mono text-micro text-muted-foreground tabular-nums">
                      {filtered.length}
                    </span>
                  </CollapsibleTrigger>
                  {meta?.warning ? (
                    <AnimatedBadge status="warning" size="sm">
                      Saved
                    </AnimatedBadge>
                  ) : null}
                </div>
                <CollapsibleContent>
                  {models.length === 0 && <p className="p-4 text-ui text-muted-foreground">No matching models. Check the key or change the filter in Providers.</p>}
                  <div className="divide-y divide-border">
                    {filtered.map((model) => {
                      const tier = effectivePricingTier(model);
                      const primary = model.label.trim() || model.id;
                      const isDefault = provider.default_model === model.id && provider.is_default;
                      const contextLabel = model.context_limit
                        ? `${Math.round(model.context_limit / 1000).toLocaleString('en-US')}k`
                        : null;

                      return (
                        <div
                          key={`${provider.id}:${model.id}`}
                          className="flex flex-wrap items-center justify-between gap-3 px-4 py-3"
                        >
                          <div className="min-w-0 flex-1 basis-44">
                            <div className="flex flex-wrap items-center gap-1.5">
                              <span
                                className="min-w-0 text-ui font-medium text-foreground [overflow-wrap:anywhere]"
                                title={model.id}
                              >
                                {primary}
                              </span>
                              {model.supports_vision ? (
                                <AnimatedBadge status="neutral" size="sm" showIcon={false}>
                                  Images
                                </AnimatedBadge>
                              ) : null}
                              {model.supported_inputs?.includes('audio') && (
                                <AnimatedBadge status="neutral" size="sm" showIcon={false}>Audio</AnimatedBadge>
                              )}
                              {model.supports_reasoning && (
                                <AnimatedBadge status="neutral" size="sm" showIcon={false}>Reasoning</AnimatedBadge>
                              )}
                              {tier === 'free' ? (
                                <AnimatedBadge status="success" size="sm" showIcon={false}>
                                  Free
                                </AnimatedBadge>
                              ) : null}
                              {tier === 'paid' ? (
                                <AnimatedBadge status="warning" size="sm" showIcon={false}>
                                  Paid
                                </AnimatedBadge>
                              ) : null}
                              {contextLabel ? (
                                <span className="font-mono text-micro text-muted-foreground tabular-nums">
                                  {contextLabel}
                                </span>
                              ) : null}
                            </div>
                          </div>

                          {isDefault ? (
                            <AnimatedBadge status="info" size="sm">
                              Default
                            </AnimatedBadge>
                          ) : (
                            <Button
                              type="button"
                              variant="outline"
                              size="sm"
                              disabled={modelActionId !== null}
                              onClick={() => onSetDefaultModel(provider.id, model.id)}
                            >
                              {modelActionId === `${provider.id}:${model.id}`
                                ? 'Saving…'
                                : 'Set default'}
                            </Button>
                          )}
                        </div>
                      );
                    })}
                  </div>
                </CollapsibleContent>
              </Collapsible>
            </SettingCard>
          );
        })}
      </div>

      {connectedProviders.length > 0 && filteredModelCount === 0 ? (
        <SettingCard className="p-6 text-center">
          <p className="text-ui text-muted-foreground">
            {emptyModelsMessage(modelPricingFilter, modelQuery)}
          </p>
        </SettingCard>
      ) : null}
    </div>
  );
}
