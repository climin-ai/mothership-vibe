/**
 * Pure workspace-tab state helpers.
 *
 * Closing a tab is non-destructive: the repository remains in the sidebar and
 * reopening it restores the tab. Reconciliation distinguishes an intentionally
 * closed known repository from a newly discovered one, so an ordinary list
 * refresh never reopens a closed tab.
 */
export interface WorkspaceTabState {
  openIds: string[];
  activeId: string | null;
}

export interface ReconcileWorkspaceTabsInput {
  openIds: string[];
  knownIds: string[];
  activeId: string | null;
  workspaceIds: string[];
  /** True only for the first successful workspace list. */
  initial: boolean;
}

export interface ReconcileWorkspaceTabsResult {
  openIds: string[];
  knownIds: string[];
  activeId: string | null;
}

function unique(ids: string[]): string[] {
  return Array.from(new Set(ids));
}

/**
 * Reconcile the open strip against a successful workspace list.
 *
 * - initial load opens every known repository;
 * - later refreshes keep open tabs, drop removed ids, and open only genuinely
 *   newly discovered repositories (ids absent from `knownIds`);
 * - known repositories that were closed stay closed.
 */
export function reconcileOpenTabs(
  input: ReconcileWorkspaceTabsInput,
): ReconcileWorkspaceTabsResult {
  const valid = new Set(input.workspaceIds);
  const known = new Set(input.knownIds);
  const kept = unique(input.openIds.filter((id) => valid.has(id)));

  const additions = input.initial
    ? input.workspaceIds.filter((id) => !kept.includes(id))
    : input.workspaceIds.filter((id) => !known.has(id));

  const openIds = unique([...kept, ...additions]);
  let activeId = input.activeId && openIds.includes(input.activeId) ? input.activeId : null;

  // On first load (or if the active repository was removed), land on the first
  // open tab. An intentionally closed strip stays closed (activeId null) on an
  // ordinary refresh — unless a genuinely new repository was discovered and
  // opened, in which case that newly opened repository becomes active.
  const activeRemoved = Boolean(input.activeId && !valid.has(input.activeId));
  if (!activeId) {
    if (input.initial) {
      activeId = openIds[0] ?? null;
    } else if (activeRemoved) {
      activeId = openIds[0] ?? additions[0] ?? null;
    } else if (input.activeId === null && additions.length > 0) {
      activeId = additions[0] ?? null;
    }
  }

  return {
    openIds,
    knownIds: unique(input.workspaceIds),
    activeId,
  };
}

/** Reopen a closed repository tab, preserving existing order when already open. */
export function openWorkspaceTab(openIds: string[], id: string): string[] {
  return openIds.includes(id) ? openIds : [...openIds, id];
}

/** Close one tab and select an adjacent remaining tab when the active one closes. */
export function closeWorkspaceTab(
  openIds: string[],
  activeId: string | null,
  closingId: string,
): WorkspaceTabState {
  const index = openIds.indexOf(closingId);
  if (index === -1) return { openIds, activeId };

  const next = openIds.filter((id) => id !== closingId);
  const nextActive =
    activeId === closingId ? (next[Math.min(index, next.length - 1)] ?? null) : activeId;

  return { openIds: next, activeId: nextActive && next.includes(nextActive) ? nextActive : null };
}

/** Remove deleted repositories from the open strip and choose a remaining open tab. */
export function removeWorkspaceTabs(
  openIds: string[],
  activeId: string | null,
  removedIds: string[],
): WorkspaceTabState {
  const removed = new Set(removedIds);
  const next = openIds.filter((id) => !removed.has(id));
  const nextActive =
    activeId === null
      ? null
      : removed.has(activeId)
        ? (next[0] ?? null)
        : next.includes(activeId)
          ? activeId
          : null;
  return { openIds: next, activeId: nextActive };
}
