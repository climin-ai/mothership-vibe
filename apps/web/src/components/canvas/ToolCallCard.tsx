import { useState } from 'react';
import { ChevronRight, FileText, GitBranch, Globe, Search, Edit, Terminal, Layers } from '@neaticons/react';
import { cn } from '@/lib/utils';

/**
 * Tool execution card (DESIGN.md §5.3, §6.2).
 *
 * Read / Search / List stay as quiet inline rows with a royal icon; Shell and
 * Edit File get collapsible cards. Running shows a royal RUNNING badge, a
 * failure shows a crimson EXIT badge, and a sandbox refusal shows BLOCKED.
 */
export type ToolState = 'input-streaming' | 'input-available' | 'output-available' | 'output-error';

interface ToolResultShape {
  ok?: boolean;
  output?: string;
  truncated?: boolean;
  exitCode?: number;
  blocked?: string;
}

const TOOL_META: Record<string, { label: string; icon: typeof FileText; tone: 'royal' | 'amber' }> =
  {
    list_files: { label: 'List Files', icon: Layers, tone: 'royal' },
    read_file: { label: 'Read File', icon: FileText, tone: 'royal' },
    search_code: { label: 'Search Code', icon: Search, tone: 'royal' },
    git_diff: { label: 'Git Diff', icon: GitBranch, tone: 'royal' },
    write_file: { label: 'Edit File', icon: Edit, tone: 'amber' },
    run_command: { label: 'Command', icon: Terminal, tone: 'royal' },
    web_fetch: { label: 'Web Fetch', icon: Globe, tone: 'royal' },
  };

function isToolResult(value: unknown): value is ToolResultShape {
  return typeof value === 'object' && value !== null;
}

/** Short, safe summary of what the call targeted. */
function describeTarget(name: string, input: unknown): string {
  if (typeof input !== 'object' || input === null) return '';
  const record = input as Record<string, unknown>;

  if (name === 'run_command' && typeof record.command === 'string') return record.command;
  if (name === 'web_fetch' && typeof record.url === 'string') return record.url;
  if (typeof record.path === 'string') return record.path;
  if (typeof record.query === 'string') return `"${record.query}"`;
  if (typeof record.staged === 'boolean') return record.staged ? 'staged' : 'unstaged';
  return '';
}

export function ToolCallCard({
  name,
  state,
  input,
  output,
}: {
  name: string;
  state: ToolState;
  input?: unknown;
  output?: unknown;
}) {
  const [expanded, setExpanded] = useState(false);
  const meta = TOOL_META[name] ?? { label: name, icon: Terminal, tone: 'royal' as const };
  const Icon = meta.icon;

  const running = state === 'input-streaming' || state === 'input-available';
  const failed = state === 'output-error';
  const result = isToolResult(output) ? output : null;
  const blocked = Boolean(result?.blocked);
  const exitCode = typeof result?.exitCode === 'number' ? result.exitCode : null;
  const body = typeof result?.output === 'string' ? result.output : '';

  const target = describeTarget(name, input);

  // G6: quiet flat inline row for read-only tools; the icon carries the royal
  // accent while the verb and target stay neutral and scannable.
  const isPill =
    name === 'read_file' || name === 'search_code' || name === 'list_files' || name === 'web_fetch';

  if (isPill && !failed && !blocked) {
    return (
      <div className="flex min-w-0 items-center gap-2 py-0.5">
        <span className="inline-flex shrink-0 items-center gap-1.5 font-mono text-code text-muted-foreground">
          <Icon aria-hidden="true" className="h-3 w-3 text-primary-text" />
          {meta.label}
        </span>
        {target ? (
          <span className="min-w-0 flex-1 truncate font-mono text-code text-foreground" title={target}>
            {target}
          </span>
        ) : (
          <span className="flex-1" />
        )}
        {running ? (
          <span className="flex shrink-0 items-center gap-1 font-mono text-micro text-primary-text">
            <span className="h-1.5 w-1.5 animate-pulse-dot rounded-full bg-primary-text" />
            RUNNING
          </span>
        ) : null}
        {result?.truncated ? (
          <span className="shrink-0 font-mono text-micro text-warning-text">TRUNCATED</span>
        ) : null}
      </div>
    );
  }

  return (
    <details
      open={expanded}
      onToggle={(event) => setExpanded((event.currentTarget as HTMLDetailsElement).open)}
      className={cn(
        'group overflow-hidden rounded-lg border bg-card',
        failed || blocked ? 'border-error-border' : 'border-border',
      )}
    >
      <summary className="flex cursor-pointer list-none items-center gap-2 px-3 py-2 hover:bg-muted">
        <ChevronRight
          aria-hidden="true"
          className="h-3 w-3 shrink-0 text-text-muted transition-transform duration-150 group-open:rotate-90"
        />
        <span
          className={cn(
            'inline-flex items-center gap-1.5 rounded border px-1.5 py-0.5 font-mono text-code',
            meta.tone === 'amber'
              ? 'border-warning-border bg-warning-bg text-warning-text'
              : 'border-primary-border bg-primary-surface text-primary-text',
          )}
        >
          <Icon aria-hidden="true" className="h-3 w-3" />
          {meta.label}
        </span>

        {target ? (
          <span className="min-w-0 flex-1 truncate font-mono text-code text-muted-foreground">
            {target}
          </span>
        ) : (
          <span className="flex-1" />
        )}

        {running ? (
          <span className="flex shrink-0 items-center gap-1 rounded border border-primary-border bg-primary-surface px-1.5 py-0.5 font-mono text-micro text-primary-text">
            <span className="h-1.5 w-1.5 animate-pulse-dot rounded-full bg-primary-text" />
            RUNNING
          </span>
        ) : blocked ? (
          <span className="shrink-0 rounded border border-error-border bg-error-bg px-1.5 py-0.5 font-mono text-micro text-error-text">
            BLOCKED
          </span>
        ) : failed || (exitCode !== null && exitCode !== 0) ? (
          <span className="shrink-0 rounded border border-error-border bg-error-bg px-1.5 py-0.5 font-mono text-micro text-error-text">
            {exitCode !== null ? `EXIT ${exitCode}` : 'ERROR'}
          </span>
        ) : (
          <span className="shrink-0 rounded border border-success-border bg-success-bg px-1.5 py-0.5 font-mono text-micro text-success-text">
            {exitCode === 0 ? 'EXIT 0' : 'DONE'}
          </span>
        )}
      </summary>

      <pre className="max-h-80 overflow-auto border-t border-border bg-background px-3 py-2 font-mono text-code text-foreground">
        {body.length > 0 ? body : '(no output)'}
        {result?.truncated ? '\n[truncated]' : ''}
      </pre>
    </details>
  );
}
