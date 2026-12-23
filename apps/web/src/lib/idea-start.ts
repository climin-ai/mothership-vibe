/**
 * VB-4 idea-to-plan prompts. The New idea screen sends the interview prompt;
 * after the user approves the structured plan, a build turn writes PLAN.md in
 * the exact /next format.
 */
export function buildIdeaInterviewPrompt(idea: string): string {
  const cleaned = idea.trim();
  return [
    `I have a new idea: ${cleaned}`,
    '',
    'Interview me first with ask_user — up to five short multiple-choice questions in total (batch at most four per call). Ask who it is for, what it must do, and any look or style in mind. Use plain words and quick-reply options with your recommended option first.',
    'After my answers, propose the structured plan; keep every slice small enough for about one to two hours of work.',
    'Do not change any files yet. After I approve the plan, you will write PLAN.md in the exact /next format.',
  ].join('\n');
}

/** The build-turn prompt that turns an approved plan into PLAN.md. */
export function buildPlanMdPrompt(): string {
  return [
    'The plan is approved. Write PLAN.md in the project root now in the exact /next format:',
    '- A short `# <plan title>` heading.',
    '- `## Phase ...` headings for groups of work.',
    '- Top-level slices at column 0: `- [ ] **<short slice title>** · Deps: —`, sized for roughly one to two hours each, in build order.',
    '- Under every slice, indent lines: `- Build: ...`, `- Files: ...`, and `- Verify: <a runnable check command>`.',
    'Use the approved plan and the project’s real files and commands. Do not start building any slice yet.',
  ].join('\n');
}
