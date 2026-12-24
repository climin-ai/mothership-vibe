import type { ModelRoles, ProviderDto, ProviderModelOption } from '@mothership/shared';
import type { AppSettings } from '@/lib/api';
import { ApiClientError, api } from '@/lib/api';
import { notifySettingsChanged } from '@/lib/settings-sync';
import { SectionHeading } from '@/components/settings/SectionHeading';
import { SettingCard } from '@/components/settings/SettingsPrimitives';
import { ModelRolesConfig } from '@/components/roles/ModelRolesConfig';

export interface ModelRolesSectionProps {
  providers: ProviderDto[];
  modelsByProvider: Record<string, ProviderModelOption[]>;
  appSettings: AppSettings | null;
  loadError?: string | null;
  onSaved: (settings: AppSettings) => void;
}

export function ModelRolesSection({
  providers,
  modelsByProvider,
  appSettings,
  loadError = null,
  onSaved,
}: ModelRolesSectionProps) {
  async function saveDefaultRoles(roles: ModelRoles | null): Promise<void> {
    try {
      const next = await api.settings.update({ model_roles_default: roles });
      onSaved(next);
      notifySettingsChanged(next);
    } catch (caught) {
      throw new Error(
        caught instanceof ApiClientError
          ? caught.message
          : 'Could not save the default model roles.',
      );
    }
  }

  return (
    <div className="flex flex-col gap-5">
      <SectionHeading
        title="Model roles"
        description="Defaults for new Code sessions. Roles are opt-in and never change permissions, tools or approvals. The single-model path stays the default."
      />
      {loadError ? (
        <p role="alert" className="rounded-md border border-error-border bg-error-bg px-3 py-2 text-ui text-error-text">
          {loadError}
        </p>
      ) : null}
      <SettingCard className="overflow-visible p-4">
        {appSettings ? (
          <ModelRolesConfig
            key="settings-default-roles"
            mode="settings"
            providers={providers}
            modelsByProvider={modelsByProvider}
            roles={appSettings.model_roles_default ?? null}
            onSave={saveDefaultRoles}
          />
        ) : (
          <p className="text-ui text-muted-foreground">Loading model role defaults…</p>
        )}
      </SettingCard>
    </div>
  );
}
