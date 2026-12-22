import { useEscapeKey } from '@/hooks/use-escape-key';
import { useCallback, useEffect, useRef, useState } from 'react';
import type { Checkpoint } from '@mothership/shared';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { api } from '@/lib/api';
import { useInspectorStore } from '@/store/inspector-store';

const PAGE_SIZE = 50;
const kinds = { auto: 'Automatic', manual: 'Saved', plan_step: 'Plan step' };

export function TimelinePanel({ sessionId }: { sessionId: string }) {
  const { refreshDiff, refreshFiles } = useInspectorStore();
  const [visible, setVisible] = useState(PAGE_SIZE);
  const [items, setItems] = useState<Checkpoint[]>();
  const [label, setLabel] = useState('');
  const [target, setTarget] = useState<Checkpoint | null>(null);
  const [undo, setUndo] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  useEscapeKey(
    !!target,
    () => {
      if (!busy) setTarget(null);
    },
    10,
  );
  const sequence = useRef(0);
  const confirmRef = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (target) confirmRef.current?.focus();
  }, [target]);

  const load = useCallback(async () => {
    const request = ++sequence.current;
    try {
      const list = await api.sessions.checkpoints(sessionId);
      if (sequence.current === request) setItems(list.items);
    } catch (err) {
      if (sequence.current === request)
        setError(err instanceof Error ? err.message : 'Could not load checkpoints.');
    }
  }, [sessionId]);

  useEffect(() => {
    if (busy || target || error) return;
    void load();
    const timer = window.setInterval(() => {
      if (!document.hidden) void load();
    }, 10000);
    return () => {
      window.clearInterval(timer);
      sequence.current++;
    };
  }, [load, busy, target, error]);

  async function submit(checkpoint?: Checkpoint) {
    if (busy || (!checkpoint && (target || !label.trim()))) return;
    setBusy(true);
    setError('');
    try {
      if (checkpoint) {
        const result = await api.sessions.restoreCheckpoint(sessionId, checkpoint.id);
        setUndo(result.undo_checkpoint_id);
        setTarget(null);
        void refreshDiff();
        void refreshFiles();
      } else {
        await api.sessions.saveCheckpoint(sessionId, label.trim());
        setLabel('');
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not update the timeline.');
    } finally {
      setBusy(false);
    }
  }

  const recovery = items?.find((item) => item.id === undo);
  return (
    <section
      aria-label="Timeline"
      className="h-full min-h-0 overflow-y-auto overscroll-contain text-ui"
    >
      <form
        className="flex items-center gap-2"
        onSubmit={(event) => {
          event.preventDefault();
          void submit();
        }}
      >
        <Input
          aria-label="Checkpoint name"
          placeholder="Checkpoint name"
          maxLength={120}
          value={label}
          onChange={(event) => setLabel(event.target.value)}
        />
        <Button type="submit" size="sm" disabled={busy || !label.trim() || !!target}>
          Save
        </Button>
      </form>
      {error && (
        <div role="alert" className="my-3 text-error-text">
          {error}
          <Button
            variant="ghost"
            size="sm"
            onClick={() => {
              setTarget(null);
              setError('');
            }}
          >
            Reload
          </Button>
        </div>
      )}
      {target ? (
        <div
          className="my-3 rounded-lg border border-border p-3"
          role="group"
          aria-label="Confirm restore"
        >
          <p dir="auto" className="font-medium [overflow-wrap:anywhere]">
            Restore “{target.label}”?
          </p>
          <p className="my-2 text-muted-foreground">
            This replaces workspace files and staged changes. We’ll save your current work first so
            you can undo. Ignored files stay in place.
          </p>
          <div className="flex flex-wrap gap-2">
            <Button ref={confirmRef} size="sm" disabled={busy} onClick={() => void submit(target)}>
              Restore now
            </Button>
            <Button size="sm" variant="ghost" disabled={busy} onClick={() => setTarget(null)}>
              Cancel
            </Button>
          </div>
        </div>
      ) : (
        recovery && (
          <div role="status" className="my-2 flex items-center justify-between">
            Restored
            <Button size="sm" variant="outline" onClick={() => setTarget(recovery)}>
              Undo restore
            </Button>
          </div>
        )
      )}
      {!items && !error && (
        <p role="status" className="py-3">
          Loading checkpoints…
        </p>
      )}
      {items?.length === 0 && (
        <p className="py-3 text-muted-foreground">
          No checkpoints yet. Save one here or start a turn.
        </p>
      )}
      <ol className="mt-4 ms-1.5">
        {items?.slice(0, visible).map((item) => (
          <li
            key={item.id}
            className="relative flex flex-wrap items-start gap-2 border-s border-border ps-4 pb-5 last:border-transparent before:absolute before:-start-1 before:top-1.5 before:size-2 before:rounded-full before:bg-muted-foreground before:ring-4 before:ring-sidebar first:before:bg-primary-text"
          >
            <div className="min-w-0 flex-1 basis-32">
              <p dir="auto" className="font-medium [overflow-wrap:anywhere]">
                {item.label}
              </p>
              <p className="mt-1 text-micro tabular-nums text-muted-foreground">
                {kinds[item.kind]} ·{' '}
                <time dateTime={item.created_at}>
                  {new Date(item.created_at).toLocaleString(undefined, {
                    dateStyle: 'medium',
                    timeStyle: 'short',
                  })}
                </time>
              </p>
            </div>
            <Button
              variant="outline"
              size="xs"
              disabled={busy || !!target}
              aria-label={`Restore ${item.label}`}
              onClick={(event) => {
                setTarget(item);
                event.currentTarget.closest('section')?.scrollTo({ top: 0 });
              }}
            >
              Restore
            </Button>
          </li>
        ))}
      </ol>
      {items && items.length > visible && (
        <Button
          variant="outline"
          size="sm"
          className="w-full"
          onClick={() => setVisible((n) => n + PAGE_SIZE)}
        >
          Show older checkpoints
        </Button>
      )}
    </section>
  );
}
