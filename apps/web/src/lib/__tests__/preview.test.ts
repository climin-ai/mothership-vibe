import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { buildPreviewFixPrompt, isPreviewErrorLine } from '../preview';

const webRoot = path.resolve(import.meta.dirname, '../..');
const repoRoot = path.resolve(webRoot, '../../..');
const source = (relative: string) => fs.readFileSync(path.join(webRoot, relative), 'utf8');
const repoSource = (relative: string) => fs.readFileSync(path.join(repoRoot, relative), 'utf8');

describe('VB-3 preview helpers', () => {
  it('highlights common error shapes in log lines', () => {
    expect(isPreviewErrorLine('Error: listen EADDRINUSE: address already in use')).toBe(true);
    expect(isPreviewErrorLine('Traceback (most recent call last):')).toBe(true);
    expect(isPreviewErrorLine('ModuleNotFoundError: No module named flask')).toBe(true);
    expect(isPreviewErrorLine('Cannot find module "express"')).toBe(true);
    expect(isPreviewErrorLine('Server listening on http://127.0.0.1:5173')).toBe(false);
    expect(isPreviewErrorLine('Compiled successfully')).toBe(false);
  });

  it('builds a short Fix this error prompt with the last log lines', () => {
    const logs = Array.from({ length: 80 }, (_, index) => `line ${index + 1}`);
    const prompt = buildPreviewFixPrompt(logs);
    expect(prompt).toContain('The app preview failed. Fix this error:');
    expect(prompt).toContain('line 21');
    expect(prompt).toContain('line 80');
    expect(prompt).not.toContain('line 20\n');
    expect(prompt).toContain('Update the code so the app starts and runs cleanly.');
    // Code fences inside logs cannot break the prompt fence.
    expect(buildPreviewFixPrompt(['before ``` after'])).toContain("before ''' after");
  });
});

describe('VB-3 preview UI contracts', () => {
  it('gives a guided one-time enable and sets the per-workspace setting', () => {
    const panel = source('components/inspector/PreviewPanel.tsx');
    for (const snippet of [
      'data-preview-guided',
      'Enable preview',
      'preview_enabled: true',
      'api.workspaces.update',
      'Running commands needs your permission',
      'same sandbox and hidden-secret environment',
      'hidden-secret environment',
      '127.0.0.1',
    ]) {
      expect(panel).toContain(snippet);
    }
  });

  it('offers Run app, Stop, live logs, a sandboxed iframe and Fix this error', () => {
    const panel = source('components/inspector/PreviewPanel.tsx');
    for (const snippet of [
      'api.workspaces.previewStart',
      'api.workspaces.previewStop',
      'data-run-app',
      'Run app',
      'data-stop-preview',
      '>Stop<',
      'data-preview-iframe',
      '<iframe',
      'sandbox={PREVIEW_FRAME_SANDBOX}',
      'allow-scripts',
      'data-preview-logs',
      'Fix this error',
      'setQueuedPrompt(buildPreviewFixPrompt(logs))',
      'data-preview-risk',
      'Medium risk',
      'Dev servers can run arbitrary code from dependencies',
      'session_id: previewSession.id',
      'Command (optional)',
    ]) {
      expect(panel).toContain(snippet);
    }
    expect(panel).not.toContain('allow-top-navigation');
  });

  it('limits Vibe mode to static sites and explains why when no sandbox layer is active', () => {
    const panel = source('components/inspector/PreviewPanel.tsx');
    expect(panel).toContain('data-preview-no-sandbox');
    expect(panel).toContain('only static sites with an index.html can be previewed');
    expect(panel).toContain('shell?.layers');
    expect(panel).toContain("previewSession?.kind === 'vibe'");
    expect(panel).toContain("openSettings(null, 'server')");
  });

  it('registers the Preview inspector tab and opens it from the Vibe stepper', () => {
    const inspector = source('components/inspector/Inspector.tsx');
    expect(inspector).toContain("id: 'preview'");
    expect(inspector).toContain("label: 'Preview'");
    expect(inspector).toContain('<PreviewPanel />');
    expect(inspector).toContain("inspectorTab === 'preview'");

    const store = source('store/workspace-store.tsx');
    expect(store).toContain("'context' | 'preview'");
    expect(store).toContain("current === 'preview'");

    const shell = source('components/canvas/VibeShell.tsx');
    expect(shell).toContain("preview: { label: 'Preview'");
    expect(shell).toContain('onOpenPreview');
    expect(shell).toContain('previewActive');
    const workspace = source('components/canvas/AgentWorkspace.tsx');
    expect(workspace).toContain("openInspector('preview')");
    expect(workspace).toContain("inspectorTab === 'preview'");
  });

  it('exposes preview API methods and shared schemas', () => {
    const api = source('lib/api.ts');
    expect(api).toContain('previewStart: async');
    expect(api).toContain('previewStop: async');
    expect(api).toContain('preview: async');
    expect(api).toContain('/preview/start');
    expect(api).toContain('/preview/stop');
    expect(api).toContain('previewStatusResponseSchema');

    const shared = repoSource('packages/shared/src/preview.schema.ts');
    expect(shared).toContain("PREVIEW_STATUSES = ['starting', 'running', 'stopped', 'failed']");
    expect(shared).toContain('previewStartSchema');
    expect(shared).toContain('previewStopResponseSchema');
    expect(repoSource('packages/shared/src/index.ts')).toContain("preview.schema.js");
  });

  it('allows framing loopback previews in both CSPs', () => {
    const config = repoSource('apps/desktop/src-tauri/tauri.conf.json');
    const matches = config.match(/frame-src http:\/\/127\.0\.0\.1:\*/g) ?? [];
    expect(matches).toHaveLength(2);
    expect(config).toContain('"csp":');
    expect(config).toContain('"devCsp":');
  });
});
