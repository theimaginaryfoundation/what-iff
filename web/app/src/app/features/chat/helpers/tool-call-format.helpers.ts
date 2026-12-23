/**
 * Display formatting for tool-call names and inputs, shared by the inline tool-call rows and the
 * context panel's tools tab. Tool payloads are usually JSON
 * strings (sometimes JSON-encoded twice), but can be plain text; everything here degrades to the
 * raw text when parsing fails.
 */

/** Input summaries stay within a line or two of the tools tab. */
const SUMMARY_MAX_CHARS = 96;
/** Argument names that best describe what a call is doing, in preference order. */
const PRIMARY_INPUT_KEYS = ['query', 'q', 'search', 'url', 'path', 'name', 'title', 'topic', 'prompt', 'id'];

/** Parses a tool payload as JSON, unwrapping one level of JSON-in-a-string. Undefined if not JSON. */
export function parseToolPayload(raw: string | null | undefined): unknown {
  const text = raw?.trim();
  if (!text || !/^[[{"]/.test(text)) return undefined;
  try {
    const parsed: unknown = JSON.parse(text);
    if (typeof parsed === 'string') {
      const inner = parsed.trim();
      if (/^[[{]/.test(inner)) {
        try {
          return JSON.parse(inner);
        } catch {
          return parsed;
        }
      }
    }
    return parsed;
  } catch {
    return undefined;
  }
}

/** A short "what is this call doing" line from its arguments, e.g. `"fox"` or `limit: 5, tag: work`. */
export function summarizeToolInput(raw: string | null | undefined): string {
  const parsed = parseToolPayload(raw);
  if (parsed === undefined) return clip(raw);
  if (!isRecord(parsed)) return clip(typeof parsed === 'string' ? parsed : JSON.stringify(parsed));

  for (const key of PRIMARY_INPUT_KEYS) {
    const value = parsed[key];
    if (typeof value === 'string' && value.trim()) return clip(`"${value.trim()}"`);
  }
  const scalars = Object.entries(parsed)
    .filter(([, value]) => isScalar(value) && String(value).trim() !== '')
    .slice(0, 2)
    .map(([key, value]) => `${key}: ${String(value).trim()}`);
  return clip(scalars.join(', '));
}

/** `recall_memories` → `Recall Memories`. */
export function friendlyToolName(name: string): string {
  return name
    .split(/[_-]/)
    .filter(Boolean)
    .map(part => part.charAt(0).toUpperCase() + part.slice(1))
    .join(' ');
}

/** How a tool call's name is shown in the chat: `recall_memories` → `recall memories`. */
export function toolCallDisplayName(name: string): string {
  return friendlyToolName(name.trim()).toLowerCase();
}

/** Whether a saved (settled) tool call failed. */
export function toolCallFailed(call: { tool_error?: string | null }): boolean {
  return !!call.tool_error?.trim();
}

function clip(text: string | null | undefined): string {
  const flat = (text ?? '').replace(/\s+/g, ' ').trim();
  return flat.length > SUMMARY_MAX_CHARS ? `${flat.slice(0, SUMMARY_MAX_CHARS - 1)}…` : flat;
}

export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

export function isScalar(value: unknown): value is string | number | boolean {
  return typeof value === 'string' || typeof value === 'number' || typeof value === 'boolean';
}
