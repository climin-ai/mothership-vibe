import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { expect, it } from 'vitest';
import { ProjectsSection } from '@/components/settings/ProjectsSection';
import { cn } from '@/lib/utils';
import { Button } from '@/components/ui/button';
import { ModeCard } from '@/components/cockpit/ModeCard';
import { ShortcutCard } from '@/components/cockpit/ShortcutCard';

const title = 'ReconcileInternationalWarehouseInventoryDiscrepanciesForNovember2026';
const mode = {
  id: 'code' as const,
  title: 'Code',
  promise: 'Review a change',
  bestFor: 'Developers',
  shortcutKey: '2' as const,
  icon: null,
  onStart: () => {},
  onContinue: () => {},
};

it('keeps long resume titles accessible while the layout truncates them', () => {
  const html = renderToStaticMarkup(createElement(ModeCard, { ...mode, continueLabel: title }));
  expect(html).toContain('title="' + title + '"');
  expect(html).toContain('Continue: ' + title);
  expect(html).toContain('truncate');
  expect(renderToStaticMarkup(createElement(ModeCard, mode))).not.toContain('Continue:');
});

it('retains multilingual shortcut details and distinguishes missing usage from zero', () => {
  for (const value of ['—', '0', '1,284']) {
    const html = renderToStaticMarkup(
      createElement(ShortcutCard, {
        id: 'usage',
        label: 'Usage',
        value,
        status: '日本語 · العربية',
        ariaLabel: 'Open usage',
        icon: null,
        onClick: () => {},
      }),
    );
    expect(html).toContain('title="日本語 · العربية"');
    expect(html).toContain('>' + value + '<');
  }
});

it('retains each type size alongside a foreground color, in either order', () => {
  for (const size of ['display', 'title', 'body', 'ui', 'micro', 'code']) {
    const token = 'text-' + size;
    expect(cn(token, 'text-muted-foreground')).toBe(token + ' text-muted-foreground');
    expect(cn('text-foreground', token)).toBe('text-foreground ' + token);
  }
  expect(cn('text-ui text-muted-foreground', 'text-micro text-error-text')).toBe(
    'text-micro text-error-text',
  );
});

it('renders a compact action with both type and color and no hover shadow', () => {
  const html = renderToStaticMarkup(
    createElement(Button, { size: 'sm', variant: 'outline' }, 'Connect'),
  );
  expect(html).toContain('text-ui');
  expect(html).toContain('text-foreground');
  expect(html).toContain('h-8');
  expect(html).toContain('hover:bg-muted');
  expect(html).not.toContain('hover:shadow');
});

it('keeps project names available and limits the initial list to 50 actions', () => {
  const items = Array.from({ length: 1000 }, (_, index) => ({
    id: 'ws_' + index,
    name: index === 0 ? title : 'Project ' + index,
    slug: 'project-' + index,
    local_path: '/home/dev/projects/project-' + index,
    default_branch: 'main',
    remote_url: null,
    is_git_repo: true,
    has_pat: false,
    has_plan_md: false,
    plan_completed_count: 0,
    plan_remaining_count: 0,
    plan_total_count: 0,
    preview_enabled: false,
    default_permission_mode: 'folder_jail' as const,
    created_at: '2026-12-20T12:00:00Z',
    updated_at: '2026-12-20T12:00:00Z',
  }));
  const render = (count: number) =>
    renderToStaticMarkup(
      createElement(ProjectsSection, {
        workspaces: items.slice(0, count),
        onOpenFolder: () => {},
        onRemove: () => {},
      }),
    );
  expect(render(0)).toContain('No folders opened yet');
  expect(render(1)).toContain('title="/home/dev/projects/project-0"');
  expect(render(1)).toContain('aria-label="Remove ' + title + '"');
  expect(render(50)).not.toContain('Show more projects');
  const large = render(1000);
  expect(large.match(/aria-label="Remove /g)).toHaveLength(50);
  expect(large).toContain('Show more projects');
});
