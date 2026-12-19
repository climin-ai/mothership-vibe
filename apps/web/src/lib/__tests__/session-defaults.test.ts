import { describe, expect, it } from 'vitest';
import { initialPermissionMode, persistPermission } from '../session-defaults';

/**
 * D1-R2: reopening a read-only session must not quietly restore write access.
 */
describe('initialPermissionMode', () => {
  it('prefers the session over the workspace default', () => {
    expect(
      initialPermissionMode(
        { permission_mode: 'read_only' },
        { default_permission_mode: 'workspace_jail' },
      ),
    ).toBe('read_only');
  });

  it('uses the workspace default for a new session', () => {
    expect(initialPermissionMode(null, { default_permission_mode: 'workspace_jail' })).toBe(
      'workspace_jail',
    );
  });

  it('falls back to the safest workspace mode when neither is available', () => {
    expect(initialPermissionMode(undefined, undefined)).toBe('workspace_jail');
  });

  it('keeps an elevated session value intact', () => {
    expect(
      initialPermissionMode(
        { permission_mode: 'extended_path' },
        { default_permission_mode: 'workspace_jail' },
      ),
    ).toBe('extended_path');
  });
});

describe('persistPermission', () => {
  it('applies the value the server confirmed', async () => {
    const result = await persistPermission('workspace_jail', async () => 'read_only');

    expect(result).toEqual({ mode: 'read_only', saved: true });
  });

  it('reverts to the previous value when the save fails', async () => {
    const result = await persistPermission('read_only', async () => {
      throw new Error('network');
    });

    // The operator must never keep an unconfirmed, more permissive selection.
    expect(result).toEqual({ mode: 'read_only', saved: false });
  });

  it('reverts even when the attempted change was a widening', async () => {
    const result = await persistPermission('read_only', async () => {
      throw new Error('409');
    });

    expect(result.mode).toBe('read_only');
    expect(result.saved).toBe(false);
  });
});

describe('session switching', () => {
  it('follows each session, not the workspace, when the active session changes', () => {
    const workspace = { default_permission_mode: 'workspace_jail' } as const;

    expect(initialPermissionMode({ permission_mode: 'read_only' }, workspace)).toBe('read_only');
    expect(initialPermissionMode({ permission_mode: 'workspace_jail' }, workspace)).toBe(
      'workspace_jail',
    );
  });
});
