import type { PermissionMode, SessionDto, WorkspaceDto } from '@mothership/shared';

/**
 * D1-R2: the permission mode a reopened session must start with.
 *
 * The session's own stored value wins. Falling back to the workspace default
 * silently widened a `read_only` session back to `workspace_jail` on reload,
 * because the composer only ever read the workspace.
 */
export function initialPermissionMode(
  session: Pick<SessionDto, 'permission_mode'> | null | undefined,
  workspace: Pick<WorkspaceDto, 'default_permission_mode'> | null | undefined,
): PermissionMode {
  return session?.permission_mode ?? workspace?.default_permission_mode ?? 'workspace_jail';
}

/**
 * D1-R2: apply a permission change only once the server has confirmed it.
 *
 * The composer shows the requested value immediately, but a failed save must not
 * leave the operator running with an unconfirmed, more permissive selection — so
 * the previous value comes back and the caller reports the failure.
 */
export async function persistPermission(
  previous: PermissionMode,
  persist: () => Promise<PermissionMode>,
): Promise<{ mode: PermissionMode; saved: boolean }> {
  try {
    const confirmed = await persist();
    return { mode: confirmed, saved: true };
  } catch {
    return { mode: previous, saved: false };
  }
}
