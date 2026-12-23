import { Fragment, useMemo, type ReactNode } from 'react';
import { CodeBlock as BeuiCodeBlock, type CodeBlockStatus } from '@/components/agents/code-block';
import { fenceLanguage } from '@/lib/code-language';
import { GlossaryText } from '@/components/agents/glossary-text';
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
  glossary = false,
}: {
  text: string;
  className?: string;
  streaming?: boolean;
  onSendToDocument?: (markdown: string) => void;
  /** VB-9: wrap shared glossary terms in tooltips (Vibe explanations). */
  glossary?: boolean;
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
          glossary={glossary}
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
  glossary = false,
}: {
  block: MarkdownBlock;
  index: number;
  streaming?: boolean;
  onSendToDocument?: (markdown: string) => void;
  glossary?: boolean;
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
        return <h1 className={className}>{renderInline(block.children, `${prefix}-h`, glossary)}</h1>;
      }
      if (block.level === 2) {
        return <h2 className={className}>{renderInline(block.children, `${prefix}-h`, glossary)}</h2>;
      }
      return <h3 className={className}>{renderInline(block.children, `${prefix}-h`, glossary)}</h3>;
    }

    case 'paragraph':
      return (
        <p className="whitespace-pre-wrap break-words text-body text-foreground">
          {renderInline(block.children, `${prefix}-p`, glossary)}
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
          {renderInline(item, `${prefix}-li-${itemIndex}`, glossary)}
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
                    {renderInline(cell, `${prefix}-th-${cellIndex}`, glossary)}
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
                      {renderInline(cell, `${prefix}-td-${rowIndex}-${cellIndex}`, glossary)}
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

function renderInline(nodes: MarkdownInline[], keyPrefix: string, glossary = false): ReactNode[] {
  return nodes.map((node, index) => {
    const key = `${keyPrefix}-${index}`;

    if (node.type === 'text') {
      return (
        <Fragment key={key}>
          {glossary ? <GlossaryText text={node.text} /> : node.text}
        </Fragment>
      );
    }
    if (node.type === 'bold') {
      return (
        <strong key={key} className="font-semibold text-foreground">
          {renderInline(node.children, key, glossary)}
        </strong>
      );
    }
    if (node.type === 'italic') {
      return (
        <em key={key} className="italic">
          {renderInline(node.children, key, glossary)}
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

/** beUI CodeBlock carrying the app's copy, wrap, deferred-highlight and
 * send-to-document behavior for fenced code in assistant Markdown. */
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
  // Defer syntax highlighting for large live-streaming code blocks so active
  // token bursts never block the UI thread; the block renders as plain text
  // and full highlighting runs once it settles (streaming flips off).
  const deferHighlight = streaming && code.split('\n').length > STREAM_HIGHLIGHT_LINE_LIMIT;
  const status: CodeBlockStatus = streaming ? 'streaming' : 'complete';

  return (
    <BeuiCodeBlock
      code={code}
      language={deferHighlight ? 'text' : fenceLanguage(language)}
      filename={language ?? undefined}
      status={status}
      wrap={preferences.wrapCodeBlocks}
      maxHeight={560}
      actions={
        onSendToDocument ? (
          <button
            type="button"
            onClick={() => onSendToDocument(code)}
            className="rounded-md border border-border bg-card px-2 py-1 text-micro text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
          >
            Send to Document
          </button>
        ) : undefined
      }
    />
  );
}
