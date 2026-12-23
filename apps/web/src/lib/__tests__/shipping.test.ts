import fs from 'node:fs';
import path from 'node:path';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import type { ShipReview } from '@mothership/shared';
import { ShipChecklist } from '@/components/canvas/ShipChecklist';

const webRoot = path.resolve(import.meta.dirname, '../..');
const repoRoot = path.resolve(webRoot, '../../..');
const source = (relative: string) => fs.readFileSync(path.join(webRoot, relative), 'utf8');
const repoSource = (relative: string) => fs.readFileSync(path.join(repoRoot, relative), 'utf8');

const cleanReview: ShipReview = {
  workspace_id: 'ws_1',
  snapshot_id: 'snap_1',
  blocked: false,
  findings: [],
  dependencies: [],
};

describe('VB-7 easy shipping UI', () => {
  it('offers Connect GitHub and Export as zip when no token is stored', () => {
    const html = renderToStaticMarkup(
      createElement(ShipChecklist, {
        workspaceId: 'ws_1',
        workspaceName: 'demo',
        hasGitHubToken: false,
        initialReview: cleanReview,
        onCommit: () => {},
      }),
    );
    expect(html).toContain('data-github-connect-prompt');
    expect(html).toContain('data-connect-github');
    expect(html).toContain('Connect GitHub');
    expect(html).toContain('data-ship-commit');
    expect(html).toContain('<span>Save and share</span>');
    expect(html).toContain('data-export-zip');
    expect(html).toContain('Export as zip');
    const commitTag = html.match(/<button[^>]*data-ship-commit[^>]*>/)?.[0] ?? '';
    expect(commitTag).not.toMatch(/\sdisabled(?:="")?[\s>]/);
    expect(commitTag).toContain('Connect GitHub to save and share');
  });

  it('wires the Connect GitHub dialog to the device flow, browser open and PAT fallback', () => {
    const dialog = source('components/modals/ConnectGitHubDialog.tsx');
    for (const snippet of [
      'api.workspaces.githubDeviceStart',
      'api.workspaces.githubDevicePoll',
      'openExternal(start.verification_uri)',
      'data-device-code',
      'device.user_code',
      'data-open-github',
      'Open GitHub',
      'data-use-pat',
      'Use a personal access token instead',
      'data-github-pat-input',
      'data-save-github-pat',
      "api.workspaces.update(workspaceId, { github_pat: token })",
      "setPatValue('')",
      'The token is stored encrypted on this computer and never shown again.',
      "status === 'authorized'",
      "status === 'expired'",
    ]) {
      expect(dialog).toContain(snippet);
    }
    expect(dialog).not.toContain('localStorage');
    expect(dialog).not.toContain('console.log');
    expect(dialog).not.toContain('device.device_code');
  });

  it('wires Save and share, Connect GitHub and zip export into the Vibe ship checklist', () => {
    const checklist = source('components/canvas/ShipChecklist.tsx');
    for (const snippet of [
      'ConnectGitHubDialog',
      'hasGitHubToken === false',
      'data-connect-github',
      'data-export-zip',
      'api.workspaces.exportZip(workspaceId)',
      'downloadBlobFile(file.filename, file.blob)',
      'Save and share',
      'Export as zip',
      'onGitHubConnected',
    ]) {
      expect(checklist).toContain(snippet);
    }
    const workspace = source('components/canvas/AgentWorkspace.tsx');
    for (const snippet of [
      'workspaceName={activeWorkspace.name}',
      'hasGitHubToken={activeWorkspace.has_pat}',
      'onGitHubConnected={() => {',
      'void refreshWorkspaces();',
      'session_id: activeSession.id',
      'Saved and shared',
    ]) {
      expect(workspace).toContain(snippet);
    }
    expect(workspace).not.toContain('Apply changes from');
  });

  it('exposes the GitHub device and zip API methods and shared contracts', () => {
    const api = source('lib/api.ts');
    for (const snippet of [
      'githubDeviceStart: async',
      'githubDevicePoll: async',
      '/github/device',
      '/github/device/poll',
      'exportZip: async',
      '/export/zip',
      'requestBlob',
      'WorkspaceExportFile',
      'githubDeviceStartSchema',
      'githubDevicePollSchema',
    ]) {
      expect(api).toContain(snippet);
    }
    const shared = repoSource('packages/shared/src/shipping.schema.ts');
    expect(shared).toContain('githubDeviceStartSchema');
    expect(shared).toContain('githubDevicePollSchema');
    expect(shared).toContain("['pending', 'authorized', 'expired']");
    expect(repoSource('packages/shared/src/index.ts')).toContain('shipping.schema.js');
  });

  it('opens the verification page through the Rust shell with a validated URL', () => {
    const desktop = source('lib/desktop.ts');
    expect(desktop).toContain('export async function openExternal');
    expect(desktop).toContain("invoke<void>('open_external'");
    const main = repoSource('apps/desktop/src-tauri/src/main.rs');
    for (const snippet of [
      'fn validate_external_url',
      'fn open_external',
      'https://',
      'http://',
      'xdg-open',
      'open_external,',
      'Stdio::null()',
    ]) {
      expect(main).toContain(snippet);
    }
    expect(main).not.toContain('sh -c');
  });

  it('keeps the shipping decisions and token storage in Go', () => {
    const login = repoSource('apps/server-go/internal/services/github_login.go');
    for (const snippet of [
      'func (s *GitHubLoginService) StartDevice',
      'func (s *GitHubLoginService) PollDevice',
      'DefaultGitHubDeviceCodeURL',
      'DefaultGitHubAccessTokenURL',
      's.workspaces.Update(ctx, workspaceID, UpdateWorkspaceInput{GithubPAT: &token})',
      'GitHubDevicePoll{Status: "authorized"}',
      'GitHubDevicePoll{Status: "pending"}',
      'GitHubDevicePoll{Status: "expired"}',
    ]) {
      expect(login).toContain(snippet);
    }
    // The access token must never be returned or logged.
    expect(login).not.toContain('slog.');
    expect(login).not.toContain('AccessToken:')
    const zip = repoSource('apps/server-go/internal/services/zip_export.go');
    for (const snippet of [
      'func (s *SnapshotService) ExportZip',
      '"ls-files", "-z"',
      'strings.HasPrefix(lower, ".env")',
      'lower == ".git"',
      'filepath.EvalSymlinks(full)',
      'pathWithin(realRoot, realFull)',
      '"application/zip"',
    ]) {
      expect(zip).toContain(snippet);
    }
    const pr = repoSource('apps/server-go/internal/services/pr.go');
    expect(pr).toContain('s.plainShipCopy');
    const plain = repoSource('apps/server-go/internal/services/ship_plain.go');
    expect(plain).toContain('buildPlainShipCopy');
    expect(plain).toContain('data-summary');
    expect(plain).toContain('agent.SummaryMarker');
    const routes = repoSource('apps/server-go/internal/httpapi/diff.routes.go');
    for (const snippet of [
      'githubDeviceStartHandler',
      'githubDevicePollHandler',
      'exportWorkspaceZipHandler',
      'Content-Disposition',
      'Content-Type',
    ]) {
      expect(routes).toContain(snippet);
    }
    const router = repoSource('apps/server-go/internal/httpapi/router.go');
    expect(router).toContain('api.Post("/workspaces/{id}/github/device"');
    expect(router).toContain('api.Post("/workspaces/{id}/github/device/poll"');
    expect(router).toContain('api.Post("/workspaces/{id}/export/zip"');
  });
});
