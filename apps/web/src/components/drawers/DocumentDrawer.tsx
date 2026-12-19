import { useEffect, useId, useRef, useState } from 'react';
import { copyTextToClipboard } from '@/lib/clipboard';
import {
  DOCUMENT_PRESETS,
  sanitizeMarkdownFilename,
  type DocumentDraft,
} from '@/lib/document-draft';
import { downloadMarkdownFile } from '@/lib/chat-export';
import { MarkdownText } from '@/components/canvas/MarkdownText';
import { SlideOverDrawer } from '@/components/drawers/SlideOverDrawer';
import { Textarea } from '@/components/ui/textarea';

interface DocumentDrawerProps {
  open: boolean;
  onClose: () => void;
  draft: DocumentDraft;
  onDraftChange: (next: DocumentDraft | ((current: DocumentDraft) => DocumentDraft)) => void;
}

export function DocumentDrawer({ open, onClose, draft, onDraftChange }: DocumentDrawerProps) {
  const filenameId = useId();
  const [copied, setCopied] = useState(false);
  const [copyFailed, setCopyFailed] = useState(false);
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(() => {
    return () => {
      if (timerRef.current) clearTimeout(timerRef.current);
    };
  }, []);

  async function handleCopy(): Promise<void> {
    const ok = await copyTextToClipboard(draft.content);
    setCopied(ok);
    setCopyFailed(!ok);
    if (timerRef.current) clearTimeout(timerRef.current);
    timerRef.current = setTimeout(() => {
      setCopied(false);
      setCopyFailed(false);
      timerRef.current = null;
    }, 1500);
  }

  const hasContent = draft.content.trim().length > 0;

  return (
    <SlideOverDrawer open={open} onClose={onClose} title="Document Canvas" width="document">
      <div className="flex flex-col gap-3">
        <div className="flex flex-col gap-2">
          <p className="label-micro">Presets</p>
          <div className="flex flex-wrap gap-1.5">
            {DOCUMENT_PRESETS.map((preset) => (
              <button
                key={preset}
                type="button"
                aria-pressed={draft.filename === preset}
                onClick={() => onDraftChange((current) => ({ ...current, filename: preset }))}
                className={
                  draft.filename === preset
                    ? 'rounded-md border border-border bg-muted px-2 py-1 font-mono text-code text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring'
                    : 'rounded-md border border-border bg-card px-2 py-1 font-mono text-code text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring'
                }
              >
                {preset}
              </button>
            ))}
          </div>
        </div>

        <div className="flex flex-col gap-1.5">
          <label htmlFor={filenameId} className="label-micro">
            Filename
          </label>
          <input
            id={filenameId}
            value={draft.filename}
            onChange={(event) =>
              onDraftChange((current) => ({ ...current, filename: event.target.value }))
            }
            dir="ltr"
            className="w-full rounded-md border border-border-strong bg-background px-2.5 py-1.5 font-mono text-code text-foreground placeholder:text-muted-foreground transition-colors duration-150 hover:border-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
            placeholder="PLAN.md"
          />
        </div>

        <div
          className="flex items-center gap-1 rounded-md border border-border bg-card p-1"
          role="group"
          aria-label="Document view"
        >
          <button
            type="button"
            aria-pressed={draft.view === 'preview'}
            onClick={() => onDraftChange((current) => ({ ...current, view: 'preview' }))}
            className={
              draft.view === 'preview'
                ? 'flex-1 rounded px-2 py-1 text-ui font-medium text-foreground bg-muted focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring'
                : 'flex-1 rounded px-2 py-1 text-ui text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring'
            }
          >
            Preview
          </button>
          <button
            type="button"
            aria-pressed={draft.view === 'edit'}
            onClick={() => onDraftChange((current) => ({ ...current, view: 'edit' }))}
            className={
              draft.view === 'edit'
                ? 'flex-1 rounded px-2 py-1 text-ui font-medium text-foreground bg-muted focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring'
                : 'flex-1 rounded px-2 py-1 text-ui text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring'
            }
          >
            Edit
          </button>
        </div>

        {draft.view === 'edit' ? (
          <Textarea
            value={draft.content}
            onChange={(event) =>
              onDraftChange((current) => ({ ...current, content: event.target.value }))
            }
            dir="auto"
            aria-label="Document content"
            rows={16}
            className="min-h-[320px] resize-y font-mono text-code"
            placeholder="Write Markdown here…"
          />
        ) : (
          <div className="min-h-[240px] rounded-md border border-border bg-background p-3">
            {hasContent ? (
              <MarkdownText text={draft.content} className="text-body text-foreground" />
            ) : (
              <p className="text-ui text-muted-foreground">
                Click Send to Document on any reply or code block, or switch to Edit to write
                Markdown.
              </p>
            )}
          </div>
        )}

        <div className="flex flex-wrap items-center gap-2 border-t border-border pt-3">
          <button
            type="button"
            disabled={!hasContent}
            onClick={() => void handleCopy()}
            className="rounded-md border border-border bg-card px-2.5 py-1.5 text-ui text-foreground transition-colors duration-150 hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:border-border disabled:bg-transparent disabled:text-muted-foreground"
          >
            <span aria-live="polite">
              {copyFailed ? 'Copy failed' : copied ? 'Copied ✓' : 'Copy'}
            </span>
          </button>
          <button
            type="button"
            disabled={!hasContent}
            onClick={() =>
              downloadMarkdownFile(sanitizeMarkdownFilename(draft.filename), draft.content)
            }
            className="rounded-md border border-muted-foreground bg-muted px-2.5 py-1.5 text-ui text-foreground transition-colors duration-150 hover:border-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:border-border disabled:bg-transparent disabled:text-muted-foreground"
          >
            Export .md
          </button>
          <button
            type="button"
            disabled={!hasContent}
            onClick={() => onDraftChange((current) => ({ ...current, content: '' }))}
            className="ms-auto rounded-md border border-border bg-card px-2.5 py-1.5 text-ui text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:border-border disabled:bg-transparent disabled:text-muted-foreground"
          >
            Clear
          </button>
        </div>
      </div>
    </SlideOverDrawer>
  );
}
