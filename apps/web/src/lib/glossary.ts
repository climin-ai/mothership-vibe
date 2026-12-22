/**
 * VB-1: plain-language glossary (vibe.md §6.10 item 6) — jargon words get a
 * one-line explanation, rendered as tooltips in Vibe mode. Plain words come
 * first in the copy; the technical detail is one hover away, never required.
 */
export const GLOSSARY: Record<string, string> = {
  commit:
    'A saved snapshot of your project at one moment. You can always go back to it.',
  branch:
    'A separate line of work, like a rough draft that does not change the original.',
  dependency:
    'Code other people wrote that your project uses (listed in package.json).',
  port:
    'A numbered door where an app listens — like :3000 in an address such as localhost:3000.',
  build: 'Turning your source files into the app that actually runs.',
  sandbox: 'A safety box: commands that can only touch approved places.',
  checkpoint: 'A save point before a change — restore it to undo everything since.',
  diff: 'A picture of what changed, line by line: additions in green, removals in red.',
  shell: 'The terminal — where text commands are run.',
};

/** Terms keyed lowercase for lookup inside prose (first match wins). */
export function glossaryTerm(word: string): string | undefined {
  return GLOSSARY[word.trim().toLowerCase()];
}
