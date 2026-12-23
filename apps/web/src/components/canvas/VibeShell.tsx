import type { ReactNode } from 'react';
import {
  Check,
  ChevronRight,
  Code,
  Eye,
  GitBranch,
  Lightbulb,
  List,
  Package,
  Send,
} from '@neaticons/react';
import { Button } from '@/components/ui/button';
import { cn } from '@/lib/utils';

/**
 * VB-0: the Vibe shell's guided stepper (vibe.md — Idea, Plan, Build,
 * Preview, Ship) with the "Open in Code mode" escape hatch. The current step
 * derives from the session's own state (first prompt, plan approval, mode);
 * Preview opens the inspector's live preview (VB-3) and Ship stays upcoming
 * until VB-5 lands.
 */
export type VibeStep = 'idea' | 'plan' | 'build' | 'preview' | 'ship';

export function currentVibeStep(input: {
  hasMessages: boolean;
  mode: string;
  planApproved: boolean;
}): VibeStep {
  if (!input.hasMessages) return 'idea';
  if (input.mode === 'build') return 'build';
  return 'plan';
}

const STEP_META: Record<
  Exclude<VibeStep, 'ship'>,
  { label: string; detail: string; icon: typeof Lightbulb }
> = {
  idea: { label: 'Idea', detail: 'Describe what you want', icon: Lightbulb },
  plan: { label: 'Plan', detail: 'Approve the plan before any change', icon: List },
  build: { label: 'Build', detail: 'The approved plan is built step by step', icon: Package },
  preview: { label: 'Preview', detail: 'See your app running in the inspector', icon: Eye },
};

export interface VibeShellProps {
  step: VibeStep;
  planApproved: boolean;
  streaming: boolean;
  /** Approves the plan and moves to Build (Go: POST /sessions/{id}/plan/approve). */
  onApprovePlan: () => void;
  onOpenInCode: () => void;
  /** VB-3: the inspector Preview tab is open / running. */
  previewActive?: boolean;
  /** VB-3: opens the inspector Preview tab (where Run app lives). */
  onOpenPreview?: () => void;
  /** VB-4: PLAN.md checklist + progress rendered under the steps. */
  children?: ReactNode;
  showDetails: boolean;
  onShowDetailsChange: (show: boolean) => void;
  /** C3: the workspace is not a git repo — offer `git init` with consent. */
  gitOffer?: {
    workspaceName: string;
    busy?: boolean;
    /** Runs `git init` — only ever on this button's consent. */
    onInit: () => void;
    /** Declines for this visit. */
    onDismiss: () => void;
  } | null;
  className?: string;
}

export function VibeShell({
  step,
  planApproved,
  streaming,
  onApprovePlan,
  onOpenInCode,
  previewActive = false,
  onOpenPreview,
  children,
  showDetails,
  onShowDetailsChange,
  gitOffer = null,
  className,
}: VibeShellProps) {
  const steps: Array<{
    key: VibeStep;
    label: string;
    detail: string;
    icon: typeof Lightbulb;
    state: 'done' | 'active' | 'todo' | 'later';
  }> = [
    (() => {
      const meta = STEP_META.idea;
      return {
        key: 'idea' as const,
        label: meta.label,
        detail: meta.detail,
        icon: meta.icon,
        state: step === 'idea' ? ('active' as const) : ('done' as const),
      };
    })(),
    (() => {
      const meta = STEP_META.plan;
      return {
        key: 'plan' as const,
        label: meta.label,
        detail: meta.detail,
        icon: meta.icon,
        state:
          step === 'plan'
            ? ('active' as const)
            : step === 'idea'
              ? ('todo' as const)
              : ('done' as const),
      };
    })(),
    (() => {
      const meta = STEP_META.build;
      return {
        key: 'build' as const,
        label: meta.label,
        detail: meta.detail,
        icon: meta.icon,
        state: step === 'build' ? ('active' as const) : ('todo' as const),
      };
    })(),
    (() => {
      const meta = STEP_META.preview;
      return {
        key: 'preview' as const,
        label: meta.label,
        detail: previewActive ? 'Your app is running in the inspector' : meta.detail,
        icon: meta.icon,
        state: previewActive || step === 'preview' ? ('active' as const) : ('todo' as const),
      };
    })(),
    {
      key: 'ship',
      label: 'Ship',
      detail: 'Safety review before anything leaves',
      icon: Send,
      state: 'later',
    },
  ];

  return (
    <aside
      data-vibe-shell
      aria-label="Vibe steps"
      className={cn('flex w-full min-w-0 flex-col gap-3', className)}
    >
      <ol className="flex flex-col gap-1.5">
        {steps.map((entry) => {
          const rowClass = cn(
            'flex w-full items-start gap-2.5 rounded-md border px-3 py-2 text-start',
            entry.state === 'active'
              ? 'border-primary-border bg-primary-surface'
              : 'border-border bg-card',
            entry.state === 'later' && 'opacity-60',
          );
          const content = (
            <>
              <span
                aria-hidden="true"
                className={cn(
                  'mt-0.5 grid size-5 shrink-0 place-items-center rounded-full border text-[10px] font-medium',
                  entry.state === 'done' && 'border-success-border bg-success-bg text-success-text',
                  entry.state === 'active' &&
                    'border-primary-border bg-primary text-primary-foreground',
                  entry.state === 'todo' && 'border-border bg-muted text-muted-foreground',
                  entry.state === 'later' && 'border-border bg-muted text-muted-foreground',
                )}
              >
                {entry.state === 'done' ? (
                  <Check className="size-3" />
                ) : (
                  <entry.icon className="size-3" />
                )}
              </span>
              <span className="min-w-0 flex-1">
                <span className="flex items-center gap-1.5 text-ui font-medium text-foreground">
                  {entry.label}
                  {entry.key === 'plan' && planApproved ? (
                    <span className="rounded border border-success-border bg-success-bg px-1.5 py-px text-micro font-normal text-success-text">
                      Approved
                    </span>
                  ) : null}
                  {entry.state === 'later' ? (
                    <span className="rounded border border-border bg-muted px-1.5 py-px text-micro font-normal text-muted-foreground">
                      Coming soon
                    </span>
                  ) : null}
                </span>
                <span className="block truncate text-micro text-muted-foreground">
                  {entry.detail}
                </span>
              </span>
            </>
          );
          const interactive = entry.key === 'preview' && Boolean(onOpenPreview);
          return (
            <li
              key={entry.key}
              aria-current={entry.state === 'active' ? 'step' : undefined}
            >
              {interactive ? (
                <button
                  type="button"
                  onClick={onOpenPreview}
                  className={cn(
                    rowClass,
                    'transition-colors duration-150 hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
                  )}
                >
                  {content}
                </button>
              ) : (
                <div className={rowClass}>{content}</div>
              )}
            </li>
          );
        })}
      </ol>

      {children ? <div className="border-t border-border pt-3">{children}</div> : null}

      <div className="flex flex-col gap-2">
        {gitOffer ? (
          <div
            data-git-init-offer
            role="status"
            className="rounded-md border border-warning-border bg-warning-bg p-3"
          >
            <p className="flex items-center gap-1.5 text-ui font-medium text-warning-text">
              <GitBranch aria-hidden="true" className="size-3.5 shrink-0" />
              <span>Set up git for {gitOffer.workspaceName}?</span>
            </p>
            <p className="mt-1 text-micro text-muted-foreground">
              Snapshots and checkpoints (your undo) depend on git. This runs{' '}
              <span className="font-mono text-code">git init</span> in the folder — nothing else.
            </p>
            <div className="mt-2 flex gap-2">
              <Button type="button" size="xs" disabled={gitOffer.busy} onClick={gitOffer.onInit}>
                {gitOffer.busy ? 'Initializing…' : 'Initialize git'}
              </Button>
              <Button
                type="button"
                variant="outline"
                size="xs"
                disabled={gitOffer.busy}
                onClick={gitOffer.onDismiss}
              >
                Not now
              </Button>
            </div>
          </div>
        ) : null}
        {step === 'plan' && !planApproved ? (
          <Button type="button" size="sm" disabled={streaming} onClick={onApprovePlan}>
            <Check aria-hidden="true" className="size-4" />
            <span>Approve plan &amp; build</span>
          </Button>
        ) : null}
        <button
          type="button"
          onClick={onOpenInCode}
          className="flex items-center gap-1.5 rounded-md px-2 py-1.5 text-start text-ui text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
        >
          <Code aria-hidden="true" className="size-3.5 shrink-0" />
          <span className="min-w-0 flex-1">Open in Code mode</span>
          <ChevronRight aria-hidden="true" className="size-3.5 shrink-0" />
        </button>
        <label className="flex items-center gap-1.5 px-2 text-micro text-muted-foreground">
          <input
            type="checkbox"
            checked={showDetails}
            onChange={(event) => onShowDetailsChange(event.target.checked)}
            className="h-3.5 w-3.5 accent-[var(--primary)]"
          />
          <span>Show details</span>
        </label>
      </div>
    </aside>
  );
}
