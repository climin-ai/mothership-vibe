import { useCallback, useEffect, useRef, useState } from 'react';

export const DOCUMENT_PRESETS = ['PLAN.md', 'AGENTS.md', 'README.md', 'NOTES.md'] as const;
export type DocumentPreset = (typeof DOCUMENT_PRESETS)[number];
export type DocumentView = 'preview' | 'edit';

export interface DocumentDraft {
  filename: string;
  content: string;
  view: DocumentView;
}

export const DEFAULT_DOCUMENT_DRAFT: DocumentDraft = {
  filename: 'PLAN.md',
  content: '',
  view: 'preview',
};

/** Keep download filenames single-segment, bounded and always Markdown. */
export function sanitizeMarkdownFilename(input: string, fallback = 'document.md'): string {
  const base = (input ?? '').trim().split(/[\\/]/).pop() ?? '';
  const withoutControlChars = Array.from(base)
    .filter((character) => {
      const code = character.codePointAt(0) ?? 0;
      return code >= 0x20 && code !== 0x7f;
    })
    .join('');
  const cleaned = withoutControlChars
    .replace(/[<>:"|?*]/g, '-')
    .replace(/\s+/g, ' ')
    .replace(/^\.+/, '')
    .trim();
  let name = cleaned.length > 0 ? cleaned : fallback;
  if (!/\.md$/i.test(name)) name = `${name}.md`;
  return name.slice(0, 120);
}

export function documentDraftStorageKey(sessionId: string | null | undefined): string {
  return `mothership.documentDraft.${sessionId || 'global'}`;
}

export function loadDocumentDraft(sessionId: string | null | undefined): DocumentDraft {
  const fallback = { ...DEFAULT_DOCUMENT_DRAFT };
  if (typeof window === 'undefined') return fallback;

  try {
    const raw = window.localStorage.getItem(documentDraftStorageKey(sessionId));
    if (!raw) return fallback;
    const parsed = JSON.parse(raw) as Partial<DocumentDraft>;
    return {
      filename:
        typeof parsed.filename === 'string' && parsed.filename.trim().length > 0
          ? sanitizeMarkdownFilename(parsed.filename)
          : fallback.filename,
      content: typeof parsed.content === 'string' ? parsed.content : '',
      view: parsed.view === 'edit' ? 'edit' : 'preview',
    };
  } catch {
    return fallback;
  }
}

export function saveDocumentDraft(
  sessionId: string | null | undefined,
  draft: DocumentDraft,
): void {
  if (typeof window === 'undefined') return;

  try {
    window.localStorage.setItem(
      documentDraftStorageKey(sessionId),
      JSON.stringify({
        filename: sanitizeMarkdownFilename(draft.filename),
        content: draft.content,
        view: draft.view === 'edit' ? 'edit' : 'preview',
      }),
    );
  } catch {
    // Quota or unavailable storage must never break the document canvas.
  }
}

/** Per-session document draft with guarded localStorage persistence. */
export function useDocumentDraft(sessionId: string | null | undefined): {
  draft: DocumentDraft;
  setDraft: (next: DocumentDraft | ((current: DocumentDraft) => DocumentDraft)) => void;
} {
  const [draft, setDraftState] = useState<DocumentDraft>(() => loadDocumentDraft(sessionId));
  const sessionRef = useRef(sessionId);

  useEffect(() => {
    if (sessionRef.current === sessionId) return;
    sessionRef.current = sessionId;
    setDraftState(loadDocumentDraft(sessionId));
  }, [sessionId]);

  const setDraft = useCallback(
    (next: DocumentDraft | ((current: DocumentDraft) => DocumentDraft)) => {
      setDraftState((current) => {
        const value = typeof next === 'function' ? next(current) : next;
        saveDocumentDraft(sessionRef.current, value);
        return value;
      });
    },
    [],
  );

  return { draft, setDraft };
}
