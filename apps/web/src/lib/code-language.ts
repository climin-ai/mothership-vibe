import type { AgentCodeLanguage } from '@/components/agents/agent-code';

/** Map a file path to a highlighter language by extension (default text). */
export function languageForPath(path: string): AgentCodeLanguage {
  const match = /\.([a-z0-9]+)$/i.exec(path.trim());
  if (!match) return 'text';
  switch (match[1]!.toLowerCase()) {
    case 'ts':
    case 'mts':
    case 'cts':
      return 'typescript';
    case 'tsx':
      return 'tsx';
    case 'json':
    case 'jsonc':
      return 'json';
    case 'sh':
    case 'bash':
    case 'zsh':
      return 'bash';
    default:
      return 'text';
  }
}

/** Map a code-fence info string to a highlighter language (unknown → text). */
export function fenceLanguage(language: string | null): AgentCodeLanguage {
  switch ((language ?? '').trim().toLowerCase()) {
    case 'ts':
    case 'typescript':
    case 'mts':
    case 'cts':
      return 'typescript';
    case 'tsx':
      return 'tsx';
    case 'json':
    case 'jsonc':
      return 'json';
    case 'bash':
    case 'sh':
    case 'shell':
    case 'zsh':
      return 'bash';
    case 'diff':
    case 'patch':
      return 'diff';
    default:
      return 'text';
  }
}
