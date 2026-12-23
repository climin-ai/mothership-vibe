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
  api: 'A set of rules for how two programs talk to each other.',
  function:
    'A named block of instructions — you give it something and it gives an answer back.',
  variable: 'A labelled box that holds a value so the program can reuse it later.',
  component:
    'A reusable piece of the screen, like a button or a card, built from smaller pieces.',
  framework: 'A ready-made skeleton that a project plugs its own code into.',
  library: 'A bundle of ready-made code you can call instead of writing it yourself.',
  repository: 'The folder that holds your project and its full history.',
  'pull request':
    'A proposed change you share so someone (or a review check) can look it over before it is merged.',
  merge: 'Combining another line of work back into the main one.',
  'environment variable':
    'A setting kept outside the code, often used for secrets or machine-specific values.',
  cache: 'A store of recent results kept so the app does not repeat slow work.',
  async:
    'Work that can happen in the background while the rest of the program keeps going.',
  server: 'A program that waits for requests and answers them.',
  client: 'The part of an app that the person sees and uses.',
  database: 'An organised store of information that the app can look things up in.',
  route: 'A rule that says which part of the app answers a particular address.',
  token: 'A short pass-phrase a program shows to prove who it is.',
  import: 'Bringing code or data in from another file or package.',
  test: 'A small automatic check that says whether the code still behaves correctly.',
  deploy: 'Putting a finished app somewhere other people can use it.',
  error: 'A message saying something went wrong, usually with a clue about where.',
  bug: 'A mistake in the code that makes it behave differently from what was intended.',
  log: 'A running diary of messages an app prints while it works.',
};

/** Terms keyed lowercase for lookup inside prose (first match wins). */
export function glossaryTerm(word: string): string | undefined {
  return GLOSSARY[word.trim().toLowerCase()];
}
