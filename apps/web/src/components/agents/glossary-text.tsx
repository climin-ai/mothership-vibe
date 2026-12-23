import { Fragment, useMemo } from 'react';
import { Tooltip } from '@/components/motion/tooltip';
import { GLOSSARY, glossaryTerm } from '@/lib/glossary';
import { cn } from '@/lib/utils';

/** VB-9: one jargon word with the shared VB-1 plain-language tooltip. */
export function GlossaryTerm({ term, className }: { term: string; className?: string }) {
  const explanation = glossaryTerm(term);
  if (!explanation) return <span className={className}>{term}</span>;
  return (
    <Tooltip content={explanation} side="top">
      <span
        tabIndex={0}
        data-glossary-term={term.toLowerCase()}
        className={cn(
          'cursor-help border-b border-dashed border-border-strong focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
          className,
        )}
      >
        {term}
      </span>
    </Tooltip>
  );
}

function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

const GLOSSARY_PATTERN = new RegExp(
  `\\b(${Object.keys(GLOSSARY)
    .sort((a, b) => b.length - a.length)
    .map(escapeRegExp)
    .join('|')})\\b`,
  'gi',
);

/**
 * VB-9: render prose with the shared glossary terms as tooltips. Non-terms
 * stay plain text; matching is case-insensitive and whole-word.
 */
export function GlossaryText({ text, className }: { text: string; className?: string }) {
  const pieces = useMemo(() => text.split(GLOSSARY_PATTERN), [text]);
  if (pieces.length <= 1) return <>{text}</>;
  return (
    <>
      {pieces.map((piece, index) =>
        index % 2 === 1 ? (
          <GlossaryTerm key={`g-${index}`} term={piece} className={className} />
        ) : (
          <Fragment key={`t-${index}`}>{piece}</Fragment>
        ),
      )}
    </>
  );
}
