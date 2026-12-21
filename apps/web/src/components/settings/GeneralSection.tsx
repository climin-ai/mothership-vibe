import { useState } from 'react';
import {
  REASONING_EFFORTS,
  REASONING_EFFORT_LABELS,
  SESSION_MODE_LABELS,
  type ReasoningEffort,
} from '@mothership/shared';
import { Button } from '@/components/ui/button';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/motion/select';
import { SectionHeading } from '@/components/settings/SectionHeading';
import {
  SettingCard,
  SettingGroupLabel,
  SettingRow,
  SettingSwitchRow,
} from '@/components/settings/SettingsPrimitives';
import { DEFAULT_SIDEBAR_WIDTH, setPreferences, usePreferences } from '@/lib/preferences';

export function GeneralSection() {
  const preferences = usePreferences();
  const [openSelect, setOpenSelect] = useState<'mode' | 'effort' | null>(null);

  return (
    <div className="flex flex-col gap-5">
      <SectionHeading
        title="General"
        description="Configure your workspace layout, startup behavior, and agent defaults. Changes apply right away."
      />

      <div className="flex flex-col gap-2">
        <SettingGroupLabel>Workspace</SettingGroupLabel>
        <SettingCard className="divide-y divide-border">
          <SettingRow
            title="Sidebar width"
            description={`Currently ${preferences.sidebarWidth}px wide.`}
            control={
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={preferences.sidebarWidth === DEFAULT_SIDEBAR_WIDTH}
                onClick={() => setPreferences({ sidebarWidth: DEFAULT_SIDEBAR_WIDTH })}
              >
                Reset to {DEFAULT_SIDEBAR_WIDTH}px
              </Button>
            }
          />
          <SettingSwitchRow
            label="Wrap code blocks"
            description="Soft-wrap long lines inside code blocks and diffs instead of scrolling horizontally."
            checked={preferences.wrapCodeBlocks}
            onChange={(checked) => setPreferences({ wrapCodeBlocks: checked })}
          />
          <SettingSwitchRow
            label="Collapse long replies"
            description="Fold lengthy assistant responses behind a Show full message toggle."
            checked={preferences.collapseLongMessages}
            onChange={(checked) => setPreferences({ collapseLongMessages: checked })}
          />
          <SettingSwitchRow
            label="Expand changed files automatically"
            description="Open the diff preview automatically whenever files change."
            checked={preferences.expandDiffViewer}
            onChange={(checked) => setPreferences({ expandDiffViewer: checked })}
          />
        </SettingCard>
      </div>

      <div className="flex flex-col gap-2">
        <SettingGroupLabel>Startup &amp; Notifications</SettingGroupLabel>
        <SettingCard className="divide-y divide-border">
          <SettingSwitchRow
            label="Open Cockpit on launch"
            description="Start on the Cockpit dashboard so you can pick Chat, Code, or Vibe in two clicks."
            checked={preferences.openCockpitOnLaunch}
            onChange={(checked) => setPreferences({ openCockpitOnLaunch: checked })}
          />
          <SettingSwitchRow
            label="Show welcome tour on startup"
            description="Display the guided five-step walkthrough the next time the app starts."
            checked={preferences.showWelcomeTour}
            onChange={(checked) => setPreferences({ showWelcomeTour: checked })}
          />
          <SettingSwitchRow
            label="Desktop notifications"
            description="Send a native notification when a long-running turn finishes or fails."
            checked={preferences.notifications}
            onChange={(checked) => setPreferences({ notifications: checked })}
          />
        </SettingCard>
      </div>

      <div className="flex flex-col gap-2">
        <SettingGroupLabel>Agent Defaults</SettingGroupLabel>
        <SettingCard className="divide-y divide-border overflow-visible">
          <div
            className={`flex flex-wrap items-center justify-between gap-3 px-4 py-3 ${
              openSelect === 'mode' ? 'relative z-20' : 'relative z-10'
            }`}
          >
            <div className="min-w-0 flex-1">
              <p className="text-ui font-medium text-foreground">Default message mode</p>
              <p className="mt-0.5 text-micro text-muted-foreground">
                Starting mode for new Code Mode sessions.
              </p>
            </div>
            <div className="w-44 shrink-0">
              <Select
                value={preferences.defaultComposerMode}
                open={openSelect === 'mode'}
                onOpenChange={(open) => setOpenSelect(open ? 'mode' : null)}
                onValueChange={(value) =>
                  setPreferences({ defaultComposerMode: value as 'build' | 'plan' | 'ask' })
                }
              >
                <SelectTrigger className="h-8 rounded-md bg-background text-ui">
                  <SelectValue placeholder="Choose mode" />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="build">{SESSION_MODE_LABELS.build}</SelectItem>
                  <SelectItem value="plan">{SESSION_MODE_LABELS.plan}</SelectItem>
                  <SelectItem value="ask">{SESSION_MODE_LABELS.ask}</SelectItem>
                </SelectContent>
              </Select>
            </div>
          </div>

          <div
            className={`flex flex-wrap items-center justify-between gap-3 px-4 py-3 ${
              openSelect === 'effort' ? 'relative z-20' : 'relative z-0'
            }`}
          >
            <div className="min-w-0 flex-1">
              <p className="text-ui font-medium text-foreground">Default reasoning level</p>
              <p className="mt-0.5 text-micro text-muted-foreground">
                Preferred reasoning budget when a model supports adjustable effort.
              </p>
            </div>
            <div className="w-44 shrink-0">
              <Select
                value={preferences.defaultReasoningEffort}
                open={openSelect === 'effort'}
                onOpenChange={(open) => setOpenSelect(open ? 'effort' : null)}
                onValueChange={(value) =>
                  setPreferences({ defaultReasoningEffort: value as ReasoningEffort })
                }
              >
                <SelectTrigger className="h-8 rounded-md bg-background text-ui">
                  <SelectValue placeholder="Choose effort" />
                </SelectTrigger>
                <SelectContent>
                  {REASONING_EFFORTS.map((effort) => (
                    <SelectItem key={effort} value={effort}>
                      {REASONING_EFFORT_LABELS[effort]}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          </div>
        </SettingCard>
      </div>
    </div>
  );
}
