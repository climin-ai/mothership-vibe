import { useState, type FormEvent } from 'react';
import { Plus, Trash } from '@neaticons/react';
import type { ProviderDto } from '@mothership/shared';
import type { AppSettings } from '@/lib/api';
import { Button } from '@/components/ui/button';
import { StatefulButton } from '@/components/motion/button';
import { Alert, AlertDescription } from '@/components/motion/alert';
import { AnimatedBadge } from '@/components/motion/animated-badge';
import { Checkbox } from '@/components/motion/checkbox';
import { Dialog, DialogContent, DialogTitle } from '@/components/ui/dialog';
import { POPULAR_PROVIDERS, type PopularProviderPreset } from '@/lib/provider-presets';
import type { PricingFilter } from '@/lib/model-filters';
import type { ProviderProtocol } from '@mothership/shared';
import { Input } from '@/components/motion/input';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/motion/select';
import { SectionHeading } from '@/components/settings/SectionHeading';
import {
  displayEndpoint,
  formatProviderName,
  SettingCard,
  SettingGroupLabel,
} from '@/components/settings/SettingsPrimitives';

export interface ProvidersSectionProps {
  providers: ProviderDto[];
  appSettings: AppSettings | null;
  providerError: string | null;
  providerNotice: string | null;
  confirmRemoveProviderId: string | null;
  onConfirmRemoveProviderIdChange: (providerId: string | null) => void;
  providerActionId: string | null;
  providerActionKind: 'default' | 'remove' | 'protocol' | null;
  onDefaultProviderChange: (providerId: string) => void;
  onSetDefaultProvider: (providerId: string) => void;
  onProviderProtocolChange: (providerId: string, protocol: 'auto' | 'openai' | 'messages') => void;
  onRemoveProvider: (providerId: string) => void;
  preset: PopularProviderPreset | null;
  protocol: ProviderProtocol;
  onProtocolChange: (value: ProviderProtocol) => void;
  tier: PricingFilter;
  onTierChange: (value: PricingFilter) => void;
  onClearKey: (id: string) => void;
  connectOpen: boolean;
  onConnectOpenChange: (open: boolean) => void;
  connectName: string;
  onConnectNameChange: (value: string) => void;
  connectBaseUrl: string;
  onConnectBaseUrlChange: (value: string) => void;
  connectDefaultModel: string;
  onConnectDefaultModelChange: (value: string) => void;
  connectApiKey: string;
  onConnectApiKeyChange: (value: string) => void;
  connectIsDefault: boolean;
  onConnectIsDefaultChange: (value: boolean) => void;
  connectError: string | null;
  connecting: boolean;
  onStartConnect: (preset: PopularProviderPreset) => void;
  onConnectSubmit: (event: FormEvent<HTMLFormElement>) => void;
}

export function ProvidersSection({
  providers,
  appSettings,
  providerError,
  providerNotice,
  confirmRemoveProviderId,
  onConfirmRemoveProviderIdChange,
  providerActionId,
  providerActionKind,
  onDefaultProviderChange,
  onSetDefaultProvider,
  onProviderProtocolChange,
  onRemoveProvider,
  preset,
  protocol,
  onProtocolChange,
  tier,
  onTierChange,
  onClearKey,
  connectOpen,
  onConnectOpenChange,
  connectName,
  onConnectNameChange,
  connectBaseUrl,
  onConnectBaseUrlChange,
  connectDefaultModel,
  onConnectDefaultModelChange,
  connectApiKey,
  onConnectApiKeyChange,
  connectIsDefault,
  onConnectIsDefaultChange,
  connectError,
  connecting,
  onStartConnect,
  onConnectSubmit,
}: ProvidersSectionProps) {
  const [openSelectId, setOpenSelectId] = useState<string | null>(null);

  const defaultProviderId = providers.some((p) => p.id === appSettings?.default_provider_id)
    ? (appSettings?.default_provider_id ?? '')
    : (providers.find((p) => p.is_default)?.id ?? providers[0]?.id ?? '');

  const custom = !preset?.id && preset?.name === 'Custom provider';
  const editing = !!preset?.id;
  const [query, setQuery] = useState('');
  const [confirmKey, setConfirmKey] = useState<string | null>(null);

  return (
    <div className="flex flex-col gap-5">
      <SectionHeading
        title="AI providers"
        description="Choose a service and enter your API key. Keys are encrypted on this device."
      />

      <SettingCard
        className={`overflow-visible p-4 ${openSelectId === 'default' ? 'relative z-30' : 'relative z-10'}`}
      >
        <div className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between sm:gap-4">
          <div className="min-w-0">
            <label htmlFor="settings-default-provider" className="label-micro">
              Default provider
            </label>
            <p className="mt-1 text-micro text-muted-foreground">
              Used for new sessions, /next and Force runs.
            </p>
          </div>
          <div className="w-full shrink-0 sm:w-64">
            <Select
              value={defaultProviderId}
              disabled={providers.length === 0 || providerActionId !== null}
              open={openSelectId === 'default'}
              onOpenChange={(open) => setOpenSelectId(open ? 'default' : null)}
              onValueChange={(value) => {
                if (value) onDefaultProviderChange(value);
              }}
            >
              <SelectTrigger
                aria-label="Default provider"
                className="h-9 rounded-md bg-background text-ui"
              >
                <SelectValue placeholder="No providers yet" />
              </SelectTrigger>
              <SelectContent>
                {providers.map((provider) => (
                  <SelectItem key={provider.id} value={provider.id}>
                    {`${formatProviderName(provider.name)}${provider.has_api_key ? '' : ' (no key)'}`}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        </div>
      </SettingCard>

      {providerError ? (
        <Alert variant="destructive">
          <AlertDescription>{providerError}</AlertDescription>
        </Alert>
      ) : null}
      {providerNotice ? (
        <Alert variant="success">
          <AlertDescription>{providerNotice}</AlertDescription>
        </Alert>
      ) : null}

      <div className="flex flex-col gap-2">
        <SettingGroupLabel>Saved providers ({providers.length})</SettingGroupLabel>
        <div className="flex flex-col gap-2.5">
          {providers.map((provider) => {
            const isBuiltIn = provider.id === 'prov_fireworks' || provider.id === 'prov_climin';
            const displayName = formatProviderName(provider.name);
            const isConfirmingRemove = confirmRemoveProviderId === provider.id;
            const isSelectOpen = openSelectId === `proto-${provider.id}`;

            return (
              <SettingCard
                key={provider.id}
                className={`overflow-visible p-4 ${isSelectOpen ? 'relative z-20' : 'relative z-0'}`}
              >
                <div className="flex flex-col gap-3">
                  <div className="flex flex-wrap items-start justify-between gap-3">
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <p
                          className="truncate text-ui font-semibold text-foreground"
                          title={displayName}
                        >
                          {displayName}
                        </p>
                        {provider.is_default ? (
                          <AnimatedBadge status="info" size="sm">
                            Default
                          </AnimatedBadge>
                        ) : null}
                        <AnimatedBadge
                          status={provider.has_api_key ? 'success' : 'warning'}
                          size="sm"
                        >
                          {provider.has_api_key ? 'key saved' : 'no key'}
                        </AnimatedBadge>
                        {provider.effective_protocol === 'messages' ? (
                          <AnimatedBadge status="neutral" size="sm" showIcon={false}>
                            messages
                          </AnimatedBadge>
                        ) : null}
                      </div>
                      <p
                        className="mt-0.5 truncate font-mono text-code text-muted-foreground"
                        title={provider.base_url}
                      >
                        {displayEndpoint(provider.base_url)}
                      </p>
                    </div>

                    <div className="flex shrink-0 flex-wrap items-center gap-2">
                      <div className="w-28">
                        <Select
                          value={provider.protocol ?? 'auto'}
                          disabled={providerActionId !== null}
                          open={isSelectOpen}
                          onOpenChange={(open) =>
                            setOpenSelectId(open ? `proto-${provider.id}` : null)
                          }
                          onValueChange={(value) =>
                            onProviderProtocolChange(
                              provider.id,
                              value as 'auto' | 'openai' | 'messages',
                            )
                          }
                        >
                          <SelectTrigger
                            aria-label={`${displayName} protocol`}
                            className="h-7 rounded-md bg-background px-2 font-mono text-micro"
                          >
                            <SelectValue />
                          </SelectTrigger>
                          <SelectContent>
                            <SelectItem value="auto">auto</SelectItem>
                            <SelectItem value="openai">openai</SelectItem>
                            <SelectItem value="messages">messages</SelectItem>
                          </SelectContent>
                        </Select>
                      </div>

                      {!provider.is_default ? (
                        <Button
                          type="button"
                          variant="outline"
                          size="xs"
                          disabled={providerActionId !== null}
                          onClick={() => onSetDefaultProvider(provider.id)}
                        >
                          {providerActionId === provider.id && providerActionKind === 'default'
                            ? 'Saving…'
                            : 'Set default'}
                        </Button>
                      ) : null}

                      {!isBuiltIn ? (
                        isConfirmingRemove ? (
                          <>
                            <Button
                              type="button"
                              variant="destructive"
                              size="xs"
                              disabled={providerActionId !== null}
                              onClick={() => onRemoveProvider(provider.id)}
                            >
                              {providerActionId === provider.id && providerActionKind === 'remove'
                                ? 'Removing…'
                                : 'Confirm remove'}
                            </Button>
                            <Button
                              type="button"
                              variant="outline"
                              size="xs"
                              onClick={() => onConfirmRemoveProviderIdChange(null)}
                            >
                              Cancel
                            </Button>
                          </>
                        ) : (
                          <Button
                            type="button"
                            variant="outline"
                            size="xs"
                            data-provider-remove-trigger={provider.id}
                            onClick={() => onConfirmRemoveProviderIdChange(provider.id)}
                            className="border-error-border text-error-text hover:bg-error-bg"
                          >
                            <Trash aria-hidden="true" className="h-3.5 w-3.5" />
                            <span>Remove provider</span>
                          </Button>
                        )
                      ) : null}
                    </div>
                  </div>

                  <div className="flex flex-wrap gap-2">
                    <Button
                      size="xs"
                      variant="outline"
                      onClick={() =>
                        onStartConnect({
                          id: provider.id,
                          name: provider.name,
                          baseUrl: provider.base_url,
                          protocol: provider.protocol ?? 'auto',
                          defaultModel: provider.default_model,
                        })
                      }
                    >
                      {provider.has_api_key ? 'Update' : 'Connect'}
                    </Button>
                    {provider.has_api_key &&
                      (confirmKey === provider.id ? (
                        <>
                          <Button
                            size="xs"
                            variant="destructive"
                            disabled={!!providerActionId}
                            onClick={() => {
                              setConfirmKey(null);
                              onClearKey(provider.id);
                            }}
                          >
                            Confirm remove key
                          </Button>
                          <Button size="xs" variant="ghost" onClick={() => setConfirmKey(null)}>
                            Cancel
                          </Button>
                        </>
                      ) : (
                        <Button
                          size="xs"
                          variant="ghost"
                          onClick={() => setConfirmKey(provider.id)}
                        >
                          Remove key
                        </Button>
                      ))}
                  </div>
                </div>
              </SettingCard>
            );
          })}
        </div>
      </div>

      <div className="flex flex-col gap-2 border-t border-border pt-4">
        <SettingGroupLabel>Add a provider</SettingGroupLabel>
        <Input type="search" aria-label="Find a provider" placeholder="Find a provider…" value={query} onChange={setQuery} />
        <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
          {POPULAR_PROVIDERS.filter((preset) =>
            preset.name === 'Custom provider' || preset.name.toLowerCase().includes(query.trim().toLowerCase())
          ).map((preset) => {
            const existing =
              preset.name === 'Custom provider'
                ? undefined
                : providers.find(
                    (p) =>
                      p.name.toLowerCase() === preset.name.toLowerCase() ||
                      (!!preset.baseUrl && p.base_url.replace(/\/$/, '') === preset.baseUrl),
                  );
            const isConnected = existing?.has_api_key;
            return (
              <SettingCard
                key={preset.name}
                className="flex items-center justify-between gap-3 px-3.5 py-3"
              >
                <div className="min-w-0">
                  <p className="truncate text-ui font-medium text-foreground">{preset.name}</p>
                  <p
                    className="truncate font-mono text-code text-muted-foreground"
                    title={preset.baseUrl}
                  >
                    {preset.baseUrl
                      ? displayEndpoint(preset.baseUrl)
                      : preset.note
                        ? 'Gateway required'
                        : 'Your own endpoint'}
                  </p>
                </div>
                {isConnected ? (
                  <AnimatedBadge status="success" size="sm">
                    Connected
                  </AnimatedBadge>
                ) : (
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() =>
                      onStartConnect(
                        existing
                          ? {
                              ...preset,
                              id: existing.id,
                              name: existing.name,
                              baseUrl: existing.base_url,
                              protocol:
                                existing.protocol === 'messages' ? 'messages' : preset.protocol,
                              defaultModel: existing.default_model,
                            }
                          : preset,
                      )
                    }
                    aria-label={`Connect ${preset.name}`}
                  >
                    <Plus aria-hidden="true" className="h-3.5 w-3.5" />
                    <span>Connect</span>
                  </Button>
                )}
              </SettingCard>
            );
          })}
        </div>
      </div>

      {connectOpen && preset ? (
        <Dialog
          open
          onOpenChange={(open) => {
            if (!connecting && !open) {
              onConnectApiKeyChange('');
              onConnectOpenChange(false);
            }
          }}
        >
          <DialogContent className="z-[60] max-h-[90dvh] overflow-y-auto">
            <DialogTitle>{custom ? 'Custom provider' : preset.name}</DialogTitle>
            <form onSubmit={onConnectSubmit} className="flex flex-col gap-4">
              {preset.note && <p className="text-ui text-muted-foreground">{preset.note}</p>}
              {custom && <Input label="Name" value={connectName} onChange={onConnectNameChange} />}
              {!editing && preset.vertexUrl && (
                <div className="flex gap-2">
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    onClick={() => {
                      onConnectBaseUrlChange(preset.baseUrl);
                      onConnectDefaultModelChange(preset.defaultModel);
                      onConnectApiKeyChange('');
                    }}
                  >
                    AI Studio
                  </Button>
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    onClick={() => {
                      onConnectBaseUrlChange(preset.vertexUrl ?? '');
                      onConnectDefaultModelChange('');
                      onConnectApiKeyChange('');
                    }}
                  >
                    Vertex AI
                  </Button>
                </div>
              )}
              <Input
                label="Base URL"
                value={connectBaseUrl}
                disabled={editing || connecting}
                onChange={onConnectBaseUrlChange}
              />
              <label className="flex flex-col gap-1 text-ui">
                Protocol
                <select
                  value={protocol}
                  disabled={connecting}
                  className="rounded-md border border-border bg-card p-2"
                  onChange={(e) => onProtocolChange(e.target.value as ProviderProtocol)}
                >
                  <option value="openai">OpenAI · Chat Completions</option>
                  <option value="messages">Anthropic · Messages</option>
                  <option value="auto">Auto</option>
                </select>
              </label>
              <Input
                label={editing && providers.find((p) => p.id === preset.id)?.has_api_key ? 'New API key (leave blank to keep)' : 'API key'}
                type="password"
                autoComplete="off"
                value={connectApiKey}
                disabled={connecting}
                onChange={onConnectApiKeyChange}
              />
              <fieldset className="flex flex-wrap items-center gap-2">
                <legend className="mb-2 text-ui">Models to show</legend>
                {(['all', 'free', 'paid'] as const).map((value) => (
                  <Button
                    key={value}
                    type="button"
                    size="sm"
                    aria-pressed={tier === value}
                    variant={tier === value ? 'default' : 'outline'}
                    onClick={() => onTierChange(value)}
                  >
                    {value === 'all' ? 'Both' : value === 'free' ? 'Free' : 'Paid'}
                  </Button>
                ))}
              </fieldset>
              <p className="text-micro text-muted-foreground">
                Both includes unpriced models. Free selects the first free model if your default isn’t free.
              </p>
              <Input
                label="Default model"
                value={connectDefaultModel}
                disabled={connecting}
                onChange={onConnectDefaultModelChange}
              />
              <Checkbox
                checked={connectIsDefault}
                disabled={connecting}
                onCheckedChange={onConnectIsDefaultChange}
                label="Set as default"
              />
              {connectError && (
                <Alert variant="destructive">
                  <AlertDescription>{connectError}</AlertDescription>
                </Alert>
              )}
              <div className="flex justify-end gap-2">
                <Button
                  type="button"
                  variant="outline"
                  disabled={connecting}
                  onClick={() => {
                    onConnectOpenChange(false);
                    onConnectApiKeyChange('');
                  }}
                >
                  Cancel
                </Button>
                <StatefulButton
                  type="submit"
                  state={connecting ? 'loading' : 'idle'}
                  disabled={connecting}
                  loadingText="Saving…"
                >
                  {editing ? 'Save changes' : 'Add provider'}
                </StatefulButton>
              </div>
            </form>
          </DialogContent>
        </Dialog>
      ) : null}
    </div>
  );
}
