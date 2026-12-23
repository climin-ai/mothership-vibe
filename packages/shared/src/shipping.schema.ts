import { z } from 'zod';

/**
 * Vibe mode VB-7: easy-shipping contracts (docs/API.md §5.17–5.18).
 * The OAuth access token and the device_code polling secret never cross the
 * API; only the user-facing code, verification URL, timing and poll status do.
 */
export const githubDeviceStartSchema = z.object({
  user_code: z.string().min(1),
  verification_uri: z.string().min(1),
  interval: z.number().int().positive(),
  expires_in: z.number().int().positive(),
});
export type GitHubDeviceStart = z.infer<typeof githubDeviceStartSchema>;

export const GITHUB_DEVICE_POLL_STATUSES = ['pending', 'authorized', 'expired'] as const;
export const githubDevicePollSchema = z.object({
  status: z.enum(GITHUB_DEVICE_POLL_STATUSES),
});
export type GitHubDevicePoll = z.infer<typeof githubDevicePollSchema>;
