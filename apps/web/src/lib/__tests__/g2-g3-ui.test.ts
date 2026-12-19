import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

describe('G2 provider modal contracts', () => {
  it('shows a Vision badge only for vision-enabled catalog models', () => {
    const modal = source('components/modals/ModelProviderModal.tsx');
    expect(modal).toContain('model.supports_vision === true');
    expect(modal).toMatch(/>\s*Images\s*</);
  });

  it('has a collapsible + Add Provider form backed by api.providers.create', () => {
    const modal = source('components/modals/ModelProviderModal.tsx');
    expect(modal).toContain('+ Add Provider');
    expect(modal).toContain('aria-expanded={addOpen}');
    expect(modal).toContain('api.providers.create(built.input)');
    expect(modal).toContain('buildProviderCreateInput');
    expect(modal).toContain('addingProvider');
    expect(modal).toContain('role="alert"');
    expect(modal).toContain('type="password"');
    expect(modal).toContain('autoComplete="off"');
    expect(modal).toContain('Set as default');
    expect(modal).toContain('await refreshProviders()');
    expect(modal).toContain('selectModel(created.id, created.default_model)');
    expect(modal).toContain('border-input-border bg-background');
    expect(modal).toContain('focus-visible:outline-2');
  });
});

describe('G2 composer menu contracts', () => {
  it('wires @file fetching/caching, keyboard navigation and slash actions', () => {
    const composer = source('components/composer/FloatingComposer.tsx');
    expect(composer).toContain('api.workspaces');
    expect(composer).toContain('max_depth: 4');
    expect(composer).toContain('fileCacheRef');
    expect(composer).toContain('findFileMention');
    expect(composer).toContain('filterFileMentions');
    expect(composer).toContain('selectFileMention');
    expect(composer).toContain('findSlashQuery');
    expect(composer).toContain('filterSlashCommands');
    expect(composer).toContain("event.key === 'ArrowDown'");
    expect(composer).toContain("event.key === 'ArrowUp'");
    expect(composer).toContain("event.key === 'Tab'");
    expect(composer).toContain("event.key === 'Escape'");
    expect(composer).toContain('role="listbox"');
    expect(composer).toContain('bg-popover');
    expect(composer).toContain('border-border');
    expect(composer).toContain('onOpenFilesDrawer');
    expect(composer).toContain('onNewSession');
    expect(composer).toContain('onCompact');
    expect(composer).toContain('onModeChange');
    expect(composer).toContain('runCommandEnabled');
    expect(composer).toContain('shellStateFromCapability');
    expect(composer).toContain('shellDisabledSubmissionError');
    expect(composer).toContain('shellSubmissionError');
  });

  it('wires workspace id, runCommandEnabled and compact actions from AgentWorkspace', () => {
    const workspace = source('components/canvas/AgentWorkspace.tsx');
    expect(workspace).toContain('workspaceId={activeWorkspace?.id ?? null}');
    expect(workspace).toContain('runCommandEnabled={system ? system.run_command_enabled : null}');
    expect(workspace).toContain("onOpenFilesDrawer={() => setDrawer('files')}");
    expect(workspace).toContain('compactSession(activeSession.id)');
    expect(workspace).toContain('toast.error');
  });
});

describe('G3 compact frontend contracts', () => {
  it('exposes api.sessions.compact, session-store compactSession and ContextDrawer action', () => {
    const api = source('lib/api.ts');
    expect(api).toContain('/sessions/${encodeURIComponent(id)}/compact');
    expect(api).toContain('{ session: SessionDto }');

    const store = source('store/session-store.tsx');
    expect(store).toContain('compactSession: (sessionId?: string | null) => Promise<SessionDto>');
    expect(store).toContain('api.sessions.compact(targetId)');
    expect(store).toContain('overviewModeRef.current = false;');
    expect(store).toContain('await refreshSessions();');
    const compactBlock = store.slice(
      store.indexOf('const compactSession'),
      store.indexOf('const renameSession'),
    );
    expect(compactBlock).not.toContain('catch');

    const drawer = source('components/drawers/ContextDrawer.tsx');
    expect(drawer).toContain('Summarize');
    expect(drawer).toContain('Summarizing…');
    expect(drawer).toContain('compactSession(activeSession.id)');
    expect(drawer).toContain('toast.error');
    expect(drawer).toContain('Export JSON');
    expect(drawer).toContain('CircleNotch');
  });
});

describe('G2 prompt @file rule', () => {
  it('instructs the agent to read an exact @path mention', () => {
    const prompts = fs.readFileSync(
      path.resolve(srcRoot, '../../server/src/agent/prompts.ts'),
      'utf8',
    );
    expect(prompts).toContain(
      'When the user mentions @path/to/file, read that exact path with read_file',
    );
  });
});
