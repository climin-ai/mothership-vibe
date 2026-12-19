import { useCallback, useEffect, useRef, useState } from 'react';
import { api, type MessageSearchHit } from '@/lib/api';

export interface MessageSearchState {
  /** Matching messages across active sessions, best match first. */
  hits: MessageSearchHit[];
  loading: boolean;
  error: string | null;
  /** True once a search for the current query settled (even with no hits). */
  searched: boolean;
  retry: () => void;
}

export interface MessageSearchOptions {
  /** Debounce before calling the API (default 200 ms). */
  debounceMs?: number;
  /** Max hits per query (default 20, server max 50). */
  limit?: number;
  /** Disable searching (e.g. when the rail is collapsed). */
  enabled?: boolean;
}

/**
 * P3.9: debounced live message search for the rail `Search sessions…` field
 * (GET /search/messages). Sequence-guarded so a slow response can never
 * overwrite a newer query, and cleared as soon as the query is emptied.
 */
export function useMessageSearch(
  query: string,
  options: MessageSearchOptions = {},
): MessageSearchState {
  const trimmed = query.trim();
  const debounceMs = options.debounceMs ?? 200;
  const limit = options.limit ?? 20;
  const enabled = options.enabled ?? true;

  const [hits, setHits] = useState<MessageSearchHit[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [searched, setSearched] = useState(false);
  const [version, setVersion] = useState(0);
  const seqRef = useRef(0);

  useEffect(() => {
    const seq = seqRef.current + 1;
    seqRef.current = seq;
    if (!trimmed || !enabled) {
      setHits([]);
      setLoading(false);
      setError(null);
      setSearched(false);
      return;
    }
    setHits([]);
    setLoading(true);
    setError(null);
    setSearched(false);
    const timer = window.setTimeout(() => {
      api.search
        .messages(trimmed, { limit })
        .then((result) => {
          if (seqRef.current !== seq) return;
          setHits(result.items);
          setSearched(true);
          setLoading(false);
        })
        .catch((caught: unknown) => {
          if (seqRef.current !== seq) return;
          setHits([]);
          setError(
            caught instanceof Error && caught.message.trim().length > 0
              ? caught.message
              : 'Could not search messages.',
          );
          setSearched(true);
          setLoading(false);
        });
    }, debounceMs);
    return () => window.clearTimeout(timer);
  }, [trimmed, enabled, debounceMs, limit, version]);

  const retry = useCallback(() => setVersion((current) => current + 1), []);
  return { hits, loading, error, searched, retry };
}
