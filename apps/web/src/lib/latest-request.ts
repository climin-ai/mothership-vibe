/**
 * Latest-request token tracker.
 *
 * Each asynchronous request starts a token; only the newest token is allowed to
 * write state. An older successful response can never overwrite a newer failed
 * result (or vice versa).
 */
export class LatestRequest {
  private current = 0;

  start(): number {
    this.current += 1;
    return this.current;
  }

  isCurrent(token: number): boolean {
    return token === this.current;
  }

  invalidate(): number {
    this.current += 1;
    return this.current;
  }
}

export interface LatestSettled<T> {
  apply: boolean;
  value: T | null;
}

/**
 * Apply a settled async result only when its request token is still current.
 * A stale failure is ignored (it must never erase a newer success) and a stale
 * success is ignored (it must never overwrite a newer failure/unavailable state).
 */
export function applyLatestSettled<T>(
  tracker: LatestRequest,
  token: number,
  result: PromiseSettledResult<T>,
): LatestSettled<T> {
  if (!tracker.isCurrent(token)) return { apply: false, value: null };
  return { apply: true, value: result.status === 'fulfilled' ? result.value : null };
}
