import { ExternalLink, Mail } from '@neaticons/react';
import { Button } from '@/components/ui/button';
import { VibeGlyph } from '@/components/brand/VibeGlyph';
import { SettingCard } from '@/components/settings/SettingsPrimitives';

const linkClass =
  'inline-flex items-center gap-1.5 rounded-md border border-border bg-background px-2.5 py-1.5 text-ui text-foreground transition-colors duration-150 hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring';

export function AboutSection({ onOpenTour }: { onOpenTour?: () => void }) {
  return (
    <div className="mx-auto flex w-full max-w-2xl flex-col gap-4 py-2">
      <div className="flex flex-col items-center gap-2 text-center">
        <VibeGlyph className="h-11 w-11" title="Mothership Vibe" />
        <h2 className="text-display text-foreground">Mothership Vibe</h2>
        <p className="font-mono text-code text-muted-foreground">Version {__APP_VERSION__}</p>
        <p className="text-body text-muted-foreground">
          Tauri 2 · Rust · Go · Python · React 19 · Tailwind CSS · SQLite WAL
        </p>
        <p className="text-ui text-muted-foreground">
          A local-first AI coding agent for your desktop.
        </p>
        <div className="mt-1 flex flex-wrap items-center justify-center gap-2">
          <a
            href="https://github.com/climin-ai/mothership-vibe"
            target="_blank"
            rel="noreferrer"
            className={linkClass}
          >
            <ExternalLink aria-hidden="true" className="h-3.5 w-3.5 text-muted-foreground" />
            <span>GitHub</span>
          </a>
          <a
            href="https://github.com/climin-ai/mothership-vibe/tree/main/docs"
            target="_blank"
            rel="noreferrer"
            className={linkClass}
          >
            <ExternalLink aria-hidden="true" className="h-3.5 w-3.5 text-muted-foreground" />
            <span>Docs</span>
          </a>
          {onOpenTour ? (
            <Button type="button" variant="outline" size="sm" onClick={onOpenTour}>
              Open Welcome tour
            </Button>
          ) : null}
        </div>
      </div>

      <SettingCard className="p-4">
        <div className="flex items-start gap-3">
          <div className="flex h-11 w-11 shrink-0 items-center justify-center rounded-lg border border-border bg-background p-1.5">
            <img
              src="/zvirox-logo.png"
              alt="Zvirox"
              className="h-full w-full object-contain"
            />
          </div>
          <div className="min-w-0">
            <h3 className="text-title text-foreground">Maintainer &amp; Builder</h3>
            <p className="mt-0.5 text-ui font-medium text-foreground">
              Prakashpuri Gauswami (@zvirox)
            </p>
            <p className="mt-0.5 text-micro text-muted-foreground">
              Cybersecurity Analyst &amp; SOC Practitioner · AI Builder · Gujarat, India
            </p>
          </div>
        </div>
        <p className="mt-3 text-ui text-muted-foreground">
          Builds privacy-first Linux, web, and Android tools with AI coding agents under the Zvirox
          open-source project.
        </p>
        <div className="mt-3 flex flex-wrap items-center gap-2">
          <a href="https://zvirox.in" target="_blank" rel="noreferrer" className={linkClass}>
            <ExternalLink aria-hidden="true" className="h-3.5 w-3.5 text-muted-foreground" />
            <span>zvirox.in</span>
          </a>
          <a href="https://github.com/zvirox" target="_blank" rel="noreferrer" className={linkClass}>
            <ExternalLink aria-hidden="true" className="h-3.5 w-3.5 text-muted-foreground" />
            <span>GitHub</span>
          </a>
          <a href="mailto:info@zvirox.in" className={linkClass}>
            <Mail aria-hidden="true" className="h-3.5 w-3.5 text-muted-foreground" />
            <span>info@zvirox.in</span>
          </a>
          <a href="mailto:zvirox@proton.me" className={linkClass}>
            <Mail aria-hidden="true" className="h-3.5 w-3.5 text-muted-foreground" />
            <span>zvirox@proton.me</span>
          </a>
        </div>
      </SettingCard>

      <SettingCard className="p-4">
        <div className="flex items-start gap-3">
          <div className="flex h-11 w-11 shrink-0 items-center justify-center rounded-lg border border-border bg-background p-1.5">
            <img
              src="/climin-logo.png"
              alt="Climin AI"
              className="h-full w-full object-contain"
            />
          </div>
          <div className="min-w-0">
            <h3 className="text-title text-foreground">Native AI Gateway</h3>
            <p className="mt-0.5 text-ui font-medium text-foreground">Climin AI Gateway</p>
            <p className="mt-0.5 font-mono text-code text-muted-foreground">climin-ai-gateway</p>
          </div>
        </div>
        <p className="mt-3 text-ui text-muted-foreground">
          The AI gateway built for Mothership Vibe. It handles model access, billing, and model
          checks for developers.
        </p>
        <div className="mt-3 flex flex-wrap items-center gap-2">
          <a
            href="https://github.com/climin-ai"
            target="_blank"
            rel="noreferrer"
            className={linkClass}
          >
            <ExternalLink aria-hidden="true" className="h-3.5 w-3.5 text-muted-foreground" />
            <span>github.com/climin-ai</span>
          </a>
        </div>
      </SettingCard>

      <p className="border-t border-border pt-3 text-center text-micro text-muted-foreground">
        Nexus Auto is a trademark of Fireworks AI, Inc. Used for API integration attribution;
        Mothership Vibe is an independent project. © 2026 Mothership Vibe.
      </p>
    </div>
  );
}
