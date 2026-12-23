/**
 * VB-5 ship-review helpers: grouping, typed override matching, and the
 * "Fix it" prompt handed to the agent. All blocking decisions come from Go
 * (`blocked`); this module only formats and presents findings.
 */
import {
  SAFETY_OVERRIDE_PHRASE,
  type DependencyChange,
  type SafetyFinding,
  type SafetySeverity,
} from '@mothership/shared';

export const SAFETY_SEVERITY_ORDER: SafetySeverity[] = ['high', 'medium', 'low'];

export function overrideMatches(text: string): boolean {
  return text.trim().toLowerCase() === SAFETY_OVERRIDE_PHRASE;
}

export function isHighSeveritySecret(finding: SafetyFinding): boolean {
  return finding.kind === 'secret' && finding.severity === 'high';
}

export function groupSafetyFindings(
  findings: SafetyFinding[],
): Record<SafetySeverity, SafetyFinding[]> {
  const groups: Record<SafetySeverity, SafetyFinding[]> = { high: [], medium: [], low: [] };
  for (const finding of findings) {
    groups[finding.severity].push(finding);
  }
  for (const severity of SAFETY_SEVERITY_ORDER) {
    groups[severity].sort((a, b) => {
      if (a.file !== b.file) return a.file.localeCompare(b.file);
      if (a.line !== b.line) return a.line - b.line;
      return a.title.localeCompare(b.title);
    });
  }
  return groups;
}

/** Merge deterministic baseline findings with audit findings (deduplicated). */
export function mergeSafetyFindings(
  baseline: SafetyFinding[],
  audit: SafetyFinding[],
): SafetyFinding[] {
  const seen = new Set<string>();
  const out: SafetyFinding[] = [];
  for (const finding of [...baseline, ...audit]) {
    const key = `${finding.kind}\u0000${finding.file}\u0000${finding.line}\u0000${finding.title}`;
    if (seen.has(key)) continue;
    seen.add(key);
    out.push(finding);
  }
  return out;
}

export function addedDependencies(dependencies: DependencyChange[]): DependencyChange[] {
  return dependencies.filter((dep) => dep.change === 'added');
}

/** Prompt sent to the agent by a finding's "Fix it" button. */
export function buildSafetyFixPrompt(finding: SafetyFinding): string {
  const where = finding.line > 0 ? `${finding.file}:${finding.line}` : finding.file;
  const lines = [
    'Please fix this security finding before shipping:',
    '',
    `Finding: ${finding.title}`,
    `Where: ${where || 'the current changes'}`,
    `Why it matters: ${finding.plain_explanation}`,
    `Suggested fix: ${finding.suggested_fix}`,
    '',
    'Make the smallest change that resolves it. Do not add or reveal any real secrets.',
  ];
  return lines.join('\n');
}
