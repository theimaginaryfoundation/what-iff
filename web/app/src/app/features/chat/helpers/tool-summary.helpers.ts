/**
 * The collapsed tool-call row's summary: what the call was about and what came of it, the way a
 * person would say it ("3 results for “red fox”"). Never an id, a `key: value` dump or a heading
 * with nothing after it; a call with nothing worth saying gets an empty summary.
 */
import { ToolCall, ToolCallStatus } from '../../../core/models/toolcall.model';
import { isRecord, parseToolPayload, toolCallDisplayName } from './tool-call-format.helpers';
import {
  JsonRecord,
  domainOf,
  formatValue,
  humanizeKey,
  isDate,
  isNoise,
  parsePayload,
  records,
  safeHttpUrl,
  splitStructuredContent,
  str,
  toolKey,
} from './tool-payload-values.helpers';
import { PayloadListItem, toolErrorBlocks, toolOutputBlocks } from './tool-payload.helpers';

/** The row cuts a summary to its width; this only keeps a long text out of the page. */
const MAX_CHARS = 140;
/** What a call was about is kept this short when its result follows, so the result stays in view. */
const SUBJECT_MAX_CHARS = 48;
const PATH_MAX_CHARS = 32;

const QUERY_KEYS = ['query', 'q', 'search'];
/** The arguments that say most about a call, the most telling first. */
const SUBJECT_KEYS = [
  ...['url', 'file', 'path', 'title', 'name', 'question', 'prompt', 'topic', 'message'],
  ...['content', 'text', 'reason', 'details', 'description'],
];
/** Settings: words for the tool, not about what the person wanted. */
const SETTING_KEYS = /(^|_)(action|mode|type|kind|format|status|scope|timezone|role|level|sort|order|language)$/;
const OUTCOME_KEYS = ['message', 'summary', 'status', 'result', 'note'];
/** Lists worth a "no results" when they are empty; other empty lists ("warnings") are not news. */
const RESULT_LISTS = ['results', 'items', 'matches', 'entities', 'memories'];

export function summarizeToolCall(
  call: Pick<ToolCall, 'tool_name' | 'tool_input' | 'tool_output' | 'tool_error'>,
  status: ToolCallStatus,
): string {
  if (status === 'error') return clip(errorSummary(call), MAX_CHARS);
  const tool = toolKey(call.tool_name);
  const input = parsePayload(call.tool_input);
  const output = status === 'running' ? '' : (call.tool_output?.trim() ?? '');
  if (tool === 'load memory' || tool === 'load context') return recallSummary(call.tool_name, output);
  if (tool === 'list') return listSummary(input, output);

  const query = queryOf(tool, input, call.tool_input);
  const count = countOf(tool, call.tool_name, output);
  if (query) {
    const about = `“${query}”`;
    if (count) return clip(`${count} for ${about}`, MAX_CHARS);
    return join(about, outcomeOf(output));
  }
  return join(subjectOf(tool, input, output) || (input === undefined ? firstLine(call.tool_input) : ''), count || outcomeOf(output));
}

function join(subject: string, result: string): string {
  if (!subject || !result) return clip(subject || result, MAX_CHARS);
  return clip(`${clip(subject, SUBJECT_MAX_CHARS)} · ${result}`, MAX_CHARS);
}

function queryOf(tool: string, input: unknown, raw: string): string {
  // A model vendor's own search saves its query as plain text.
  if (tool === 'web_search' && input === undefined) return raw?.trim() ?? '';
  return isRecord(input) ? (QUERY_KEYS.map(key => str(input[key])).find(Boolean) ?? '') : '';
}

function subjectOf(tool: string, input: unknown, output: string): string {
  if (tool === 'update_memory' && isRecord(input)) return firstLine(str(input['content']) || str(input['reason']));
  if (tool === 'agent_file_read' && isRecord(input) && isNoise('file', input['file'])) {
    // The file was named by its id; the result has its path.
    const result = parsePayload(output);
    const file = isRecord(result) && isRecord(result['file']) ? result['file'] : {};
    return str(file['path']);
  }
  return isRecord(input) ? tellingText(input) : '';
}

/** The argument that says most about a call: a known one, else the longest text, else one nested in it. */
function tellingText(value: JsonRecord, depth = 0): string {
  const usable = Object.entries(value).filter(([key, item]) => !isNoise(key, item));
  const known = SUBJECT_KEYS.map(key => usable.find(([k, item]) => k === key && str(item))).find(Boolean);
  if (known) return firstLine(str(known[1]));
  const texts = usable.filter(([key, item]) => str(item) && !SETTING_KEYS.test(key) && !isDate(str(item))).map(([, item]) => str(item));
  if (texts.length) return firstLine(texts.reduce((a, b) => (b.length > a.length ? b : a)));
  for (const [key, item] of usable) {
    if (SETTING_KEYS.test(key) || !Array.isArray(item)) continue;
    const words = item.filter(word => typeof word === 'string' && !isNoise('', word)).map(str);
    if (words.length) return words.join(', ');
  }
  if (depth > 0) return '';
  for (const [, item] of usable) {
    const inner = isRecord(item) ? item : records(item)?.[0];
    const text = inner ? tellingText(inner, depth + 1) : '';
    if (text) return text;
  }
  return '';
}

/** How many things came back, e.g. `3 results`; empty when the result is not a list or was cut short. */
function countOf(tool: string, name: string, output: string): string {
  if (!output || isCut(output)) return '';
  if (tool === 'web_search') {
    const results = listsIn(name, output).find(list => !list.label);
    if (results) return countLabel(results.items.length, 'results');
  }
  if (tool === 'find_context') {
    const found = listsIn(name, output);
    const total = found.reduce((n, list) => n + list.items.length, 0);
    if (total) return countLabel(total, found.length === 1 && found[0].label ? found[0].label.toLowerCase() : 'sources');
  }
  const { before, json } = splitStructuredContent(output);
  const value = parsePayload(json !== undefined && !before ? json : output);
  if (Array.isArray(value)) return countLabel(value.length, 'results');
  if (!isRecord(value)) return '';
  if (tool === 'find_context') return str(value['answer']) || str(value['error']) ? '' : 'Nothing found';
  if (tool === 'agent_file_read' && typeof value['content'] === 'string') return countLabel(value['content'].split('\n').length, 'lines');
  const lists = Object.entries(value).filter(([key, item]) => Array.isArray(item) && !isNoise(key, item) && /s$/.test(key));
  const list = lists.find(([, item]) => (item as unknown[]).length) ?? lists.find(([key]) => RESULT_LISTS.includes(key));
  return list ? countLabel((list[1] as unknown[]).length, humanizeKey(list[0], false), totalIn(value)) : '';
}

/** What a result says of itself, when it is not a list: its message or status, or its first line. */
function outcomeOf(output: string): string {
  if (!output || isCut(output)) return '';
  const { before, json } = splitStructuredContent(output);
  if (json !== undefined && before) return firstLine(before);
  const value = parsePayload(json ?? output);
  if (value === undefined) return firstLine(output);
  if (typeof value === 'string') return firstLine(value);
  if (!isRecord(value)) return '';
  // Some tools report a failure in a result that is otherwise a success.
  const key = ['error', ...OUTCOME_KEYS].find(k => str(value[k]) && !isNoise('', value[k]));
  return key ? firstLine(formatValue(str(value[key]))) : '';
}

function recallSummary(name: string, output: string): string {
  // A live preview may stop partway through the list, and a wrong count is worse than none.
  if (!output || output.endsWith('…')) return '';
  const [first, second] = listsIn(name, output);
  if (!first) return 'Nothing recalled';
  const onlyContext = /^Retrieved context:/.test(output);
  const memories = onlyContext ? 0 : first.items.length;
  const others = (onlyContext ? first : second)?.items.length ?? 0;
  if (!memories) return countLabel(others, 'items');
  return countLabel(memories, 'memories') + (others ? ` and ${countLabel(others, 'other items')}` : '');
}

function listSummary(input: unknown, output: string): string {
  const kind = isRecord(input) ? humanizeKey(str(input['kind']), false) : '';
  const value = output && !isCut(output) ? parsePayload(output) : undefined;
  if (!isRecord(value)) return capitalize(kind);
  if (str(value['error'])) return join(capitalize(kind), firstLine(str(value['error'])));
  const items = records(value['items']);
  return items ? countLabel(items.length, kind || 'items', totalIn(value)) : capitalize(kind);
}

function errorSummary(call: Pick<ToolCall, 'tool_name' | 'tool_error'>): string {
  const first = toolErrorBlocks(call.tool_error)[0];
  const text = first?.kind === 'error' ? firstLine(first.text) : '';
  // The row already says which tool it was, and that it failed.
  const prefix = `${toolCallDisplayName(call.tool_name)} failed: `;
  return capitalize(text.toLowerCase().startsWith(prefix) ? text.slice(prefix.length) : text);
}

function listsIn(name: string, output: string): { label?: string; items: PayloadListItem[] }[] {
  return toolOutputBlocks(name, output).filter(block => block.kind === 'list');
}

/** Whether output is JSON that a live preview cut off. Counting what arrived would count short. */
function isCut(output: string): boolean {
  return /^[[{]/.test(output) && output.endsWith('…') && parseToolPayload(output) === undefined;
}

function totalIn(value: JsonRecord): number {
  return Number(value['total_count'] ?? value['total']) || 0;
}

function countLabel(count: number, plural: string, total = 0): string {
  if (count === 0) return `No ${plural}`;
  if (total > count) return `${count} of ${total} ${plural}`;
  return `${count} ${count === 1 ? singular(plural) : plural}`;
}

function singular(plural: string): string {
  if (plural.endsWith('ies')) return `${plural.slice(0, -3)}y`;
  return plural.replace(/(ch|sh|ss|x)es$/, '$1').replace(/([^s])s$/, '$1');
}

/** The first line that says something: headings that only introduce what follows are passed over. */
function firstLine(text: string | null | undefined): string {
  const lines = (text ?? '')
    .split('\n')
    .map(line => line.replace(/^\s*(#{1,6}|[-*+])\s+/, '').trim())
    .filter(Boolean);
  const line = lines.find(l => !l.endsWith(':')) ?? '';
  return line.replace(/\*\*/g, '').replace(/https?:\/\/[^\s<>"')]+/gi, shortUrl);
}

/** An address as its site and the start of its path: `example.org/travel/kyoto`. */
function shortUrl(url: string): string {
  const [, address, end] = /^(.*?)([.,;:!?]*)$/.exec(url) ?? ['', url, ''];
  const href = safeHttpUrl(address);
  return href ? domainOf(href) + clip(new URL(href).pathname.replace(/\/$/, ''), PATH_MAX_CHARS) + end : url;
}

function capitalize(text: string): string {
  return text.charAt(0).toUpperCase() + text.slice(1);
}

function clip(text: string, max: number): string {
  const flat = text.replace(/\s+/g, ' ').trim();
  return flat.length > max ? `${flat.slice(0, max - 1).trimEnd()}…` : flat;
}
