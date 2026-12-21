import { Fragment, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { copyTextToClipboard } from '@/lib/clipboard';
import { tokenizeCode, tokenClass } from '@/lib/code-highlight';
import { usePreferences } from '@/lib/preferences';
import { cn } from '@/lib/utils';
import {
  parseMarkdown,
  type MarkdownAlign,
  type MarkdownBlock,
  type MarkdownInline,
} from '@/lib/markdown';

/**
 * R2: safe, zero-dependency Markdown for assistant narrative.
 *
 * Raw HTML is never interpreted — every text node is rendered by React, so a
 * `<script>` in model output stays escaped text. Wide tables and code blocks
 * scroll inside their own containers so the page never overflows on mobile.
 */
export function MarkdownText({
  text,
  className,
  streaming = false,
  onSendToDocument,
}: {
  text: string;
  className?: string;
  streaming?: boolean;
  onSendToDocument?: (markdown: string) => void;
}) {
  const blocks = useMemo(() => parseMarkdown(text), [text]);

  return (
    <div className={cn('flex min-w-0 max-w-full flex-col gap-2 text-start', className)}>
      {blocks.map((block, index) => (
        <MarkdownBlockView
          key={`block-${index}`}
          block={block}
          index={index}
          streaming={streaming && index === blocks.length - 1}
          onSendToDocument={onSendToDocument}
        />
      ))}
    </div>
  );
}

function MarkdownBlockView({
  block,
  index,
  streaming = false,
  onSendToDocument,
}: {
  block: MarkdownBlock;
  index: number;
  streaming?: boolean;
  onSendToDocument?: (markdown: string) => void;
}) {
  const prefix = `b${index}`;

  switch (block.type) {
    case 'heading': {
      const className =
        block.level === 1
          ? 'text-title font-semibold text-foreground'
          : block.level === 2
            ? 'text-ui font-medium text-foreground'
            : 'text-body font-medium text-foreground';
      if (block.level === 1) {
        return <h1 className={className}>{renderInline(block.children, `${prefix}-h`)}</h1>;
      }
      if (block.level === 2) {
        return <h2 className={className}>{renderInline(block.children, `${prefix}-h`)}</h2>;
      }
      return <h3 className={className}>{renderInline(block.children, `${prefix}-h`)}</h3>;
    }

    case 'paragraph':
      return (
        <p className="whitespace-pre-wrap break-words text-body text-foreground">
          {renderInline(block.children, `${prefix}-p`)}
        </p>
      );

    case 'code':
      return (
        <CodeBlock
          language={block.language}
          code={block.code}
          streaming={streaming}
          onSendToDocument={onSendToDocument}
        />
      );

    case 'list': {
      const className = cn(
        'flex list-inside flex-col gap-1 ps-5 text-body text-foreground',
        block.ordered ? 'list-decimal' : 'list-disc',
      );
      const items = block.items.map((item, itemIndex) => (
        <li key={`${prefix}-li-${itemIndex}`} className="break-words">
          {renderInline(item, `${prefix}-li-${itemIndex}`)}
        </li>
      ));
      return block.ordered ? (
        <ol className={className}>{items}</ol>
      ) : (
        <ul className={className}>{items}</ul>
      );
    }

    case 'hr':
      return <hr className="border-border" />;

    case 'table':
      return (
        <div className="max-w-full overflow-x-auto">
          <table className="min-w-full border-collapse text-start text-code">
            <thead>
              <tr>
                {block.headers.map((cell, cellIndex) => (
                  <th
                    key={`${prefix}-th-${cellIndex}`}
                    className={cn(
                      'whitespace-nowrap border border-border bg-muted px-2 py-1 text-start font-medium text-foreground',
                      alignClass(block.align[cellIndex]),
                    )}
                  >
                    {renderInline(cell, `${prefix}-th-${cellIndex}`)}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {block.rows.map((row, rowIndex) => (
                <tr key={`${prefix}-tr-${rowIndex}`}>
                  {row.map((cell, cellIndex) => (
                    <td
                      key={`${prefix}-td-${rowIndex}-${cellIndex}`}
                      className={cn(
                        'whitespace-nowrap border border-border px-2 py-1 align-top text-foreground',
                        alignClass(block.align[cellIndex]),
                      )}
                    >
                      {renderInline(cell, `${prefix}-td-${rowIndex}-${cellIndex}`)}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      );
  }
}

function alignClass(align: MarkdownAlign | undefined): string {
  if (align === 'center') return 'text-center';
  if (align === 'end') return 'text-end';
  return 'text-start';
}

function renderInline(nodes: MarkdownInline[], keyPrefix: string): ReactNode[] {
  return nodes.map((node, index) => {
    const key = `${keyPrefix}-${index}`;

    if (node.type === 'text') {
      return <Fragment key={key}>{node.text}</Fragment>;
    }
    if (node.type === 'bold') {
      return (
        <strong key={key} className="font-semibold text-foreground">
          {renderInline(node.children, key)}
        </strong>
      );
    }
    if (node.type === 'italic') {
      return (
        <em key={key} className="italic">
          {renderInline(node.children, key)}
        </em>
      );
    }
    return (
      <code
        key={key}
        className="break-all rounded-sm border border-border bg-muted px-1 py-0.5 font-mono text-code text-foreground"
      >
        {node.text}
      </code>
    );
  });
}

const STREAM_HIGHLIGHT_LINE_LIMIT = 100;

function CodeBlock({
  language,
  code,
  streaming = false,
  onSendToDocument,
}: {
  language: string | null;
  code: string;
  streaming?: boolean;
  onSendToDocument?: (markdown: string) => void;
}) {
  const preferences = usePreferences();
  // Defer expensive syntax tokenization for large live-streaming code blocks
  // so active token bursts never block the UI thread; full highlighting runs
  // immediately once the block settles.
  const deferHighlight = streaming && code.split('\n').length > STREAM_HIGHLIGHT_LINE_LIMIT;
  const lines = useMemo(
    () =>
      deferHighlight
        ? code.split('\n').map((text, idx) => ({
            number: idx + 1,
            tokens: text ? [{ kind: 'plain' as const, text }] : [],
          }))
        : tokenizeCode(code, language),
    [code, language, deferHighlight],
  );
  const [copied, setCopied] = useState(false);
  const [copyFailed, setCopyFailed] = useState(false);
  const copyLabel = copied ? 'Copied' : 'Copy';
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(() => {
    return () => {
      if (timerRef.current) clearTimeout(timerRef.current);
    };
  }, []);

  async function handleCopy(): Promise<void> {
    const ok = await copyTextToClipboard(code);

    setCopied(ok);
    setCopyFailed(!ok);
    if (timerRef.current) clearTimeout(timerRef.current);
    timerRef.current = setTimeout(() => {
      setCopied(false);
      setCopyFailed(false);
      timerRef.current = null;
    }, 1500);
  }

  return (
    <div className="max-w-full overflow-hidden rounded-md border border-border bg-background">
      <div className="flex items-center justify-between gap-2 border-b border-border px-3 py-1.5">
        <span className="rounded border border-border bg-muted px-1.5 py-0.5 font-mono text-micro text-muted-foreground">
          {language ?? 'code'}
        </span>
        <div className="flex items-center gap-1.5">
          {onSendToDocument ? (
            <button
              type="button"
              onClick={() => onSendToDocument(code)}
              className="rounded-md border border-border bg-card px-2 py-1 text-micro text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
            >
              Send to Document
            </button>
          ) : null}
          <button
            type="button"
            aria-label="Copy code"
            onClick={() => void handleCopy()}
            className="rounded-md border border-border bg-card px-2 py-1 text-micro text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
          >
            <span aria-live="polite">{copyFailed ? 'Copy failed' : copyLabel}</span>
          </button>
        </div>
      </div>
      <pre
        className={cn(
          'max-w-full overflow-x-auto bg-background p-3 font-mono text-code text-foreground',
          preferences.wrapCodeBlocks && 'whitespace-pre-wrap break-words',
        )}
      >
        <code className="block">
          {lines.map((line) => (
            <span key={line.number} className="flex min-w-0">
              <span
                aria-hidden="true"
                className="me-3 inline-block w-8 shrink-0 select-none text-end text-muted-foreground"
              >
                {line.number}
              </span>
              <span
                className={cn(
                  'min-w-0 flex-1',
                  preferences.wrapCodeBlocks ? 'whitespace-pre-wrap break-words' : 'whitespace-pre',
                )}
              >
                {line.tokens.length === 0
                  ? '\u00A0'
                  : line.tokens.map((token, tokenIndex) => (
                      <span key={tokenIndex} className={tokenClass(token.kind)}>
                        {token.text}
                      </span>
                    ))}
              </span>
            </span>
          ))}
        </code>
      </pre>
    </div>
  );
}
