/**
 * P5.7 — incremental parser for the Force SSE stream
 * (`GET /api/v1/force/{id}/stream`, docs/API.md §9.4).
 *
 * Pure so frame handling is unit-testable without a DOM or network: feed
 * decoded text chunks, get back the complete events each chunk finished.
 * Comment lines (`: ping` heartbeats) are ignored; `data:` lines are joined
 * with newlines per the SSE spec.
 */
export interface SSERawEvent {
  event: string;
  data: string;
}

export const FORCE_STREAM_EVENT_TYPES = ['run', 'member', 'board', 'task', 'budget'] as const;
export type ForceStreamEventType = (typeof FORCE_STREAM_EVENT_TYPES)[number];

export class ForceStreamParser {
  private buffer = '';
  private eventName = '';
  private dataLines: string[] = [];

  /** Feed a decoded text chunk; returns the events it completed. */
  push(chunk: string): SSERawEvent[] {
    this.buffer += chunk;
    const events: SSERawEvent[] = [];
    let newline = this.buffer.indexOf('\n');
    while (newline >= 0) {
      let line = this.buffer.slice(0, newline);
      this.buffer = this.buffer.slice(newline + 1);
      if (line.endsWith('\r')) line = line.slice(0, -1);
      this.consumeLine(line, events);
      newline = this.buffer.indexOf('\n');
    }
    return events;
  }

  /** Flush a trailing event when the stream closes without a blank line. */
  flush(): SSERawEvent[] {
    const events: SSERawEvent[] = [];
    if (this.buffer.length > 0) {
      let line = this.buffer;
      this.buffer = '';
      if (line.endsWith('\r')) line = line.slice(0, -1);
      this.consumeLine(line, events);
    }
    this.dispatch(events);
    return events;
  }

  private consumeLine(line: string, events: SSERawEvent[]): void {
    if (line === '') {
      this.dispatch(events);
      return;
    }
    if (line.startsWith(':')) return; // comment / heartbeat
    const colon = line.indexOf(':');
    const field = colon >= 0 ? line.slice(0, colon) : line;
    let value = colon >= 0 ? line.slice(colon + 1) : '';
    if (value.startsWith(' ')) value = value.slice(1);
    if (field === 'event') this.eventName = value;
    else if (field === 'data') this.dataLines.push(value);
  }

  private dispatch(events: SSERawEvent[]): void {
    if (this.dataLines.length === 0 && this.eventName === '') return;
    const event = this.eventName || 'message';
    const data = this.dataLines.join('\n');
    this.eventName = '';
    this.dataLines = [];
    events.push({ event, data });
  }
}

/** Parse one raw SSE event into a typed Force stream event (or null). */
export function parseForceStreamEvent(
  raw: SSERawEvent,
): { type: ForceStreamEventType; data: unknown } | null {
  if (!(FORCE_STREAM_EVENT_TYPES as readonly string[]).includes(raw.event)) return null;
  if (raw.data.trim().length === 0) return null;
  try {
    const data: unknown = JSON.parse(raw.data);
    if (data === null || typeof data !== 'object' || Array.isArray(data)) return null;
    return { type: raw.event as ForceStreamEventType, data };
  } catch {
    return null;
  }
}
