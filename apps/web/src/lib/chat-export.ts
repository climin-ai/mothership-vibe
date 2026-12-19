import { REASONING_EFFORT_LABELS, type ReasoningEffort, type SessionDto } from '@mothership/shared';
import { sanitizeMarkdownFilename } from '@/lib/document-draft';

export interface ExportAttachment {
  id?: string;
  original_name?: string;
  name?: string;
}

export interface ExportMessagePart {
  type?: string;
  text?: string;
  data?: unknown;
  input?: unknown;
  output?: unknown;
  state?: string;
  [key: string]: unknown;
}

export interface ExportMessage {
  id?: string;
  role: 'system' | 'user' | 'assistant' | string;
  content?: string;
  parts?: ExportMessagePart[];
  parts_json?: string | null;
}

export interface FormatSessionMarkdownInput {
  session: Pick<
    SessionDto,
    'id' | 'title' | 'kind' | 'model_id' | 'reasoning_effort' | 'workspace_id'
  >;
  messages: ExportMessage[];
  providerName?: string | null;
  workspaceName?: string | null;
  attachments?: ExportAttachment[];
  exportedAt?: string;
}

function parseParts(message: ExportMessage): ExportMessagePart[] {
  if (Array.isArray(message.parts)) return message.parts;

  if (typeof message.parts_json === 'string' && message.parts_json.trim().length > 0) {
    try {
      const parsed: unknown = JSON.parse(message.parts_json);
      if (Array.isArray(parsed)) return parsed as ExportMessagePart[];
    } catch {
      // Fall back to the stored text below.
    }
  }

  if (typeof message.content === 'string' && message.content.length > 0) {
    return [{ type: 'text', text: message.content }];
  }

  return [];
}

function messageText(parts: ExportMessagePart[]): string {
  return parts
    .filter(
      (part): part is ExportMessagePart & { type: 'text'; text: string } =>
        part.type === 'text' && typeof part.text === 'string',
    )
    .map((part) => part.text)
    .join('\n')
    .trim();
}

function messageReasoning(parts: ExportMessagePart[]): string {
  return parts
    .filter(
      (part): part is ExportMessagePart & { type: 'reasoning'; text: string } =>
        part.type === 'reasoning' && typeof part.text === 'string',
    )
    .map((part) => part.text)
    .join('\n\n')
    .trim();
}

function attachmentNames(parts: ExportMessagePart[], lookup: Map<string, string>): string[] {
  const names: string[] = [];
  for (const part of parts) {
    if (part.type !== 'data-attachment') continue;
    const data = part.data;
    if (!data || typeof data !== 'object' || Array.isArray(data)) continue;
    const record = data as Record<string, unknown>;
    const id = typeof record.id === 'string' ? record.id : undefined;
    const direct =
      typeof record.original_name === 'string'
        ? record.original_name
        : typeof record.name === 'string'
          ? record.name
          : undefined;
    const name = direct ?? (id ? lookup.get(id) : undefined);
    if (name && !names.includes(name)) names.push(name);
  }
  return names;
}

function toolNotes(parts: ExportMessagePart[]): string[] {
  const notes: string[] = [];
  for (const part of parts) {
    const type = typeof part.type === 'string' ? part.type : '';
    if (!type.startsWith('tool-')) continue;
    const name = type.slice('tool-'.length) || 'tool';
    const input =
      part.input && typeof part.input === 'object' && !Array.isArray(part.input)
        ? (part.input as Record<string, unknown>)
        : null;
    const target =
      typeof input?.path === 'string'
        ? input.path
        : typeof input?.query === 'string'
          ? input.query
          : typeof input?.command === 'string'
            ? input.command
            : typeof input?.url === 'string'
              ? input.url
              : null;
    const state = typeof part.state === 'string' ? part.state : null;
    notes.push(`${name}${target ? ` (${target.slice(0, 100)})` : ''}${state ? ` — ${state}` : ''}`);
  }
  return notes;
}

function escapeDetails(text: string): string {
  return text.replace(/<\/details>/gi, '&lt;/details&gt;');
}

function titleFor(session: FormatSessionMarkdownInput['session']): string {
  const raw = (session.title ?? '').replace(/\s+/g, ' ').trim();
  if (raw.length > 0) return raw;
  return session.kind === 'chat' ? 'Chat transcript' : 'Session transcript';
}

function reasoningLabel(effort: string): string {
  return REASONING_EFFORT_LABELS[effort as ReasoningEffort] ?? effort;
}

export function formatSessionMarkdown({
  session,
  messages,
  providerName,
  workspaceName,
  attachments = [],
  exportedAt = new Date().toISOString(),
}: FormatSessionMarkdownInput): string {
  const mode = session.kind === 'chat' ? 'Chat Mode' : 'Code Mode';
  const attachmentLookup = new Map(
    attachments
      .filter((attachment) => typeof attachment.id === 'string' && attachment.id.length > 0)
      .map((attachment) => [
        attachment.id as string,
        attachment.original_name ?? attachment.name ?? 'attachment',
      ]),
  );

  const lines: string[] = [
    `# ${titleFor(session)}`,
    '',
    `Mode: ${mode}`,
    `Provider / Model / Reasoning level: ${providerName ?? 'Unknown provider'} / ${session.model_id} / ${reasoningLabel(session.reasoning_effort)}`,
  ];

  if (session.kind === 'code' && workspaceName) {
    lines.push(`Workspace: ${workspaceName}`);
  }
  lines.push(`Exported: ${exportedAt}`, '', '---');

  for (const message of messages) {
    if (message.role !== 'user' && message.role !== 'assistant') continue;
    const parts = parseParts(message);
    const text = messageText(parts);
    const reasoning = messageReasoning(parts);
    const names = attachmentNames(parts, attachmentLookup);
    const tools = toolNotes(parts);

    if (!text && !reasoning && names.length === 0 && tools.length === 0) continue;

    lines.push('', message.role === 'user' ? '## You' : '## Mothership', '');

    if (message.role === 'assistant' && reasoning) {
      lines.push(
        '<details>',
        '<summary>Reasoning</summary>',
        '',
        escapeDetails(reasoning),
        '',
        '</details>',
        '',
      );
    }

    if (text) lines.push(text);
    if (names.length > 0) {
      lines.push('', `Attachments: ${names.map((name) => `\`${name}\``).join(', ')}`);
    }
    if (tools.length > 0) {
      lines.push('', `_Tool activity: ${tools.join('; ')}_`);
    }
  }

  return `${lines.join('\n').trimEnd()}\n`;
}

export function exportFilename(session: Pick<SessionDto, 'title' | 'id' | 'kind'>): string {
  const fallback = session.kind === 'chat' ? `chat-${session.id.slice(0, 8)}.md` : 'session.md';
  return sanitizeMarkdownFilename(session.title, fallback);
}

export function downloadMarkdownFile(filename: string, content: string): void {
  if (typeof document === 'undefined' || typeof URL === 'undefined') return;

  const blob = new Blob(['\uFEFF', content], { type: 'text/markdown;charset=utf-8' });
  const url = URL.createObjectURL(blob);
  const anchor = document.createElement('a');
  anchor.href = url;
  anchor.download = sanitizeMarkdownFilename(filename);
  anchor.rel = 'noopener';
  anchor.style.display = 'none';
  document.body.appendChild(anchor);
  anchor.click();
  anchor.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 0);
}
