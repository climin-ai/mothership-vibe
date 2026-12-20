import { useState } from 'react';
import { Button } from '@/components/ui/button';
import { Card, CardContent } from '@/components/ui/card';
import { timelineWidthClass, usePreferences } from '@/lib/preferences';
import { cn } from '@/lib/utils';
import { useSessionStore } from '@/store/session-store';
import { useWorkspaceStore } from '@/store/workspace-store';

const CHAT_WELCOME_STARTS = [
  {
    label: 'Draft a PLAN.md',
    prompt: 'Draft a short PLAN.md with a checklist of clear tasks for a new project.',
  },
  {
    label: 'Draft an AGENTS.md',
    prompt: 'Draft a short AGENTS.md with project rules, limits, and how to check the work.',
  },
  {
    label: 'Compare reasoning',
    prompt: 'Compare how you would think through a tricky engineering trade-off step by step.',
  },
];

/** G9 — unlocked repo-free Chat Mode landing state. */
export function ChatModeWelcome() {
  const { selectedProvider, createChatSession } = useSessionStore();
  const { openInspector } = useWorkspaceStore();
  const preferences = usePreferences();
  const timelineMaxWidth = timelineWidthClass(preferences.timelineWidth);
  const [creating, setCreating] = useState(false);

  async function startChat(prompt?: string): Promise<void> {
    if (creating || !selectedProvider) return;
    setCreating(true);
    await createChatSession(prompt);
    setCreating(false);
  }

  return (
    <div className="min-h-0 flex-1 overflow-y-auto">
      <div className={cn('mx-auto w-full min-w-0 px-6 py-10 sm:px-8', timelineMaxWidth)}>
        <Card>
          <CardContent className="flex flex-col gap-3 p-6">
            <div className="flex flex-col gap-1.5">
              <h1 className="text-display text-foreground">Chat mode</h1>
              <p className="max-w-xl text-body text-muted-foreground">
                Chat with the selected model without opening a folder. Test speed and reasoning,
                draft Markdown files, or send a reply to the Document panel.
              </p>
              {!selectedProvider ? (
                <p role="alert" className="text-ui text-error-text">
                  Add an AI provider in Settings or Setup Provider before starting a chat.
                </p>
              ) : null}
            </div>

            <div className="mt-1 flex flex-wrap items-center gap-2">
              <Button
                type="button"
                size="sm"
                disabled={creating || !selectedProvider}
                onClick={() => void startChat()}
              >
                {creating ? 'Starting…' : 'Start new chat'}
              </Button>
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => openInspector('document')}
              >
                Open document canvas
              </Button>
            </div>

            <div className="mt-2 flex flex-col gap-2 border-t border-border pt-3">
              <p className="label-micro text-muted-foreground">Quick starts</p>
              <div className="flex flex-wrap gap-2">
                {CHAT_WELCOME_STARTS.map((item) => (
                  <Button
                    key={item.label}
                    type="button"
                    variant="outline"
                    size="sm"
                    disabled={creating || !selectedProvider}
                    onClick={() => void startChat(item.prompt)}
                  >
                    {item.label}
                  </Button>
                ))}
              </div>
            </div>
          </CardContent>
        </Card>
      </div>
    </div>
  );
}
