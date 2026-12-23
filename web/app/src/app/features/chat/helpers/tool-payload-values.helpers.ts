/**
 * Reading the values in a tool call's saved strings: JSON whole or cut off, connector text with data
 * after it, addresses, dates and field names. Shared by the opened panel (tool-payload.helpers) and
 * the collapsed row's summary (tool-summary.helpers).
 */
import { isRecord, isScalar, parseToolPayload } from './tool-call-format.helpers';

export type JsonRecord = Record<string, unknown>;

export const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const ISO_DATE = /^\d{4}-\d{2}-\d{2}(T\d{2}:\d{2}(:\d{2}(\.\d+)?)?(Z|[+-]\d{2}:?\d{2})?)?$/;
const STRUCTURED_CONTENT = /(?:^|\n)Structured content:\n/;

/** The tool's name as the views are keyed: lowercase, any spelling the server has used. */
export function toolKey(name: string): string {
  return name.trim().toLowerCase();
}

export function parsePayload(raw: string): unknown {
  return parseToolPayload(raw) ?? parseCutJson(raw);
}

/**
 * The part that arrived of JSON a live preview cut off (it ends in "…"): the text being written is
 * closed, or the unfinished field dropped, and open brackets closed. Undefined for anything else.
 */
export function parseCutJson(raw: string): unknown {
  const trimmed = raw?.trim() ?? '';
  if (!/^[[{]/.test(trimmed) || !trimmed.endsWith('…')) return undefined;
  const text = trimmed.slice(0, -1);
  const open: string[] = [];
  let inString = false;
  let escaped = false;
  let whole = '';
  const closers = () => [...open].reverse().join('');
  for (let i = 0; i < text.length; i++) {
    const ch = text[i];
    if (inString) {
      if (escaped) escaped = false;
      else if (ch === '\\') escaped = true;
      else if (ch === '"') inString = false;
      continue;
    }
    if (ch === '"') inString = true;
    else if (ch === '{' || ch === '[') open.push(ch === '{' ? '}' : ']');
    else if (ch === '}' || ch === ']') open.pop();
    if ('{[}]'.includes(ch)) whole = text.slice(0, i + 1) + closers();
    else if (ch === ',') whole = text.slice(0, i) + closers();
  }
  const closed = `${escaped ? text.slice(0, -1) : text}…"${closers()}`;
  return (inString ? tryParse(closed) : undefined) ?? tryParse(whole);
}

function tryParse(text: string): unknown {
  try {
    return JSON.parse(text);
  } catch {
    return undefined;
  }
}

/**
 * JSON laid out for reading by changing only the space between its tokens. Unlike a parse and
 * stringify, long numbers and repeated keys stay exactly as they were sent, and cut-off JSON works.
 */
export function indentJson(raw: string): string {
  const text = raw?.trim() ?? '';
  if (!/^[[{]/.test(text)) return raw ?? '';
  const out: string[] = [];
  let depth = 0;
  let justOpened = false;
  const newline = () => `\n${'  '.repeat(Math.max(depth, 0))}`;
  for (const [token] of text.matchAll(/"(?:[^"\\]|\\[\s\S])*"?|[{}[\],:]|[^\s"{}[\],:]+/g)) {
    const closes = token === '}' || token === ']';
    if (closes) depth--;
    // An empty pair stays together; otherwise a bracket's contents and its end start new lines.
    if (closes !== justOpened) out.push(newline());
    justOpened = token === '{' || token === '[';
    if (justOpened) depth++;
    if (token === ',') out.push(token, newline());
    else out.push(token === ':' ? ': ' : token);
  }
  return out.join('');
}

/** The address when it is a web one; anything else (javascript:, data:, a bare path) is no link. */
export function safeHttpUrl(value: unknown): string | undefined {
  if (typeof value !== 'string' || !/^\s*https?:\/\//i.test(value)) return undefined;
  try {
    return new URL(value.trim()).href;
  } catch {
    return undefined;
  }
}

export function domainOf(url: string): string {
  return new URL(url).hostname.replace(/^www\./, '');
}

/** `next_start_line` → `Next start line`. */
export function humanizeKey(key: string, capital = true): string {
  const words = key
    .replace(/([a-z\d])([A-Z])/g, '$1 $2')
    .replace(/[_-]+/g, ' ')
    .trim()
    .toLowerCase()
    .replace(/\b(url|id|mcp|api)\b/g, word => word.toUpperCase());
  return capital ? words.charAt(0).toUpperCase() + words.slice(1) : words;
}

export function formatValue(value: string | number | boolean): string {
  if (typeof value === 'boolean') return value ? 'Yes' : 'No';
  return typeof value === 'string' ? (ISO_DATE.test(value.trim()) && formatDate(value.trim())) || value.trim() : String(value);
}

/** A stored timestamp in the reader's own zone; a date alone names a day, so it stays that day. */
export function formatDate(value: string, withTime = true): string {
  if (!ISO_DATE.test(value)) return '';
  const dateOnly = !value.includes('T');
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return '';
  return date.toLocaleString(undefined, {
    dateStyle: 'medium',
    ...(dateOnly ? { timeZone: 'UTC' } : withTime ? { timeStyle: 'short' } : {}),
  });
}

export function plain(value: unknown): string {
  return isScalar(value) ? formatValue(value) : JSON.stringify(value);
}

export function str(value: unknown): string {
  return typeof value === 'string' ? value.trim() : '';
}

export function records(value: unknown): JsonRecord[] | null {
  return Array.isArray(value) ? value.filter(isRecord) : null;
}

export function omit(value: JsonRecord, keys: string[]): JsonRecord {
  return Object.fromEntries(Object.entries(value).filter(([key]) => !keys.includes(key)));
}

/** Fields a reader has no use for: nothing in them, an internal id, or "it worked". Raw has them. */
export function isNoise(key: string, value: unknown): boolean {
  if (value === null || value === undefined || (typeof value === 'string' && !value.trim())) return true;
  if (/(^|_)ids?$|token$/i.test(key) || (typeof value === 'string' && UUID.test(value))) return true;
  // Shown on its own by errorBlocks.
  if (key === 'error') return typeof value === 'string';
  return key === 'success' && value === true;
}

/** A connector's text, and the data its reply appended under "Structured content:". */
export function splitStructuredContent(text: string): { before: string; json?: string } {
  const m = STRUCTURED_CONTENT.exec(text);
  const json = m ? text.slice(m.index + m[0].length).trim() : '';
  if (!m || !/^[[{]/.test(json)) return { before: text };
  return { before: text.slice(0, m.index).trim(), json };
}

export function isDate(value: string): boolean {
  return ISO_DATE.test(value);
}
