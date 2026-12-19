import { useEffect, useId, useRef, useState, type ComponentType } from 'react';
import { ArrowLeft, ArrowRight, Close } from '@neaticons/react';
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Button } from '@/components/ui/button';
import { dismissWelcomeTour } from '@/lib/welcome-tour';
import { setPreferences } from '@/lib/preferences';
import { useEscapeKey } from '@/hooks/use-escape-key';

/**
 * G1 — first-login Welcome & Feature Tour.
 *
 * Five cards explain the deployed product honestly: self-hosted storage and
 * provider data flow, BYO providers + Nexus Auto, `/next` and file tools with
 * capability-aware command execution, diff review + PR shipping, and
 * attachments/images/themes. Each card has its own solid-token animated SVG;
 * motion is decorative, aria-hidden, and disabled under reduced motion.
 */
const STEPS: Array<{ title: string; body: string; Graphic: ComponentType }> = [
  {
    title: 'Welcome to Mothership Vibe',
    body: 'Mothership Vibe is a private AI coding workspace that runs on your computer. Your folders, API keys, and GitHub access tokens stay on this machine. Only the code and attachments you send are shared with the AI provider you choose.',
    Graphic: WelcomeGraphic,
  },
  {
    title: 'Connect Your AI Provider',
    body: 'Connect Fireworks Nexus, Climin AI Gateway, or another AI service with its own API URL. See how fast replies arrive and choose how much thinking the model does for each session.',
    Graphic: ProviderGraphic,
  },
  {
    title: 'Run Tasks & Mention Files',
    body: 'Use /next to run the next task in PLAN.md, and type @ to reference a file. When commands are allowed, they run in a separate sandbox with the limits set for this app and session.',
    Graphic: TasksGraphic,
  },
  {
    title: 'Review Changes & Open Pull Requests',
    body: 'Review a live diff before you commit. Commit & Open PR sends exactly what you reviewed, and every pull request you open appears in the pull request list.',
    Graphic: ReviewGraphic,
  },
  {
    title: 'Attachments, Images & Themes',
    body: 'Attach text and image files. If a model cannot read images, the app tells you instead of failing. Copy code blocks with one click, and switch between accessible Dark and Light themes.',
    Graphic: AttachmentsGraphic,
  },
];

function WelcomeGraphic() {
  return (
    <svg
      viewBox="0 0 240 180"
      className="tour-motion h-full w-full"
      aria-hidden="true"
      focusable="false"
    >
      <rect x="18" y="16" width="204" height="148" rx="14" className="fill-card stroke-border" />
      <path d="M36 36 H204 M36 144 H204" className="stroke-border" />
      <g className="tour-orbit">
        <circle
          cx="120"
          cy="90"
          r="58"
          className="stroke-border"
          strokeDasharray="3 8"
          fill="none"
        />
        <circle cx="120" cy="32" r="4" className="fill-primary-text" />
      </g>
      <rect
        x="70"
        y="50"
        width="86"
        height="78"
        rx="10"
        className="fill-muted stroke-muted-foreground"
        strokeWidth="1.5"
      />
      <rect x="82" y="62" width="62" height="14" rx="4" className="fill-card stroke-border" />
      <circle cx="92" cy="69" r="2.5" className="fill-success-text tour-pulse" />
      <path
        d="M102 69 H134"
        className="stroke-muted-foreground"
        strokeWidth="2"
        strokeLinecap="round"
      />
      <rect x="82" y="82" width="62" height="14" rx="4" className="fill-card stroke-border" />
      <circle cx="92" cy="89" r="2.5" className="fill-primary-text tour-pulse-delayed" />
      <path
        d="M102 89 H126"
        className="stroke-muted-foreground"
        strokeWidth="2"
        strokeLinecap="round"
      />
      <rect x="82" y="102" width="62" height="14" rx="4" className="fill-card stroke-border" />
      <circle cx="92" cy="109" r="2.5" className="fill-primary-text tour-pulse" />
      <path
        d="M102 109 H130"
        className="stroke-muted-foreground"
        strokeWidth="2"
        strokeLinecap="round"
      />
      <path d="M70 54 H156" className="stroke-primary-text tour-scan" strokeWidth="1.5" />
      <g className="tour-float">
        <path
          d="M154 94 L178 103 V121 C178 134 168 143 154 148 C140 143 130 134 130 121 V103 Z"
          className="fill-card stroke-primary-text"
          strokeWidth="1.5"
        />
        <path
          d="M146 121 L152 127 L163 113"
          className="stroke-success-text"
          strokeWidth="2"
          fill="none"
          strokeLinecap="round"
          strokeLinejoin="round"
        />
      </g>
      <circle cx="48" cy="52" r="4" className="fill-primary-text" />
      <circle cx="194" cy="132" r="4" className="fill-success-text" />
      <path d="M48 52 H70" className="stroke-border" strokeDasharray="2 4" />
      <path d="M178 128 C186 128 188 132 194 132" className="stroke-border" strokeDasharray="2 4" />
    </svg>
  );
}

function ProviderGraphic() {
  return (
    <svg
      viewBox="0 0 240 180"
      className="tour-motion h-full w-full"
      aria-hidden="true"
      focusable="false"
    >
      <rect x="18" y="16" width="204" height="148" rx="14" className="fill-card stroke-border" />
      <g fill="none" strokeLinecap="round">
        <path
          d="M74 52 C92 52 96 66 104 76"
          className="stroke-primary-text tour-flow"
          strokeWidth="1.5"
        />
        <path
          d="M166 52 C148 52 144 66 136 76"
          className="stroke-primary-text tour-flow"
          strokeWidth="1.5"
        />
        <path
          d="M74 128 C92 128 96 114 104 104"
          className="stroke-primary-text tour-flow"
          strokeWidth="1.5"
        />
        <path
          d="M166 128 C148 128 144 114 136 104"
          className="stroke-primary-text tour-flow"
          strokeWidth="1.5"
        />
      </g>
      <rect
        x="26"
        y="38"
        width="52"
        height="28"
        rx="8"
        className="fill-muted stroke-border"
        strokeWidth="1.5"
      />
      <circle cx="38" cy="52" r="3.5" className="fill-success-text tour-pulse" />
      <path
        d="M48 49 H68 M48 55 H62"
        className="stroke-muted-foreground"
        strokeWidth="2"
        strokeLinecap="round"
      />
      <rect
        x="162"
        y="38"
        width="52"
        height="28"
        rx="8"
        className="fill-muted stroke-border"
        strokeWidth="1.5"
      />
      <circle cx="174" cy="52" r="3.5" className="fill-primary-text tour-pulse-delayed" />
      <path
        d="M184 49 H204 M184 55 H198"
        className="stroke-muted-foreground"
        strokeWidth="2"
        strokeLinecap="round"
      />
      <rect
        x="26"
        y="114"
        width="52"
        height="28"
        rx="8"
        className="fill-muted stroke-border"
        strokeWidth="1.5"
      />
      <circle cx="38" cy="128" r="3.5" className="fill-primary-text tour-pulse-delayed" />
      <path
        d="M48 125 H68 M48 131 H62"
        className="stroke-muted-foreground"
        strokeWidth="2"
        strokeLinecap="round"
      />
      <rect
        x="162"
        y="114"
        width="52"
        height="28"
        rx="8"
        className="fill-muted stroke-border"
        strokeWidth="1.5"
      />
      <circle cx="174" cy="128" r="3.5" className="fill-warning-text tour-pulse" />
      <path
        d="M184 125 H204 M184 131 H198"
        className="stroke-muted-foreground"
        strokeWidth="2"
        strokeLinecap="round"
      />
      <rect
        x="92"
        y="62"
        width="56"
        height="56"
        rx="12"
        className="fill-primary-surface stroke-primary-border"
        strokeWidth="1.5"
      />
      <path
        d="M104 56 V62 M120 56 V62 M136 56 V62 M104 118 V124 M120 118 V124 M136 118 V124 M86 76 H92 M86 90 H92 M86 104 H92 M148 76 H154 M148 90 H154 M148 104 H154"
        className="stroke-primary-text"
        strokeWidth="2"
        strokeLinecap="round"
      />
      <path
        d="M120 76 L124 86 L134 90 L124 94 L120 104 L116 94 L106 90 L116 86 Z"
        className="fill-primary-text tour-pulse"
      />
    </svg>
  );
}

function TasksGraphic() {
  return (
    <svg
      viewBox="0 0 240 180"
      className="tour-motion h-full w-full"
      aria-hidden="true"
      focusable="false"
    >
      <rect x="18" y="16" width="204" height="148" rx="14" className="fill-card stroke-border" />
      <path
        d="M74 130 C64 130 62 122 70 114"
        className="stroke-primary-text tour-flow"
        strokeWidth="1.5"
        fill="none"
        strokeLinecap="round"
      />
      <path
        d="M166 44 C154 44 154 52 166 58"
        className="stroke-primary-text tour-flow"
        strokeWidth="1.5"
        fill="none"
        strokeLinecap="round"
      />
      <g className="tour-float">
        <rect
          x="72"
          y="24"
          width="96"
          height="132"
          rx="10"
          className="fill-card stroke-border"
          strokeWidth="1.5"
        />
        <rect x="84" y="38" width="46" height="6" rx="3" className="fill-muted-foreground" />
        <path d="M84 54 H156" className="stroke-border" strokeWidth="1" />
        <rect
          x="84"
          y="66"
          width="12"
          height="12"
          rx="3"
          className="fill-primary-surface stroke-primary-border"
          strokeWidth="1.5"
        />
        <path
          d="M87 72 L90 75 L95 68"
          className="stroke-primary-text"
          strokeWidth="2"
          fill="none"
          strokeLinecap="round"
          strokeLinejoin="round"
        />
        <path
          d="M104 72 H148"
          className="stroke-muted-foreground"
          strokeWidth="2"
          strokeLinecap="round"
        />
        <rect
          x="84"
          y="88"
          width="12"
          height="12"
          rx="3"
          className="fill-muted stroke-border"
          strokeWidth="1.5"
        />
        <path d="M104 94 H154" className="stroke-border" strokeWidth="2" strokeLinecap="round" />
        <rect
          x="84"
          y="110"
          width="12"
          height="12"
          rx="3"
          className="fill-muted stroke-border"
          strokeWidth="1.5"
        />
        <path d="M104 116 H140" className="stroke-border" strokeWidth="2" strokeLinecap="round" />
        <path d="M72 28 H168" className="stroke-primary-text tour-scan" strokeWidth="1.5" />
      </g>
      <g className="tour-float-delayed">
        <rect
          x="14"
          y="120"
          width="60"
          height="28"
          rx="9"
          className="fill-muted stroke-primary-border"
          strokeWidth="1.5"
        />
        <text
          x="44"
          y="138"
          textAnchor="middle"
          className="fill-primary-text font-mono"
          fontSize="11"
        >
          @file
        </text>
      </g>
      <g className="tour-float">
        <rect
          x="166"
          y="26"
          width="60"
          height="28"
          rx="9"
          className="fill-muted stroke-primary-border"
          strokeWidth="1.5"
        />
        <text
          x="196"
          y="44"
          textAnchor="middle"
          className="fill-primary-text font-mono"
          fontSize="11"
        >
          /next
        </text>
      </g>
    </svg>
  );
}

function ReviewGraphic() {
  return (
    <svg
      viewBox="0 0 240 180"
      className="tour-motion h-full w-full"
      aria-hidden="true"
      focusable="false"
    >
      <rect x="18" y="16" width="204" height="148" rx="14" className="fill-card stroke-border" />
      <rect
        x="18"
        y="28"
        width="116"
        height="112"
        rx="10"
        className="fill-card stroke-border"
        strokeWidth="1.5"
      />
      <rect x="30" y="42" width="52" height="6" rx="3" className="fill-muted-foreground" />
      <path d="M30 56 H122" className="stroke-border" strokeWidth="1" />
      <rect x="28" y="64" width="96" height="16" rx="4" className="fill-success-bg" />
      <path
        d="M36 72 H44 M40 68 V76"
        className="stroke-success-text"
        strokeWidth="2"
        strokeLinecap="round"
      />
      <path d="M50 72 H108" className="stroke-success-text" strokeWidth="2" strokeLinecap="round" />
      <rect x="28" y="86" width="96" height="16" rx="4" className="fill-primary-surface" />
      <path d="M36 94 H44" className="stroke-primary-text" strokeWidth="2" strokeLinecap="round" />
      <path d="M50 94 H98" className="stroke-primary-text" strokeWidth="2" strokeLinecap="round" />
      <path
        d="M34 114 H112 M34 122 H88"
        className="stroke-border"
        strokeWidth="2"
        strokeLinecap="round"
      />
      <path d="M30 150 H130" className="stroke-border" strokeWidth="1.5" />
      <circle cx="42" cy="150" r="4" className="fill-primary-text tour-pulse" />
      <circle cx="86" cy="150" r="4" className="fill-muted-foreground" />
      <circle cx="126" cy="150" r="4" className="fill-primary-text tour-pulse-delayed" />
      <path
        d="M138 84 H160"
        className="stroke-primary-text tour-flow"
        strokeWidth="2"
        fill="none"
        strokeLinecap="round"
      />
      <path
        d="M156 79 L162 84 L156 89"
        className="stroke-primary-text"
        strokeWidth="2"
        fill="none"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
      <g className="tour-float">
        <rect
          x="166"
          y="54"
          width="58"
          height="74"
          rx="11"
          className="fill-muted stroke-primary-border"
          strokeWidth="1.5"
        />
        <circle
          cx="195"
          cy="78"
          r="11"
          className="fill-primary-surface stroke-primary-border"
          strokeWidth="1.5"
        />
        <path
          d="M190 78 L194 82 L201 73"
          className="stroke-primary-text"
          strokeWidth="2"
          fill="none"
          strokeLinecap="round"
          strokeLinejoin="round"
        />
        <path
          d="M178 100 H212 M182 110 H206"
          className="stroke-muted-foreground"
          strokeWidth="2"
          strokeLinecap="round"
        />
      </g>
    </svg>
  );
}

function AttachmentsGraphic() {
  return (
    <svg
      viewBox="0 0 240 180"
      className="tour-motion h-full w-full"
      aria-hidden="true"
      focusable="false"
    >
      <rect x="18" y="16" width="204" height="148" rx="14" className="fill-card stroke-border" />
      <g className="tour-float">
        <rect
          x="18"
          y="34"
          width="88"
          height="74"
          rx="10"
          className="fill-card stroke-border"
          strokeWidth="1.5"
        />
        <circle cx="44" cy="58" r="8" className="fill-warning-text tour-pulse" />
        <path
          d="M24 100 L48 72 L64 90 L76 76 L100 100 Z"
          className="fill-muted stroke-muted-foreground"
          strokeWidth="1.5"
          strokeLinejoin="round"
        />
      </g>
      <g className="tour-float-delayed">
        <rect
          x="136"
          y="24"
          width="84"
          height="58"
          rx="10"
          className="fill-card stroke-border"
          strokeWidth="1.5"
        />
        <path
          d="M148 40 H180"
          className="stroke-primary-text"
          strokeWidth="2"
          strokeLinecap="round"
        />
        <path
          d="M148 50 H196"
          className="stroke-success-text"
          strokeWidth="2"
          strokeLinecap="round"
        />
        <path
          d="M148 60 H172"
          className="stroke-warning-text"
          strokeWidth="2"
          strokeLinecap="round"
        />
        <path
          d="M148 70 H188"
          className="stroke-muted-foreground"
          strokeWidth="2"
          strokeLinecap="round"
        />
      </g>
      <g className="tour-float">
        <rect
          x="84"
          y="94"
          width="86"
          height="44"
          rx="11"
          className="fill-muted stroke-primary-border"
          strokeWidth="1.5"
        />
        <path
          d="M100 108 C100 102 108 102 108 108 V120 C108 126 116 126 116 120 V106 C116 98 102 98 102 106 V118"
          className="stroke-primary-text"
          strokeWidth="1.5"
          fill="none"
          strokeLinecap="round"
        />
        <path
          d="M124 108 H156 M124 118 H148"
          className="stroke-muted-foreground"
          strokeWidth="2"
          strokeLinecap="round"
        />
      </g>
      <g>
        <circle cx="142" cy="149" r="5" className="fill-warning-text" />
        <path
          d="M142 138 V140 M142 158 V160 M131 149 H133 M151 149 H153 M134 141 L135.5 142.5 M148.5 155.5 L150 157 M150 141 L148.5 142.5 M135.5 155.5 L134 157"
          className="stroke-warning-text"
          strokeWidth="1.5"
          strokeLinecap="round"
        />
        <rect
          x="154"
          y="136"
          width="56"
          height="26"
          rx="13"
          className="fill-card stroke-border"
          strokeWidth="1.5"
        />
        <circle cx="167" cy="149" r="9" className="fill-primary tour-knob" />
        <path
          d="M220 141 C214 141 210 145 210 150 C210 155 214 159 220 159 C217 156 216 153 216 150 C216 147 217 144 220 141 Z"
          className="fill-primary-text"
        />
      </g>
    </svg>
  );
}

export interface WelcomeTourDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Whether a workspace already exists, so the final action can say Get Started. */
  hasWorkspace?: boolean;
  /** Resolve a surviving focus target after dismissal; body is never accepted. */
  resolveFocusTarget?: () => HTMLElement | null;
  /** Called after the final action dismisses the dialog (for example to open the folder picker). */
  onFinish?: () => boolean | void;
}

export function WelcomeTourDialog({
  open,
  onOpenChange,
  hasWorkspace = false,
  resolveFocusTarget,
  onFinish,
}: WelcomeTourDialogProps) {
  const [step, setStep] = useState(0);
  const descriptionId = useId();
  const current = STEPS[step] ?? STEPS[0]!;
  const Graphic = current.Graphic;
  const isLast = step === STEPS.length - 1;
  const suppressRestoreRef = useRef(false);

  useEffect(() => {
    if (open) {
      setStep(0);
      suppressRestoreRef.current = false;
    }
  }, [open]);

  function closeAndDismiss(): void {
    dismissWelcomeTour();
    setPreferences({ showWelcomeTour: false });
    suppressRestoreRef.current = false;
    onOpenChange(false);
  }

  function handleFinish(): void {
    dismissWelcomeTour();
    setPreferences({ showWelcomeTour: false });
    suppressRestoreRef.current = onFinish?.() === true;
    onOpenChange(false);
  }

  function resolveFinalFocus(): HTMLElement | null {
    if (suppressRestoreRef.current) return null;
    return resolveFocusTarget?.() ?? null;
  }

  useEscapeKey(open, () => {
    closeAndDismiss();
    return true;
  });

  useEffect(() => {
    if (!open) return;

    function onKeyDown(event: KeyboardEvent): void {
      if (event.key === 'ArrowRight') {
        event.preventDefault();
        setStep((currentStep) => Math.min(currentStep + 1, STEPS.length - 1));
        return;
      }
      if (event.key === 'ArrowLeft') {
        event.preventDefault();
        setStep((currentStep) => Math.max(currentStep - 1, 0));
      }
    }

    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open]);

  function handleOpenChange(next: boolean): void {
    if (!next) {
      dismissWelcomeTour();
      setPreferences({ showWelcomeTour: false });
      suppressRestoreRef.current = false;
    }
    onOpenChange(next);
  }

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent
        className="flex max-h-[90dvh] w-[calc(100%-2rem)] max-w-2xl flex-col gap-0 overflow-y-auto p-0 sm:max-w-2xl"
        aria-describedby={descriptionId}
        finalFocus={suppressRestoreRef.current ? 'none' : resolveFinalFocus}
        showCloseButton={false}
      >
        <DialogHeader className="flex flex-row items-center justify-between gap-2 border-b border-border px-4 py-3 shrink-0">
          <DialogTitle className="text-title">Welcome Tour</DialogTitle>
          <DialogClose render={<Button variant="ghost" size="icon-sm" aria-label="Close" />}>
            <Close aria-hidden="true" />
          </DialogClose>
        </DialogHeader>

        <div
          className="flex flex-col gap-4 px-5 py-5 sm:flex-row sm:items-center sm:gap-6 sm:px-6 sm:py-6"
          aria-live="polite"
        >
          <div
            key={step}
            data-tour-graphic={step}
            className="flex h-[190px] w-full shrink-0 items-center justify-center overflow-hidden rounded-xl border border-border bg-background sm:h-[220px] sm:w-[250px]"
          >
            <Graphic />
          </div>
          <div className="flex min-w-0 flex-1 flex-col gap-2">
            <p
              className="label-micro text-muted-foreground"
              aria-label={`Step ${step + 1} of ${STEPS.length}`}
            >
              {step + 1} / {STEPS.length}
            </p>
            <h3 className="text-display text-foreground">{current.title}</h3>
            <p id={descriptionId} className="text-start text-body text-muted-foreground">
              {current.body}
            </p>
          </div>
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border bg-sidebar px-4 py-3">
          <button
            type="button"
            onClick={closeAndDismiss}
            className="rounded-md px-2.5 py-1.5 text-ui text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
          >
            Skip
          </button>

          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={() => setStep((currentStep) => Math.max(currentStep - 1, 0))}
              disabled={step === 0}
              className="flex items-center gap-1.5 rounded-md border border-border bg-card px-3 py-1.5 text-ui text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:text-muted-foreground"
            >
              <ArrowLeft aria-hidden="true" className="h-3.5 w-3.5" />
              <span>Previous</span>
            </button>

            {isLast ? (
              <button
                type="button"
                onClick={handleFinish}
                className="flex items-center gap-1.5 rounded-md border border-muted-foreground bg-primary px-3 py-1.5 text-ui font-semibold text-primary-foreground transition-colors duration-150 hover:bg-primary-hover focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
              >
                <span>{hasWorkspace ? 'Get Started' : 'Open Folder'}</span>
                <ArrowRight aria-hidden="true" className="h-3.5 w-3.5" />
              </button>
            ) : (
              <button
                type="button"
                onClick={() =>
                  setStep((currentStep) => Math.min(currentStep + 1, STEPS.length - 1))
                }
                className="flex items-center gap-1.5 rounded-md border border-muted-foreground bg-primary px-3 py-1.5 text-ui font-semibold text-primary-foreground transition-colors duration-150 hover:bg-primary-hover focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
              >
                <span>Next</span>
                <ArrowRight aria-hidden="true" className="h-3.5 w-3.5" />
              </button>
            )}
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}
