import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import type { DiffPreview, WorkspacePullRequest } from '../api';
import {
  isPendingPullRequest,
  pullRequestHistoryLabel,
  summarizePullRequestHistory,
  summarizeReviewDiff,
} from '../diff-review';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

function preview(overrides: Partial<DiffPreview> = {}): DiffPreview {
  return {
    workspace_id: 'ws_1',
    branch: 'main',
    files_changed: 2,
    additions: 12,
    deletions: 3,
    files: [],
    snapshot_id: 'snap_abc',
    truncated: false,
    diff: 'diff --git a/a.txt b/a.txt\n',
    ...overrides,
  };
}

function pr(overrides: Partial<WorkspacePullRequest> = {}): WorkspacePullRequest {
  return {
    id: 'pr_1',
    workspace_id: 'ws_1',
    pr_number: 42,
    title: 'Add retry helper',
    pr_url: 'https://github.com/climin-ai/demo/pull/42',
    status: 'open',
    created_at: '2026-12-19T11:20:00.000Z',
    ...overrides,
  };
}

describe('P3.3 review + PR history helpers', () => {
  it('summarizes the review card counts and clean/truncated flags', () => {
    expect(summarizeReviewDiff(preview())).toEqual({
      filesChanged: 2,
      additions: 12,
      deletions: 3,
      truncated: false,
      clean: false,
    });
    expect(
      summarizeReviewDiff(
        preview({ files_changed: 0, additions: 0, deletions: 0, snapshot_id: null }),
      ),
    ).toEqual({
      filesChanged: 0,
      additions: 0,
      deletions: 0,
      truncated: false,
      clean: true,
    });
    expect(summarizeReviewDiff(preview({ truncated: true })).truncated).toBe(true);
    expect(summarizeReviewDiff(null)).toEqual({
      filesChanged: 0,
      additions: 0,
      deletions: 0,
      truncated: false,
      clean: true,
    });
  });

  it('treats a PR row as pending when it has no number or no URL', () => {
    expect(isPendingPullRequest(pr())).toBe(false);
    expect(isPendingPullRequest(pr({ pr_number: null, pr_url: null }))).toBe(true);
    expect(isPendingPullRequest(pr({ pr_url: null }))).toBe(true);
    expect(isPendingPullRequest(pr({ pr_number: null }))).toBe(true);
    expect(isPendingPullRequest(null)).toBe(false);
  });

  it('counts and labels the PR history header', () => {
    const rows = [
      pr(),
      pr({ id: 'pr_2', pr_number: 43, pr_url: 'https://github.com/climin-ai/demo/pull/43' }),
      pr({ id: 'pr_3', pr_number: null, pr_url: null }),
      pr({ id: 'pr_4', status: 'merged' }),
      pr({ id: 'pr_5', status: 'closed' }),
    ];
    expect(summarizePullRequestHistory(rows)).toEqual({
      total: 5,
      pending: 1,
      open: 2,
      merged: 1,
      closed: 1,
    });
    expect(pullRequestHistoryLabel(rows)).toBe('5 PRs · 1 pending · 2 open · 1 merged · 1 closed');
    expect(pullRequestHistoryLabel([pr({ pr_number: null, pr_url: null })])).toBe(
      '1 PR · 1 pending',
    );
    expect(pullRequestHistoryLabel([pr()])).toBe('1 PR · 1 open');
    expect(pullRequestHistoryLabel([])).toBe('');
    expect(pullRequestHistoryLabel(null)).toBe('');
    expect(summarizePullRequestHistory(undefined).total).toBe(0);
  });
});

describe('P3.3 DiffViewerCard contract', () => {
  const card = source('components/canvas/DiffViewerCard.tsx');

  it('renders the review states: loading, error + retry, clean, truncated', () => {
    expect(card).toContain('Loading changes…');
    expect(card).toContain('role="alert"');
    expect(card).toContain('Retry');
    expect(card).toContain('No changes to review.');
    expect(card).toContain('This review is too large to ship. Remove some changes and refresh.');
    expect(card).toContain('aria-label="Changed files"');
    expect(card).toContain('aria-label="Refresh changes"');
    expect(card).toContain('onClick={() => void refreshDiff()}');
  });

  it('ships the reviewed snapshot through POST /workspaces/:id/pr', () => {
    expect(card).toContain('api.workspaces.createPr(activeWorkspace.id, payload)');
    expect(card).toContain('snapshot_id: diff.snapshot_id');
    expect(card).toContain('branch_name: branch.trim()');
    expect(card).toContain('commit_message:');
    expect(card).toContain('pr_title:');
    expect(card).toContain('pr_body:');
    expect(card).toContain('Commit and open PR');
    expect(card).toContain("shipping ? 'Shipping…' : 'Commit and open PR'");
    expect(card).toContain('disabled={!canShip || shipping || reverting}');
  });

  it('opens the PR link after shipping and refreshes the PR history', () => {
    expect(card).toContain('isPullRequestUrl(shipped.url)');
    expect(card).toContain('target="_blank"');
    expect(card).toContain('PR #{shipped.number} opened');
    expect(card).toContain('bumpPrsVersion()');
    expect(card).toContain('aria-label="Pull request shipped"');
  });

  it('handles stale reviews (409) by refreshing and shows recovery states', () => {
    expect(card).toContain('shipFailureFrom(caught)');
    expect(card).toContain('caught.status === 409');
    expect(card).toContain('await refreshDiff()');
    expect(card).toContain('mergeShipRecovery(recovery, failure)');
    expect(card).toContain('Retry pull request');
    expect(card).toContain('Review current changes');
  });

  it('keeps the review-bound discard flow wired to POST /workspaces/:id/revert', () => {
    expect(card).toContain('Discard changes');
    expect(card).toContain('api.workspaces.revert(startedFor, { snapshot_id: snapshotId })');
    expect(card).toContain('Promise.all([refreshDiff(), refreshFiles(), refreshPlan()])');
  });
});

describe('P3.3 PR history table contract (WorkspaceDetails)', () => {
  const details = source('components/canvas/WorkspaceDetails.tsx');

  it('lists PR rows with number/pending label, safe link, branch and date', () => {
    expect(details).toContain('api.workspaces.prs(activeWorkspaceId)');
    expect(details).toContain('PR #${pr.pr_number}');
    expect(details).toContain('Pull request pending');
    expect(details).toContain('safePullRequestUrl(pr.pr_url)');
    expect(details).toContain('formatShippedPrDate(pr.created_at)');
    expect(details).toContain('pr.branch_name');
    expect(details).toContain('Open pull request');
    expect(details).toContain('No pull requests yet. Open a PR from a diff card.');
    expect(details).toContain('Loading pull requests…');
  });

  it('reloads history after a ship (prsVersion) and offers a manual refresh', () => {
    expect(details).toContain('pullRequestHistoryLabel(prs)');
    expect(details).toContain('prsVersion');
    expect(details).toContain('[activeWorkspaceId, prsReload, prsVersion]');
    expect(details).toContain('setPrsReload((current) => current + 1)');
    expect(details).toContain('Pull Requests');
  });
});

describe('P3.3 closing the last session tab lands on the workspace overview', () => {
  it('sets overview mode so background refreshes keep WorkspaceDetails visible', () => {
    const store = source('store/session-store.tsx');
    expect(store).toContain('if (replacement === null) overviewModeRef.current = true;');
    expect(store).toContain('if (overviewModeRef.current) return null;');
    expect(store).toContain(
      '// The workspace overview (no active session) must not be snapped back',
    );
  });
});

describe('P3.3 inspector-store + api contract', () => {
  it('exposes prsVersion and bumpPrsVersion from the inspector store', () => {
    const store = source('store/inspector-store.tsx');
    expect(store).toContain('prsVersion: number;');
    expect(store).toContain('bumpPrsVersion: () => void;');
    expect(store).toContain('const [prsVersion, setPrsVersion] = useState(0);');
    expect(store).toContain('setPrsVersion((current) => current + 1)');
    expect(store).toContain('prsVersion,');
    expect(store).toContain('bumpPrsVersion,');
  });

  it('types the Go PR history fields and both revert forms in the API client', () => {
    const api = source('lib/api.ts');
    expect(api).toContain('branch_name?: string;');
    expect(api).toContain('commit_sha?: string;');
    expect(api).toContain('createPr: (id: string, input: CreatePullRequestInput)');
    expect(api).toContain('prs: (id: string, query: { limit?: number; cursor?: string } = {})');
    expect(api).toContain(
      'revert: (id: string, payload: { snapshot_id: string; paths?: string[] })',
    );
    expect(api).toContain('revertTurn: (id: string, input: RevertTurnInput)');
  });
});
