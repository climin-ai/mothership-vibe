import { describe, expect, it } from 'vitest';
import { runSubmission, submitBlockReason } from '../submission';

/**
 * D1: every submission path shares one guard, so a pending permission change
 * blocks the composer, the drawer's Execute /next, queued prompts and
 * quick-start alike.
 */
const READY = { hasSession: true, hasProvider: true, permissionPending: false };

describe('submitBlockReason', () => {
  it('allows a submission when nothing is pending', () => {
    expect(submitBlockReason(READY)).toBeNull();
  });

  it('blocks while a Workspace Jail to Read-Only change is saving', () => {
    expect(submitBlockReason({ ...READY, permissionPending: true })).toMatch(
      /permission change is still saving/i,
    );
  });

  it('blocks while a Read-Only to Workspace Jail change is saving', () => {
    // The guard is direction-agnostic: any unconfirmed selection stops the send.
    expect(submitBlockReason({ ...READY, permissionPending: true })).not.toBeNull();
  });

  it('still reports a missing session or provider', () => {
    expect(submitBlockReason({ ...READY, hasSession: false })).toMatch(/pick an ai provider/i);
    expect(submitBlockReason({ ...READY, hasProvider: false })).toMatch(/pick an ai provider/i);
  });

  it('prefers the pending message when both conditions apply', () => {
    expect(
      submitBlockReason({ hasSession: false, hasProvider: false, permissionPending: true }),
    ).toMatch(/permission change is still saving/i);
  });
});

describe('runSubmission', () => {
  it('never sends while a permission change is pending', () => {
    const sent: string[] = [];

    const result = runSubmission(
      '/next',
      { hasSession: true, hasProvider: true, permissionPending: true },
      (text) => sent.push(text),
    );

    // Requirement: a blocked submission is dropped, not replayed after the save.
    expect(result.sent).toBe(false);
    expect(result.reason).toMatch(/permission change is still saving/i);
    expect(sent).toEqual([]);
  });

  it('sends exactly once when nothing is pending', () => {
    const sent: string[] = [];

    const result = runSubmission(
      '/next',
      { hasSession: true, hasProvider: true, permissionPending: false },
      (text) => sent.push(text),
    );

    expect(result.sent).toBe(true);
    expect(sent).toEqual(['/next']);
  });
});

/**
 * F5: a pending attachment blocks every submission path — the button, Enter and
 * a queued prompt all funnel through `runSubmission`.
 */
describe('F5 attachment blocking', () => {
  const ready = { hasSession: true, hasProvider: true, permissionPending: false };

  it('blocks while an attachment is uploading or processing', () => {
    const result = runSubmission(
      'look at this',
      { ...ready, attachmentPending: 'An attachment is still uploading.' },
      () => {
        throw new Error('must not send');
      },
    );

    expect(result.sent).toBe(false);
    expect(result.reason).toBe('An attachment is still uploading.');
  });

  it('sends once the attachment is ready', () => {
    let sent = '';
    const result = runSubmission('look at this', { ...ready, attachmentPending: null }, (text) => {
      sent = text;
    });

    expect(result.sent).toBe(true);
    expect(sent).toBe('look at this');
  });

  it('keeps the permission guard ahead of the attachment guard', () => {
    const result = runSubmission(
      'hi',
      {
        hasSession: true,
        hasProvider: true,
        permissionPending: true,
        attachmentPending: 'pending',
      },
      () => {
        throw new Error('must not send');
      },
    );
    expect(result.reason).toMatch(/permission change/);
  });
});
