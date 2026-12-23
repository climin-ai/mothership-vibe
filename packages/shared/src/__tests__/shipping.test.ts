import { describe, expect, it } from 'vitest';
import {
  GITHUB_DEVICE_POLL_STATUSES,
  githubDevicePollSchema,
  githubDeviceStartSchema,
} from '../shipping.schema';

describe('easyshipping contracts (VB-7)', () => {
  it('accepts the device-flow start response', () => {
    const parsed = githubDeviceStartSchema.safeParse({
      user_code: 'WDJB-MJHT',
      verification_uri: 'https://github.com/login/device',
      interval: 5,
      expires_in: 900,
    });
    expect(parsed.success).toBe(true);
    // The device_code polling secret is server-side only and never returned.
    expect(
      githubDeviceStartSchema.parse({
        user_code: 'WDJB-MJHT',
        verification_uri: 'https://github.com/login/device',
        device_code: 'device-code-123',
        interval: 5,
        expires_in: 900,
      }),
    ).not.toHaveProperty('device_code');
  });

  it('accepts only pending, authorized or expired poll statuses', () => {
    expect(GITHUB_DEVICE_POLL_STATUSES).toEqual(['pending', 'authorized', 'expired']);
    for (const status of GITHUB_DEVICE_POLL_STATUSES) {
      expect(githubDevicePollSchema.safeParse({ status }).success).toBe(true);
    }
    expect(githubDevicePollSchema.safeParse({ status: 'error' }).success).toBe(false);
    // A token must never be part of the poll contract.
    expect(githubDevicePollSchema.safeParse({ status: 'authorized', access_token: 'x' }).success).toBe(true);
    expect(githubDevicePollSchema.parse({ status: 'authorized', access_token: 'secret' })).toEqual({
      status: 'authorized',
    });
  });
});
