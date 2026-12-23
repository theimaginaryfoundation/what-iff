/**
 * Turns a tool call's saved strings into a short list of blocks to read (see ToolPayloadComponent):
 * label and value rows, text, lists, a before/after change, or JSON folded away. The common tools
 * have a view of their own; every other tool gets the generic one. Tool results are untrusted (web
 * pages, connectors), so blocks hold plain strings only: no HTML, and links that passed safeHttpUrl.
 */
import { AgentPromptChange } from '../../../core/models/job.model';
import { isRecord, isScalar, parseToolPayload } from './tool-call-format.helpers';

export interface PayloadRow {
  label: string;
  value: string;
  href?: string;
}

export interface PayloadListItem {
  title?: string;
  href?: string;
  /** Quiet details beside the title: a site, a date, a status. */
  meta: string[];
  text?: string;
}

export type PayloadBlock =
  | { kind: 'rows'; rows: PayloadRow[] }
  /** `prose` is Markdown-ish writing: its headings, bold and links are shown, never its images. */
  | { kind: 'text'; label?: string; text: string; prose?: boolean; muted?: boolean }
  | { kind: 'list'; label?: string; items: PayloadListItem[] }
  | { kind: 'code'; label?: string; lines: string[]; startLine: number }
  /** As the changes component takes it, so the array stays the same between renders. */
  | { kind: 'change'; changes: AgentPromptChange[] }
  | { kind: 'json'; label: string; json: string }
  | { kind: 'error'; text: string };

type JsonRecord = Record<string, unknown>;

/** Values up to this long sit on a row; longer ones are read as text. */
const ROW_MAX_CHARS = 120;
/** In a list, values up to this long sit beside the name. */
const DETAIL_MAX_CHARS = 60;
/** Objects nested deeper than this are folded as JSON rather than flattened. */
const MAX_DEPTH = 2;
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const ISO_DATE = /^\d{4}-\d{2}-\d{2}(T\d{2}:\d{2}(:\d{2}(\.\d+)?)?(Z|[+-]\d{2}:?\d{2})?)?$/;
/** Fields that hold writing, usually Markdown. */
const PROSE_KEYS = new Set(['content', 'output', 'answer', 'body', 'summary', 'prompt', 'message', 'text']);
const TITLE_KEYS = ['name', 'title', 'conversation_name', 'path', 'label', 'key', 'url'];
const TEXT_KEYS = ['snippet', 'description', 'summary', 'text', 'content', 'message', 'body'];
const STRUCTURED_CONTENT = /(?:^|\n)Structured content:\n/;

/** What the call was asked to do, in a sentence or a few rows. */
export function toolInputBlocks(toolName: string, raw: string, failed = false): PayloadBlock[] {
  const tool = toolKey(toolName);
  const value = parsePayload(raw);
  if (value === undefined) {
    const text = raw?.trim() ?? '';
    if (!text) return [];
    return tool === 'web_search' ? [sentence(`Searched for “${text}”`)] : [{ kind: 'text', text, muted: true }];
  }
  if (!isRecord(value)) return genericBlocks(value);
  switch (tool) {
    case 'web_search':
      return withSentence(value, 'query', query => `Searched for “${query}”`);
    case 'find_context':
      return withSentence(value, 'query', query => `Looked for “${query}”`, ['mode']);
    case 'fetch_page':
      return genericBlocks({ page: value['url'], ...omit(value, ['url']) });
    case 'update_memory':
      // The new text is in the result, as a change, unless there is no result.
      return genericBlocks(failed ? value : omit(value, ['content']));
    case 'list':
      return withSentence(value, 'kind', kind => `Listed ${humanizeKey(kind, false)}`);
    case 'agent_file_read': {
      const file = str(value['file']);
      if (!file || UUID.test(file)) return genericBlocks(omit(value, ['action']));
      const from = Number(value['start_line']) > 1 ? ` from line ${value['start_line']}` : '';
      const heading = str(value['heading']);
      return [sentence(value['action'] === 'search' ? `Looked in ${file}${heading ? ` for “${heading}”` : ''}` : `Read ${file}${from}`)];
    }
    case 'run_subagent':
      return [...textBlock(str(value['message']), { muted: true }), ...genericBlocks(omit(value, ['message', 'model']))];
    default:
      return genericBlocks(value);
  }
}

/**
 * What came back. Empty when there is nothing a reader would want (Raw still has all of it). `asked`
 * is the call's input, so the result does not repeat a name the reader has just seen there.
 */
export function toolOutputBlocks(toolName: string, raw: string, asked = ''): PayloadBlock[] {
  const tool = toolKey(toolName);
  const text = raw?.trim() ?? '';
  if (!text) return [];
  if (tool === 'load memory' || tool === 'load context') return memoryBlocks(text);
  const value = parsePayload(text);
  if (value === undefined) return textOutputBlocks(tool, text);
  if (!isRecord(value)) return genericBlocks(value);
  const specific = specificOutput(tool, value, asked);
  return specific ? [...errorBlocks(value), ...specific] : genericBlocks(value);
}

/** Why the call failed: the message first, then whatever else the error carried. */
export function toolErrorBlocks(raw: string): PayloadBlock[] {
  const text = raw?.trim() ?? '';
  if (!text) return [];
  const { before, json } = splitStructuredContent(text);
  const value = parsePayload(json ?? before);
  if (!isRecord(value)) return [{ kind: 'error', text }];
  if (before && json) return [{ kind: 'error', text: before }, foldedJson('Structured data', json)];
  const key = ['message', 'error', 'detail', 'description'].find(k => str(value[k]));
  if (key) return [{ kind: 'error', text: str(value[key]) }, ...genericBlocks(omit(value, [key]))];
  return [{ kind: 'error', text: 'The tool reported an error.' }, ...genericBlocks(value)];
}

function specificOutput(tool: string, value: JsonRecord, asked: string): PayloadBlock[] | null {
  switch (tool) {
    case 'web_search': {
      const results = records(value['results']);
      if (!results) return null;
      return [results.length ? { kind: 'list', items: results.map(webResult) } : sentence('No results.')];
    }
    case 'fetch_page': {
      const content = str(value['content']);
      if (!content) return null;
      const item = webResult(omit(value, ['content']));
      return [
        ...(item.title ? [{ kind: 'list' as const, items: [item] }] : []),
        { kind: 'text', text: content, prose: true },
        ...(value['truncated'] ? [sentence('Only the first part of the page was read.')] : []),
      ];
    }
    case 'find_context':
      return findContextBlocks(value);
    case 'list': {
      const items = records(value['items']);
      if (!items) return null;
      return [
        items.length ? { kind: 'list', items: items.map(listItem) } : sentence('Nothing found.'),
        ...genericBlocks(omit(value, ['items', 'kind', 'count', 'page', 'total_count', 'error'])),
      ];
    }
    case 'run_subagent': {
      const output = str(value['output']);
      return output ? [{ kind: 'text', text: output, prose: true }, ...genericBlocks(omit(value, ['output', 'error']))] : null;
    }
    case 'agent_file_read': {
      const content = value['content'];
      if (typeof content !== 'string') return null;
      const start = Number(value['start_line']) || 1;
      const file = isRecord(value['file']) ? value['file'] : {};
      const end = Number(value['end_line']) || 0;
      const total = Number(value['total_lines']) || 0;
      const part = total && end && (start > 1 || end < total) ? `Lines ${start} to ${end} of ${total}` : '';
      const path = str(file['path']);
      return [
        ...textBlock([asked.includes(path) ? '' : path, part].filter(Boolean).join(' · '), { muted: true }),
        { kind: 'code', lines: content.split('\n'), startLine: start },
        ...textBlock(str(value['note']), { muted: true }),
      ];
    }
    default:
      return null;
  }
}

/** The answer first, then what it rests on, grouped by where it came from. */
function findContextBlocks(value: JsonRecord): PayloadBlock[] {
  const out: PayloadBlock[] = textBlock(str(value['answer']), { prose: true });
  const memories = Array.isArray(value['memories']) ? value['memories'].filter(m => typeof m === 'string') : [];
  if (memories.length) out.push({ kind: 'list', label: 'Memories', items: memories.map(m => memoryItem(m)) });

  const groups = new Map<string, PayloadListItem[]>();
  for (const chunk of records(value['chunks']) ?? []) {
    const type = str(chunk['source_type']);
    const label = type === 'file' ? 'Files' : type === 'summary' ? 'Conversation summaries' : 'Conversations';
    const items = groups.get(label) ?? [];
    items.push({ title: str(chunk['name']) || undefined, meta: [], text: str(chunk['text']) || undefined });
    groups.set(label, items);
  }
  for (const conversation of records(value['conversations']) ?? []) {
    const messages = records(conversation['messages']) ?? [];
    const lines = messages.map(m => [str(m['origin']), str(m['text'])].filter(Boolean).join(': '));
    const items = groups.get('Conversations') ?? [];
    items.push({
      title: str(conversation['conversation_name']) || 'Conversation',
      meta: messages.length ? [formatDate(str(messages[0]['sent_at']), false)].filter(Boolean) : [],
      text: [str(conversation['summary']), ...lines].filter(Boolean).join('\n') || undefined,
    });
    groups.set('Conversations', items);
  }
  for (const [label, items] of groups) out.push({ kind: 'list', label, items });

  const shown = ['mode', 'search_type', 'answer', 'memories', 'chunks', 'conversations', 'error'];
  const paging = ['has_more', 'page', 'total_count', 'next_page_token', 'time_scope', 'sources'];
  out.push(...genericBlocks(omit(value, [...shown, ...paging])));
  return out.length || str(value['error']) ? out : [sentence('Nothing found.')];
}

/**
 * The automatic recall before a reply: a header, then entries with a blank line between them. A
 * memory can have blank lines of its own, so an entry runs to its [stored_at=…] note when it has one.
 */
function memoryBlocks(text: string): PayloadBlock[] {
  const [body, retrieved = ''] = text.replace(/^Retrieved (memories|context):\s*/, '').split(/(?:^|\n\n)\s*Also retrieved:\s*/);
  const memories: PayloadListItem[] = [];
  let rest = /^Retrieved context:/.test(text) ? '' : body;
  const context = [/^Retrieved context:/.test(text) ? body : '', retrieved].filter(Boolean).join('\n\n');
  const note = /^\s*Note on recalled memories:[^\n]*(\n\n|$)/;
  rest = rest.replace(note, '');
  const entry = /([\s\S]*?\[stored_at=[^\]]*\])\s*(?:\n\n|$)/y;
  let end = 0;
  for (let m = entry.exec(rest); m && m[0]; m = entry.exec(rest)) {
    const content = m[1].replace(note, '');
    memories.push(memoryItem(content));
    end = entry.lastIndex;
  }
  // What is left has no note: the reader's name line, or an entry a live preview cut short.
  for (const part of rest.slice(end).split(/\n\n+/)) if (part.trim()) memories.push(memoryItem(part));
  const others = context.split(/\n\n+/).filter(part => part.trim());
  const out: PayloadBlock[] = [];
  if (memories.length) out.push({ kind: 'list', items: memories });
  if (others.length) out.push({ kind: 'list', label: memories.length ? 'Also retrieved' : undefined, items: others.map(contextItem) });
  return out.length ? out : [sentence('Nothing was recalled.')];
}

/** `content [stored_at=… age_days=… confidence=…]` as the memory with a quiet date. */
export function memoryItem(raw: string): PayloadListItem {
  const m = /\s*\[stored_at=([^\s\]]*)([^\]]*)\]?…?\s*$/.exec(raw);
  if (!m) return { meta: [], text: raw.trim() };
  const meta = [formatDate(m[1], false)];
  if (/source=external/.test(m[2])) meta.push('from someone else, unverified');
  if (/archived/.test(m[2])) meta.push('archived');
  return { meta: meta.filter(Boolean), text: raw.slice(0, m.index).trim() };
}

/** `- entity "Name": text [read: …]`, without the call that reads it in full. */
function contextItem(raw: string): PayloadListItem {
  const text = raw
    .trim()
    .replace(/^- /, '')
    .replace(/\s*\[read: .*\]$/, '');
  return { meta: [], text: text.charAt(0).toUpperCase() + text.slice(1) };
}

function textOutputBlocks(tool: string, text: string): PayloadBlock[] {
  if (tool === 'web_search') {
    const links = nativeSearchResults(text);
    if (links.length) return [{ kind: 'list', items: links }];
  }
  const { before, json } = splitStructuredContent(text);
  if (json === undefined) return textBlock(text);
  // A connector that sent data and no text: show the data itself rather than a closed fold.
  if (!before) {
    const blocks = genericBlocks(parsePayload(json));
    if (blocks.length) return blocks;
  }
  return [...textBlock(before), foldedJson('Structured data', json)];
}

/** A connector's text, and the data its reply appended under "Structured content:". */
function splitStructuredContent(text: string): { before: string; json?: string } {
  const m = STRUCTURED_CONTENT.exec(text);
  const json = m ? text.slice(m.index + m[0].length).trim() : '';
  if (!m || !/^[[{]/.test(json)) return { before: text };
  return { before: text.slice(0, m.index).trim(), json };
}

/** A model vendor's own web search is saved as text, with a line `- Title (https://…)` per source. */
function nativeSearchResults(text: string): PayloadListItem[] {
  const seen = new Set<string>();
  const items: PayloadListItem[] = [];
  let current: PayloadListItem | null = null;
  for (const line of text.split('\n')) {
    const m = /^- (?:(.+) \()?(https?:\/\/[^\s]+?)\)?$/.exec(line.trim());
    if (m) {
      const href = safeHttpUrl(m[2]);
      current = null;
      if (!href || seen.has(href)) continue;
      seen.add(href);
      current = { title: m[1]?.trim() || domainOf(href), href, meta: m[1] ? [domainOf(href)] : [] };
      items.push(current);
    } else if (current && /^ {2}\S/.test(line)) {
      current.text = line.trim();
    }
  }
  return items;
}

/** Any JSON value, read by its shape. */
function genericBlocks(value: unknown, prefix = '', depth = 0): PayloadBlock[] {
  if (Array.isArray(value)) return value.length ? [arrayBlock(value, prefix || undefined)] : [];
  if (isScalar(value)) return textBlock(formatValue(value), { label: prefix || undefined });
  if (!isRecord(value)) return [];

  const out: PayloadBlock[] = errorBlocks(value);
  const rows: PayloadRow[] = [];
  const longer: PayloadBlock[] = [];
  const pair = changeIn(value);
  if (pair) longer.push(pair.block);
  for (const [key, item] of Object.entries(value)) {
    if (pair?.keys.includes(key) || isNoise(key, item)) continue;
    const label = prefix ? `${prefix} ${humanizeKey(key, false)}` : humanizeKey(key);
    if (Array.isArray(item) && item.every(isScalar)) {
      const joined = item.map(formatValue).join(', ');
      if (joined.length <= ROW_MAX_CHARS) rows.push({ label, value: joined || 'None' });
      else longer.push(arrayBlock(item, label));
    } else if (Array.isArray(item)) {
      longer.push(arrayBlock(item, label));
    } else if (isRecord(item)) {
      longer.push(...(depth < MAX_DEPTH ? genericBlocks(item, label, depth + 1) : [foldedJson(label, JSON.stringify(item))]));
    } else if (typeof item === 'string' && (item.length > ROW_MAX_CHARS || item.trim().includes('\n'))) {
      longer.push(...textBlock(item, { label, prose: PROSE_KEYS.has(key) }));
    } else if (isScalar(item)) {
      rows.push(row(label, item));
    }
  }
  if (rows.length) out.push(rowsOf(rows));
  return [...out, ...longer];
}

/** A before/after pair in an object: `before` with `after`, or with the `content` it became. */
function changeIn(value: JsonRecord): { block: PayloadBlock; keys: string[] } | null {
  const afterKey = ['after', 'content'].find(key => typeof value[key] === 'string');
  if (!afterKey || !str(value['before'])) return null;
  return {
    block: {
      kind: 'change',
      changes: [{ field: 'text', label: 'What changed', before: str(value['before']), after: str(value[afterKey]), long: true }],
    },
    keys: ['before', afterKey],
  };
}

function arrayBlock(items: unknown[], label?: string): PayloadBlock {
  return { kind: 'list', label, items: items.map(item => (isRecord(item) ? listItem(item) : { meta: [], text: plain(item) })) };
}

/** An object in a list: its name, up to three short details, then its description and anything longer. */
function listItem(item: JsonRecord): PayloadListItem {
  const titleKey = TITLE_KEYS.find(key => str(item[key]));
  const textKey = TEXT_KEYS.find(key => key !== titleKey && str(item[key]));
  const others = Object.entries(item).filter(
    ([key, value]) => key !== titleKey && key !== textKey && key !== 'url' && isScalar(value) && !isNoise(key, value),
  );
  const isShort = ([, value]: [string, unknown]) => String(value).length <= DETAIL_MAX_CHARS;
  const meta = others
    .filter(isShort)
    .slice(0, 3)
    // A yes/no or a number means nothing without its name; a word or a date usually does.
    .map(([key, value]) => (typeof value === 'string' ? formatValue(value) : `${humanizeKey(key)}: ${plain(value)}`));
  const longer = others.filter(entry => !isShort(entry)).map(([key, value]) => `${humanizeKey(key)}: ${plain(value)}`);
  const title = titleKey ? str(item[titleKey]) : undefined;
  const text = [textKey ? str(item[textKey]) : '', ...longer].filter(Boolean).join('\n') || undefined;
  return { title, href: safeHttpUrl(item['url']), meta, text: title || text || meta.length ? text : JSON.stringify(item) };
}

function webResult(item: JsonRecord): PayloadListItem {
  const href = safeHttpUrl(item['url']);
  return {
    title: str(item['title']) || (href ? domainOf(href) : str(item['url'])) || undefined,
    href,
    meta: [href ? domainOf(href) : '', formatDate(str(item['published']))].filter(Boolean),
    text: str(item['snippet']) || undefined,
  };
}

function errorBlocks(value: JsonRecord): PayloadBlock[] {
  const text = str(value['error']);
  return text ? [{ kind: 'error', text }] : [];
}

/** Fields a reader has no use for: nothing in them, an internal id, or "it worked". Raw has them. */
function isNoise(key: string, value: unknown): boolean {
  if (value === null || value === undefined || (typeof value === 'string' && !value.trim())) return true;
  if (/(^|_)ids?$|token$/i.test(key) || (typeof value === 'string' && UUID.test(value))) return true;
  // Shown on its own by errorBlocks.
  if (key === 'error') return typeof value === 'string';
  return key === 'success' && value === true;
}

function withSentence(value: JsonRecord, key: string, say: (text: string) => string, hidden: string[] = []): PayloadBlock[] {
  const text = str(value[key]);
  return [...(text ? [sentence(say(text))] : []), ...genericBlocks(omit(value, [...(text ? [key] : []), ...hidden]))];
}

const sentence = (text: string): PayloadBlock => ({ kind: 'text', text, muted: true });
const rowsOf = (rows: PayloadRow[]): PayloadBlock => ({ kind: 'rows', rows });
const foldedJson = (label: string, json: string): PayloadBlock => ({ kind: 'json', label, json });

function row(label: string, value: string | number | boolean): PayloadRow {
  return { label, value: formatValue(value), href: safeHttpUrl(value) };
}

function textBlock(text: string, extra: { label?: string; prose?: boolean; muted?: boolean } = {}): PayloadBlock[] {
  return text.trim() ? [{ kind: 'text', text: text.trim(), ...extra }] : [];
}

/** The tool's name as the views are keyed: lowercase, any spelling the server has used. */
function toolKey(name: string): string {
  return name.trim().toLowerCase();
}

function parsePayload(raw: string): unknown {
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

function domainOf(url: string): string {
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

function formatValue(value: string | number | boolean): string {
  if (typeof value === 'boolean') return value ? 'Yes' : 'No';
  return typeof value === 'string' ? (ISO_DATE.test(value.trim()) && formatDate(value.trim())) || value.trim() : String(value);
}

/** A stored timestamp in the reader's own zone; a date alone names a day, so it stays that day. */
function formatDate(value: string, withTime = true): string {
  if (!ISO_DATE.test(value)) return '';
  const dateOnly = !value.includes('T');
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return '';
  return date.toLocaleString(undefined, {
    dateStyle: 'medium',
    ...(dateOnly ? { timeZone: 'UTC' } : withTime ? { timeStyle: 'short' } : {}),
  });
}

function plain(value: unknown): string {
  return isScalar(value) ? formatValue(value) : JSON.stringify(value);
}

function str(value: unknown): string {
  return typeof value === 'string' ? value.trim() : '';
}

function records(value: unknown): JsonRecord[] | null {
  return Array.isArray(value) ? value.filter(isRecord) : null;
}

function omit(value: JsonRecord, keys: string[]): JsonRecord {
  return Object.fromEntries(Object.entries(value).filter(([key]) => !keys.includes(key)));
}

/** A run of text on one line: plain, emphasised, or a link. */
export interface TextPart {
  text: string;
  strong?: boolean;
  href?: string;
}

export interface TextLine {
  heading?: boolean;
  bullet?: boolean;
  parts: TextPart[];
}

const LINK = /(!?)\[([^[\]\n]*)\]\(([^()\s]*(?:\([^()\s]*\)[^()\s]*)*)(?:\s+"[^"\n]*")?\)/;
const BARE_URL = /https?:\/\/[^\s<>"'`]+/i;

/**
 * Text as lines of plain runs and web links. With `prose`, the Markdown a reader notices most is
 * read too: headings, bullets, bold and links. An image becomes its description, so nothing in a
 * tool's result makes the browser load anything.
 */
export function textLines(text: string, prose = false): TextLine[] {
  return text.split('\n').map(line => {
    if (!prose) return { parts: linkParts(line) };
    const heading = /^#{1,6}\s+(.*)$/.exec(line);
    if (heading) return { heading: true, parts: proseParts(heading[1]) };
    const bullet = /^\s*[-*+]\s+(.*)$/.exec(line);
    return bullet ? { bullet: true, parts: proseParts(bullet[1]) } : { parts: proseParts(line) };
  });
}

function proseParts(text: string): TextPart[] {
  return splitBy(text, new RegExp(`${LINK.source}|\\*\\*([^*\\n]+)\\*\\*`, 'g'), m => {
    if (m[4]) return [{ text: m[4], strong: true }];
    const [, image, label, url] = m;
    if (image) return label ? [{ text: `[Image: ${label}]` }] : [];
    const href = safeHttpUrl(url);
    return [{ text: label || url, ...(href ? { href } : {}) }];
  });
}

function linkParts(text: string): TextPart[] {
  return splitBy(text, new RegExp(BARE_URL.source, 'gi'), m => {
    // Punctuation after an address belongs to the sentence, and so does a bracket it did not open.
    let end = m[0].length;
    let unopened = m[0].split(')').length - m[0].split('(').length;
    while (/[.,;:!?]/.test(m[0][end - 1]) || (m[0][end - 1] === ')' && unopened-- > 0)) end--;
    const url = m[0].slice(0, end);
    const href = safeHttpUrl(url);
    const after = m[0].slice(url.length);
    return [{ text: url, ...(href ? { href } : {}) }, ...(after ? [{ text: after }] : [])];
  });
}

/** Splits text at each match; what lies between matches is searched for bare web addresses. */
function splitBy(text: string, pattern: RegExp, read: (m: RegExpMatchArray) => TextPart[]): TextPart[] {
  const between = (part: string): TextPart[] => {
    if (!part) return [];
    return pattern.source !== BARE_URL.source && BARE_URL.test(part) ? linkParts(part) : [{ text: part }];
  };
  const out: TextPart[] = [];
  let last = 0;
  for (const m of text.matchAll(pattern)) {
    out.push(...between(text.slice(last, m.index)), ...read(m));
    last = (m.index ?? 0) + m[0].length;
  }
  return [...out, ...between(text.slice(last))];
}
