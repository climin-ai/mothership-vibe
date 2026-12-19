/**
 * D1: one decision for every way a prompt can be submitted.
 *
 * The composer button, a quick-start action, the Files drawer's Execute and a
 * queued prompt all funnel through the same function, so the guard belongs here
 * rather than on any single button. A permission change that is still saving is
 * a hard stop: the request must not run on an unconfirmed selection, and a
 * blocked submission is dropped rather than replayed later.
 */
export type SubmitBlockReason = string | null;

export function submitBlockReason(input: {
  hasSession: boolean;
  hasProvider: boolean;
  permissionPending: boolean;
  /**
   * F5: why an attachment blocks sending (still uploading or processing), or
   * `null`/absent when nothing does. A pending attachment is a hard stop for
   * every submission path, including Enter and queued prompts.
   */
  attachmentPending?: string | null;
}): SubmitBlockReason {
  if (input.permissionPending) {
    return 'A permission change is still saving. Try again once it finishes.';
  }

  if (!input.hasSession || !input.hasProvider) {
    return 'Pick an AI provider and model before sending a message.';
  }

  if (input.attachmentPending) {
    return input.attachmentPending;
  }

  return null;
}

/**
 * Run one submission attempt. A blocked attempt never calls `send`, so nothing
 * is executed later when the pending update settles — the operator has to act
 * again.
 */
export function runSubmission(
  text: string,
  guard: {
    hasSession: boolean;
    hasProvider: boolean;
    permissionPending: boolean;
    attachmentPending?: string | null;
  },
  send: (text: string) => void,
): { sent: boolean; reason: SubmitBlockReason } {
  const reason = submitBlockReason(guard);

  if (reason) return { sent: false, reason };

  send(text);
  return { sent: true, reason: null };
}
