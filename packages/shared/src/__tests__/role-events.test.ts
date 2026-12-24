import { describe, expect, it } from 'vitest';
import {
  ROLE_EVENT_STATUSES,
  changeSummarySchema,
  roleEndEventSchema,
  roleStartEventSchema,
} from '../role-events.schema';

describe('Phase 9 MR-4 role lifecycle and change summary contracts', () => {
  it('validates role-start correlation by run, role and attempt', () => {
    expect(
      roleStartEventSchema.safeParse({ run_id: 'run_1', role: 'executor', attempt: 1, brief_version: 2 })
        .success,
    ).toBe(true);
    expect(roleStartEventSchema.safeParse({ run_id: 'run_1', role: 'orchestrator', attempt: 1 }).success).toBe(true);
    expect(roleStartEventSchema.safeParse({ run_id: 'run_1', role: 'executor', attempt: 0 }).success).toBe(false);
    expect(
      roleStartEventSchema.safeParse({ run_id: 'run_1', role: 'executor', attempt: 1, extra: true }).success,
    ).toBe(false);
  });

  it('validates role-end status, finish reason, summary and changed files', () => {
    for (const status of ROLE_EVENT_STATUSES) {
      expect(
        roleEndEventSchema.safeParse({ run_id: 'run_1', role: 'executor', attempt: 1, status }).success,
      ).toBe(true);
    }
    expect(
      roleEndEventSchema.safeParse({
        run_id: 'run_1',
        role: 'executor',
        attempt: 1,
        status: 'completed',
        finish_reason: 'stop',
        brief_version: 1,
        summary: 'Updated a.txt and verified the tests.',
        changed_files: ['a.txt'],
      }).success,
    ).toBe(true);
    expect(
      roleEndEventSchema.safeParse({ run_id: 'run_1', role: 'executor', attempt: 1, status: 'made_up' })
        .success,
    ).toBe(false);
  });

  it('validates the persisted change summary report used for follow-ups', () => {
    expect(
      changeSummarySchema.safeParse({
        run_id: 'run_1',
        brief_version: 1,
        status: 'completed',
        summary: 'Done.',
        changed_files: ['a.txt'],
      }).success,
    ).toBe(true);
    expect(
      changeSummarySchema.safeParse({
        run_id: 'run_1',
        brief_version: null,
        status: 'completed',
        summary: '',
        changed_files: [],
      }).success,
    ).toBe(true);
    expect(
      changeSummarySchema.safeParse({
        run_id: 'run_1',
        brief_version: 1,
        status: 'completed',
        summary: 'Done.',
        changed_files: ['a.txt'],
        extra: 1,
      }).success,
    ).toBe(false);
  });
});
