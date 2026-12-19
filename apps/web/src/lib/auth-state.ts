import { ApiClientError } from './api';

/**
 * Auth restoration result.
 *
 * Only a genuine `401 Unauthorized` establishes the anonymous state. A network
 * failure, timeout or server error is a temporary connectivity problem and must
 * not present the login form as if the session were invalid.
 */
export type AuthCheckResult =
  | { status: 'authenticated'; domain: string }
  | { status: 'anonymous' }
  | { status: 'error'; message: string };

export function classifyAuthFailure(caught: unknown): AuthCheckResult {
  if (caught instanceof ApiClientError && caught.isUnauthorized) {
    return { status: 'anonymous' };
  }

  if (caught instanceof ApiClientError && caught.status === 0) {
    return {
      status: 'error',
      message:
        'Could not reach the server to verify your session. Check that it is running and try again.',
    };
  }

  return {
    status: 'error',
    message: 'The server could not verify your session right now. Try again in a moment.',
  };
}

export async function verifySession(
  load: () => Promise<{ domain: string }>,
): Promise<AuthCheckResult> {
  try {
    const me = await load();
    return { status: 'authenticated', domain: me.domain };
  } catch (caught) {
    return classifyAuthFailure(caught);
  }
}
