import { describe, expect, it } from 'vitest';
import {
  PREVIEW_STATUSES,
  previewStartResponseSchema,
  previewStartSchema,
  previewStatusResponseSchema,
  previewStopResponseSchema,
} from '../preview.schema';

describe('preview contracts (VB-3)', () => {
  it('accepts the documented status and start shapes', () => {
    expect(PREVIEW_STATUSES).toEqual(['starting', 'running', 'stopped', 'failed']);
    expect(previewStartSchema.safeParse({}).success).toBe(true);
    expect(previewStartSchema.safeParse({ command: 'npm run dev' }).success).toBe(true);
    expect(previewStartSchema.safeParse({ command: 'npm run dev', session_id: 'sess_1' }).success).toBe(
      true,
    );
    expect(previewStartSchema.safeParse({ command: 'x', extra: 1 }).success).toBe(false);
    expect(previewStartSchema.safeParse({ command: '   ' }).success).toBe(false);

    expect(
      previewStartResponseSchema.safeParse({
        preview_id: 'pv_1',
        url: 'http://127.0.0.1:5173',
        status: 'starting',
        risk: 'medium',
        risk_reason: 'Dev servers can run arbitrary code from dependencies.',
        command: 'npm run dev',
        kind: 'node',
        sandbox_layer: 'bwrap+seccomp',
      }).success,
    ).toBe(true);

    expect(
      previewStatusResponseSchema.safeParse({
        status: 'running',
        url: 'http://127.0.0.1:5173',
        logs: ['listening'],
        risk: 'medium',
        risk_reason: 'Dev servers can run arbitrary code from dependencies.',
      }).success,
    ).toBe(true);
    expect(
      previewStatusResponseSchema.safeParse({
        status: 'stopped',
        url: null,
        logs: [],
        risk: 'medium',
        risk_reason: 'Dev servers can run arbitrary code from dependencies.',
      }).success,
    ).toBe(true);
    expect(
      previewStatusResponseSchema.safeParse({
        status: 'paused',
        url: null,
        logs: [],
        risk: 'medium',
        risk_reason: '',
      }).success,
    ).toBe(false);
    expect(previewStopResponseSchema.safeParse({ stopped: true }).success).toBe(true);
  });
});
