import { describe, expect, it } from 'vitest';
import {
  SAFETY_KINDS,
  SAFETY_OVERRIDE_PHRASE,
  SAFETY_SEVERITIES,
  shipAuditResponseSchema,
  shipReviewSchema,
} from '../safety.schema';

describe('safety review contracts (VB-5)', () => {
  it('pins the severity, kind and typed override phrase', () => {
    expect(SAFETY_SEVERITIES).toEqual(['high', 'medium', 'low']);
    expect(SAFETY_KINDS).toEqual(['secret', 'dependency', 'audit']);
    expect(SAFETY_OVERRIDE_PHRASE).toBe('ship anyway');
  });

  it('accepts a blocked review with fixed-shape findings and dependencies', () => {
    const parsed = shipReviewSchema.safeParse({
      workspace_id: 'ws_1',
      snapshot_id: 'snap_1',
      blocked: true,
      blocked_reason: 'High-severity secret detected in the changes.',
      findings: [
        {
          severity: 'high',
          file: 'src/config.ts',
          line: 4,
          title: 'OpenAI-style API key',
          plain_explanation: 'A value that looks like an API key was added in this change.',
          suggested_fix: 'Remove the real value and rotate the key.',
          kind: 'secret',
        },
      ],
      dependencies: [{ name: 'express', change: 'added' }],
    });
    expect(parsed.success).toBe(true);
    expect(parsed.data?.blocked).toBe(true);
    expect(parsed.data?.findings[0]?.kind).toBe('secret');
  });

  it('rejects unknown severities, kinds and missing fields', () => {
    const base = {
      severity: 'high',
      file: 'a.ts',
      line: 1,
      title: 'Issue',
      plain_explanation: 'Why',
      suggested_fix: 'Fix',
      kind: 'audit',
    };
    expect(shipReviewSchema.safeParse({ blocked: false, findings: [base], dependencies: [] }).success).toBe(true);
    expect(
      shipReviewSchema.safeParse({
        blocked: false,
        findings: [{ ...base, severity: 'critical' }],
        dependencies: [],
      }).success,
    ).toBe(false);
    expect(
      shipReviewSchema.safeParse({
        blocked: false,
        findings: [{ ...base, kind: 'other' }],
        dependencies: [],
      }).success,
    ).toBe(false);
    expect(shipReviewSchema.safeParse({ blocked: true }).success).toBe(false);
  });

  it('accepts the audit response shape', () => {
    expect(
      shipAuditResponseSchema.safeParse({
        workspace_id: 'ws_1',
        findings: [
          {
            severity: 'medium',
            file: 'src/a.ts',
            line: 12,
            title: 'Unsafe eval',
            plain_explanation: 'Untrusted input reaches eval.',
            suggested_fix: 'Use JSON.parse.',
            kind: 'audit',
          },
        ],
      }).success,
    ).toBe(true);
  });
});
