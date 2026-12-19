import { UserGroup } from '@neaticons/react';

/**
 * Inspector Force tab shell (DESIGN.md §6.4). Force runs (coordinator +
 * workers, board feed, apply dialog) land with Phase 5; until then the panel
 * is an honest empty state, never a fake roster.
 */
export function ForcePanel() {
  return (
    <div data-force-panel className="flex flex-col items-center gap-2 px-4 py-10 text-center">
      <span
        aria-hidden="true"
        className="grid h-10 w-10 place-items-center rounded-lg border border-border bg-muted text-muted-foreground"
      >
        <UserGroup className="h-4 w-4" />
      </span>
      <h2 className="text-display text-foreground">No Force run yet</h2>
      <p className="max-w-xs text-body text-muted-foreground">
        Force runs a coordinator with parallel workers on separate branches. Launch one from the
        composer; its roster and board appear here.
      </p>
    </div>
  );
}
