import { describe, expect, it } from 'vitest';
import { readCorrectionEvent } from '@/lib/role-events';

const payload = {
  id: 'cor_1', run_id: 'run_1', attempt: 1, brief_version: 1,
  status: 'stopped', reason: 'exhausted', correction_limit: 2,
  corrections_used: 2, corrections_remaining: 0,
  findings: [], assignments: [], started_at: '2026-12-24T10:00:00.000Z',
  finished_at: '2026-12-24T10:00:01.000Z', duration_ms: 1000,
};

describe('Phase 9 MR-14 correction event parser', () => {
  it('parses valid data-correction events and ignores malformed payloads', () => {
    expect(readCorrectionEvent({ type: 'data-correction', data: payload })).toMatchObject({
      id: 'cor_1', status: 'stopped', reason: 'exhausted', corrections_remaining: 0,
    });
    expect(readCorrectionEvent({ type: 'data-correction', data: { ...payload, correction_limit: 9 } })).toBeNull();
    expect(readCorrectionEvent({ type: 'data-evaluation', data: payload })).toBeNull();
    expect(readCorrectionEvent(null)).toBeNull();
  });
});
