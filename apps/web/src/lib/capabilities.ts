/**
 * D2.1: what the deployment actually allows, shown honestly.
 *
 * The flag comes from the authenticated system endpoint. It is a display of
 * server policy — never a control, and never a way to change it.
 */
export interface ShellIndicator {
  label: string;
  title: string;
}

export type ShellCapability = 'enabled' | 'disabled' | 'unknown';

export type ShellBlockReason = 'deployment' | 'unknown' | 'permission' | 'mode' | null;

export interface ShellState {
  capability: ShellCapability;
  available: boolean;
  reason: ShellBlockReason;
  label: string;
  title: string;
  /** Short hint for the composer helper strip. */
  hint: string;
}

export function shellCapability(
  system: { run_command_enabled?: boolean } | null | undefined,
): ShellCapability {
  if (!system || typeof system.run_command_enabled !== 'boolean') return 'unknown';
  return system.run_command_enabled ? 'enabled' : 'disabled';
}

/** Effective shell state from an explicit capability (deployment + session). */
export function shellStateFromCapability(
  capability: ShellCapability,
  mode: string | null | undefined,
  permissionMode: string | null | undefined,
): ShellState {
  if (capability === 'disabled') {
    return {
      capability,
      available: false,
      reason: 'deployment',
      label: 'Commands off',
      title:
        'Commands are turned off for this server. File tools, diff review, and pull requests still work.',
      hint: 'commands (off)',
    };
  }

  if (capability === 'unknown') {
    return {
      capability,
      available: false,
      reason: 'unknown',
      label: 'Commands unavailable',
      title:
        'Could not check whether commands are allowed. Commands stay blocked until the server responds.',
      hint: 'commands (unavailable)',
    };
  }

  if (permissionMode === 'read_only') {
    return {
      capability,
      available: false,
      reason: 'permission',
      label: 'Commands read-only',
      title: 'Commands are blocked in read-only mode.',
      hint: 'commands (read-only)',
    };
  }

  if (mode === 'plan') {
    return {
      capability,
      available: false,
      reason: 'mode',
      label: 'Commands off in Plan',
      title: 'Plan mode is read-only, so commands are blocked.',
      hint: 'commands (blocked in Plan)',
    };
  }

  if (mode === 'ask') {
    return {
      capability,
      available: false,
      reason: 'mode',
      label: 'Commands off in Ask',
      title: 'Ask mode is read-only, so commands are blocked.',
      hint: 'commands (blocked in Ask)',
    };
  }

  return {
    capability,
    available: true,
    reason: null,
    label: 'Commands on',
    title: 'Commands are allowed in this session.',
    hint: 'commands',
  };
}

/** Effective shell state from the system info object. */
export function shellState(
  system: { run_command_enabled?: boolean } | null | undefined,
  mode: string | null | undefined,
  permissionMode: string | null | undefined,
): ShellState {
  return shellStateFromCapability(shellCapability(system), mode, permissionMode);
}

/**
 * Whether shell execution is actually usable for this session: deployment
 * policy must be enabled, and Ask/Plan/read-only modes still block shell tools.
 */
export function shellAvailableForSession(
  system: { run_command_enabled?: boolean } | null | undefined,
  mode: string | null | undefined,
  permissionMode: string | null | undefined,
): boolean {
  return shellState(system, mode, permissionMode).available;
}

export function shellIndicator(
  system: { run_command_enabled: boolean } | null | undefined,
): ShellIndicator | null {
  if (!system || system.run_command_enabled) return null;

  return {
    label: 'Commands off',
    title:
      'Commands are turned off for this server. File tools, diff review, and pull requests still work.',
  };
}

export function shellPolicyLabel(
  system: { run_command_enabled?: boolean } | null | undefined,
): string {
  const capability = shellCapability(system);
  if (capability === 'unknown') return 'Commands unavailable';
  return capability === 'enabled' ? 'Commands on' : 'Commands off';
}

/**
 * Deployment-level shell policy helper for Settings. This describes the
 * deployment capability only; effective session restrictions (Ask/Plan/
 * Read-Only SSD) are applied separately by shellState().
 */
export function shellPolicyHelper(
  system: { run_command_enabled?: boolean } | null | undefined,
): string {
  const capability = shellCapability(system);
  if (capability === 'enabled') {
    return 'Commands run in a separate sandbox, limited by the current session permissions.';
  }
  if (capability === 'disabled') {
    return 'Commands are turned off for this server.';
  }
  return 'Could not check whether commands are allowed.';
}

/**
 * Status-strip shell wording (DESIGN.md §5.6): `Shell disabled`,
 * `Shell unavailable`, `Shell off in Plan`, `Shell read-only`, or the sandboxed
 * state when commands are allowed.
 */
export function shellStatusLabel(state: ShellState): string {
  if (state.available) return 'Shell sandboxed';
  switch (state.reason) {
    case 'deployment':
      return 'Shell disabled';
    case 'unknown':
      return 'Shell unavailable';
    case 'permission':
      return 'Shell read-only';
    case 'mode':
      return state.label.includes('Plan') ? 'Shell off in Plan' : 'Shell off in Ask';
    default:
      return 'Shell unavailable';
  }
}
