import { Spinner } from '@/components/ui/spinner';
import { useMessageSearch } from '@/hooks/use-message-search';
import { splitSnippet } from '@/lib/search';
import { cn, formatLogTime } from '@/lib/utils';

const FOCUS_RING =
  'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring';

/**
 * P3.9: full-text message hits for the rail `Search sessions…` field
 * (GET /search/messages). Each hit shows the session title, the message time
 * and an FTS5 snippet with the matched terms highlighted; clicking opens the
 * session.
 */
export function MessageSearchResults({
  query,
  onOpenSession,
}: {
  query: string;
  onOpenSession: (sessionId: string) => void;
}) {
  const { hits, loading, error, searched, retry } = useMessageSearch(query);

  return (
    <section aria-label="Message search results" className="mt-3 border-t border-border pt-2">
      <div className="flex h-7 items-center justify-between px-1">
        <span className="label-micro">Messages</span>
        {loading ? (
          <Spinner aria-hidden="true" className="h-3 w-3 animate-spin" />
        ) : searched ? (
          <span className="font-mono text-micro tabular-nums text-muted-foreground">
            {hits.length}
          </span>
        ) : null}
      </div>

      {error ? (
        <div
          role="alert"
          className="mx-1 flex items-start justify-between gap-2 rounded-md border border-error-border bg-error-bg px-2 py-1.5 text-micro text-error-text"
        >
          <span className="min-w-0 break-words">{error}</span>
          <button
            type="button"
            onClick={retry}
            className={cn('shrink-0 rounded px-1 hover:bg-card', FOCUS_RING)}
          >
            Retry
          </button>
        </div>
      ) : hits.length === 0 ? (
        <p className="px-1 py-1 text-micro text-muted-foreground">
          {searched ? 'No messages match that search.' : 'Searching…'}
        </p>
      ) : (
        <ul className="flex flex-col gap-0.5" aria-label="Matching messages">
          {hits.map((hit) => (
            <li key={hit.message_id}>
              <button
                type="button"
                onClick={() => onOpenSession(hit.session_id)}
                title={hit.session_title ?? 'Session'}
                className={cn(
                  'flex w-full min-w-0 flex-col rounded-lg px-2 py-1 text-start transition-colors duration-150 hover:bg-muted',
                  FOCUS_RING,
                )}
              >
                <span className="flex min-w-0 items-center justify-between gap-2">
                  <span dir="auto" className="truncate text-ui font-medium text-foreground">
                    {hit.session_title ?? 'Session'}
                  </span>
                  <span className="shrink-0 font-mono text-micro tabular-nums text-muted-foreground">
                    {formatLogTime(hit.created_at)}
                  </span>
                </span>
                <span
                  dir="auto"
                  className="mt-0.5 line-clamp-2 break-words font-mono text-micro text-muted-foreground"
                >
                  {splitSnippet(hit.snippet).map((segment, index) =>
                    segment.match ? (
                      <mark
                        key={index}
                        className="rounded-[2px] bg-primary-surface px-0.5 text-foreground"
                      >
                        {segment.text}
                      </mark>
                    ) : (
                      <span key={index}>{segment.text}</span>
                    ),
                  )}
                </span>
              </button>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
