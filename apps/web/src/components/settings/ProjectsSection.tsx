import { useState } from 'react';
import { Folder, Plus, Search, Trash } from '@neaticons/react';
import type { WorkspaceDto } from '@mothership/shared';
import { Button } from '@/components/ui/button';
import { AnimatedBadge } from '@/components/motion/animated-badge';
import { Input } from '@/components/motion/input';
import { SectionHeading } from '@/components/settings/SectionHeading';
import { SettingCard } from '@/components/settings/SettingsPrimitives';
import { formatRelativeTime } from '@/lib/utils';

const PAGE_SIZE = 50;

export function ProjectsSection({
  workspaces,
  onOpenFolder,
  onRemove,
}: {
  workspaces: WorkspaceDto[];
  onOpenFolder: () => void;
  onRemove: (workspace: WorkspaceDto) => void;
}) {
  const [query, setQuery] = useState('');

  const [visible, setVisible] = useState(PAGE_SIZE);
  const needle = query.trim().toLowerCase();
  const filtered = workspaces.filter((workspace) => {
    if (needle.length === 0) return true;
    return (
      workspace.name.toLowerCase().includes(needle) ||
      workspace.slug.toLowerCase().includes(needle) ||
      workspace.local_path.toLowerCase().includes(needle) ||
      (workspace.remote_url ?? '').toLowerCase().includes(needle)
    );
  });

  return (
    <div className="flex flex-col gap-5">
      <SectionHeading
        title="Projects"
        description="Local folders you have opened in Mothership Vibe."
      />

      <div className="flex flex-wrap items-center gap-2">
        <div className="min-w-0 flex-1 basis-48">
          <Input
            type="search"
            value={query}
            onChange={(next) => {
              setQuery(next);
              setVisible(PAGE_SIZE);
            }}
            placeholder="Search projects…"
            aria-label="Search projects"
            leftIcon={<Search aria-hidden="true" className="h-3.5 w-3.5" />}
          />
        </div>
        <Button type="button" size="sm" onClick={onOpenFolder}>
          <Plus aria-hidden="true" className="h-3.5 w-3.5" />
          <span>Open Folder</span>
        </Button>
      </div>

      {filtered.length === 0 ? (
        <SettingCard className="p-6 text-center">
          <p className="text-ui text-muted-foreground">
            {workspaces.length === 0
              ? 'No folders opened yet. Open a local folder to start coding.'
              : 'No projects match that search.'}
          </p>
        </SettingCard>
      ) : (
        <SettingCard className="divide-y divide-border">
          {filtered.slice(0, visible).map((workspace) => (
            <div
              key={workspace.id}
              className="flex flex-wrap items-center justify-between gap-3 px-4 py-3"
            >
              <div className="flex min-w-0 flex-1 basis-44 items-start gap-3">
                <span
                  aria-hidden="true"
                  className="inline-flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border border-primary-border bg-primary-surface text-primary-text"
                >
                  <Folder className="h-4 w-4" />
                </span>
                <div className="min-w-0">
                  <div className="flex flex-wrap items-center gap-2">
                    <p
                      dir="auto"
                      title={workspace.name}
                      className="min-w-0 text-ui font-medium text-foreground [overflow-wrap:anywhere]"
                    >
                      {workspace.name}
                    </p>
                    {workspace.has_plan_md ? (
                      <AnimatedBadge
                        status="info"
                        size="sm"
                        showIcon={false}
                        title="This folder has a PLAN.md roadmap for /next slices."
                      >
                        PLAN.md
                      </AnimatedBadge>
                    ) : null}
                  </div>
                  <p
                    className="mt-1 font-mono text-code text-muted-foreground [overflow-wrap:anywhere]"
                    title={workspace.local_path}
                  >
                    <bdi dir="ltr">{workspace.local_path}</bdi>
                    {workspace.updated_at ? ` · ${formatRelativeTime(workspace.updated_at)}` : ''}
                  </p>
                </div>
              </div>
              <Button
                type="button"
                variant="outline"
                size="sm"
                aria-label={`Remove ${workspace.name}`}
                onClick={() => onRemove(workspace)}
                className="text-muted-foreground hover:border-error-border hover:bg-error-bg hover:text-error-text"
              >
                <Trash aria-hidden="true" className="h-3.5 w-3.5" />
                <span>Remove</span>
              </Button>
            </div>
          ))}
          {filtered.length > visible && (
            <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-3">
              <span role="status" className="text-micro text-muted-foreground tabular-nums">
                {visible.toLocaleString()} of {filtered.length.toLocaleString()}
              </span>
              <Button
                size="sm"
                variant="outline"
                onClick={() => setVisible((count) => count + PAGE_SIZE)}
              >
                Show more projects
              </Button>
            </div>
          )}
        </SettingCard>
      )}

      <p className="text-micro text-muted-foreground">
        Removing a project from this list keeps its files on disk.
      </p>
    </div>
  );
}
