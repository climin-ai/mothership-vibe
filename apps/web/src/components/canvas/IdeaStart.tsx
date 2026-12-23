import { useState, type FormEvent } from 'react';
import { Sparkles } from '@neaticons/react';
import { Button } from '@/components/ui/button';
import { Spinner } from '@/components/ui/spinner';
import { Textarea } from '@/components/ui/textarea';
import { buildIdeaInterviewPrompt } from '@/lib/idea-start';

export interface IdeaStartProps {
  /** Sends the interview prompt as the first Vibe turn. */
  onSubmit: (prompt: string) => void;
  disabled?: boolean;
  streaming?: boolean;
  workspaceName?: string;
  className?: string;
}

/**
 * VB-4 "New idea" start screen for an empty Vibe session: one sentence in,
 * then the agent interviews Sam with up to five ask_user quick-reply questions
 * and proposes a plan.
 */
export function IdeaStart({
  onSubmit,
  disabled = false,
  streaming = false,
  workspaceName,
  className,
}: IdeaStartProps) {
  const [idea, setIdea] = useState('');
  const canSubmit = idea.trim().length > 0 && !disabled && !streaming;

  function handleSubmit(event: FormEvent<HTMLFormElement>): void {
    event.preventDefault();
    if (!canSubmit) return;
    const prompt = buildIdeaInterviewPrompt(idea);
    setIdea('');
    onSubmit(prompt);
  }

  return (
    <div className={className ?? 'mx-auto w-full min-w-0 px-6 py-10 sm:px-8'}>
      <section
        data-idea-start
        aria-label="New idea"
        className="mx-auto flex w-full max-w-xl flex-col gap-4 rounded-xl border border-border bg-card p-5 text-start shadow-highlight"
      >
        <div className="flex items-start gap-3">
          <span
            aria-hidden="true"
            className="mt-0.5 grid size-8 shrink-0 place-items-center rounded-lg border border-primary-border bg-primary-surface text-primary-text"
          >
            <Sparkles className="size-4" />
          </span>
          <div className="min-w-0">
            <h1 className="text-title text-foreground">New idea</h1>
            <p className="mt-1 text-body text-muted-foreground">
              Describe what you want to build in one sentence
              {workspaceName ? ` in ${workspaceName}` : ''}. The agent asks a few short
              multiple-choice questions, then proposes a plan you approve before anything is
              written.
            </p>
          </div>
        </div>

        <form className="flex flex-col gap-3" onSubmit={handleSubmit}>
          <label htmlFor="idea-start-input" className="text-micro text-muted-foreground">
            Your idea
          </label>
          <Textarea
            id="idea-start-input"
            value={idea}
            onChange={(event) => setIdea(event.target.value)}
            placeholder="e.g. A small habit tracker for our running club, with a simple weekly dashboard"
            maxLength={2000}
            rows={3}
            disabled={disabled || streaming}
            autoFocus
            className="min-h-20"
          />
          <ul className="flex flex-wrap gap-1.5 text-micro text-muted-foreground">
            <li className="rounded border border-border bg-background px-2 py-0.5">
              Who it is for
            </li>
            <li className="rounded border border-border bg-background px-2 py-0.5">
              What it must do
            </li>
            <li className="rounded border border-border bg-background px-2 py-0.5">
              Any look in mind
            </li>
          </ul>
          <div className="flex flex-wrap items-center gap-2">
            <Button type="submit" disabled={!canSubmit} data-start-interview>
              {streaming ? (
                <Spinner aria-hidden="true" className="size-3.5" />
              ) : (
                <Sparkles aria-hidden="true" className="size-4" />
              )}
              <span>{streaming ? 'Starting interview…' : 'Start interview'}</span>
            </Button>
            <span className="text-micro text-muted-foreground">
              Up to five quick questions, then a step-by-step PLAN.md.
            </span>
          </div>
        </form>
      </section>
    </div>
  );
}
