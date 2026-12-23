import { CreateMemoryInput } from '../../../core/models/memory.model';
import { parseCsv, toCsv } from '../../../core/utils/csv.helpers';
import { GLOBAL_SCOPE_LABEL } from './memory-vm.helpers';

/**
 * Bulk memory import from a CSV file (the Memory Manager's "Bulk import").
 *
 * One row per memory, with a header row naming the columns (any order, case-insensitive; unknown
 * columns are ignored). Only `content` is required:
 *
 * | column | values |
 * | --- | --- |
 * | `content` | the memory text |
 * | `level` | `user` (alias `global`), `personality` or `thread`; blank infers it from the columns below |
 * | `personality` | a personality's name or ID, for level `personality` |
 * | `thread_id` | a thread ID (from the thread's URL), for level `thread` |
 * | `confidence` | `low`, `medium` or `high`; blank uses the server default |
 * | `starred` | `true`/`false` (also `yes`/`no`, `1`/`0`); blank is not starred |
 *
 * Rows are validated here so the per-row summary can say what is wrong before anything is sent;
 * the server still has the last word (e.g. a thread ID that is not yours).
 */

export const MEMORY_IMPORT_COLUMNS = ['content', 'level', 'personality', 'thread_id', 'confidence', 'starred'] as const;

/** Rows per file; larger lists can be split across files. */
export const MEMORY_IMPORT_MAX_ROWS = 500;

export const MEMORY_IMPORT_TEMPLATE_FILENAME = 'memory-import-template.csv';

export interface MemoryImportPersonality {
  id: string;
  label: string;
}

export interface MemoryImportRow {
  /** Spreadsheet row number (the header is row 1). */
  rowNumber: number;
  content: string;
  /** Where the memory will be used, e.g. "User (every personality)", "Personality: Nova". */
  targetLabel: string;
  /** Set when the row is valid and ready to send. */
  input: CreateMemoryInput | null;
  /** Why the row will not be imported. */
  error: string | null;
}

export interface MemoryImportParseResult {
  rows: MemoryImportRow[];
  /** A problem with the file as a whole (no header, too many rows); `rows` is then empty. */
  fileError: string | null;
}

const UUID_PATTERN = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const TRUE_VALUES = new Set(['true', 'yes', 'y', '1']);
const FALSE_VALUES = new Set(['false', 'no', 'n', '0', '']);

/**
 * The downloadable template: the header plus two example rows to replace. The personality example
 * uses one of the user's own personalities when there is one, so the template imports as is.
 * A UTF-8 byte order mark makes Excel read non-ASCII text correctly.
 */
export function buildMemoryImportTemplate(personalities: ReadonlyArray<MemoryImportPersonality>): string {
  const personalityName = personalities[0]?.label ?? 'Your personality name';
  return (
    '﻿' +
    toCsv([
      [...MEMORY_IMPORT_COLUMNS],
      ['Prefers metric units (km, kg, Celsius)', 'user', '', '', 'high', 'false'],
      ['Is learning Spanish and wants to practise in conversation', 'personality', personalityName, '', '', 'true'],
    ])
  );
}

/** Parses and validates an import file. Blank rows are skipped. */
export function parseMemoryImportCsv(text: string, personalities: ReadonlyArray<MemoryImportPersonality>): MemoryImportParseResult {
  const records = parseCsv(text);
  const headerIndex = records.findIndex(record => !isBlankRecord(record));
  if (headerIndex < 0) {
    return { rows: [], fileError: 'The file is empty.' };
  }

  const header = records[headerIndex].map(name => name.trim().toLowerCase());
  const column = (name: (typeof MEMORY_IMPORT_COLUMNS)[number]) => header.indexOf(name);
  if (column('content') < 0) {
    return {
      rows: [],
      fileError: `The first row must name the columns, including "content" (expected: ${MEMORY_IMPORT_COLUMNS.join(', ')}).`,
    };
  }

  const dataRows = records
    .map((record, index) => ({ record, rowNumber: index + 1 }))
    .slice(headerIndex + 1)
    .filter(({ record }) => !isBlankRecord(record));
  if (dataRows.length === 0) {
    return { rows: [], fileError: 'The file has a header but no memories.' };
  }
  if (dataRows.length > MEMORY_IMPORT_MAX_ROWS) {
    return {
      rows: [],
      fileError: `The file has ${dataRows.length} memories; import at most ${MEMORY_IMPORT_MAX_ROWS} at a time.`,
    };
  }

  const resolvePersonality = personalityResolver(personalities);
  const seenContent = new Map<string, number>();
  const cell = (record: string[], name: (typeof MEMORY_IMPORT_COLUMNS)[number]) => {
    const index = column(name);
    return index < 0 ? '' : (record[index] ?? '').trim();
  };

  const rows = dataRows.map(({ record, rowNumber }) => {
    const row = validateRow(
      rowNumber,
      {
        content: cell(record, 'content'),
        level: cell(record, 'level').toLowerCase(),
        personality: cell(record, 'personality'),
        threadId: cell(record, 'thread_id'),
        confidence: cell(record, 'confidence').toLowerCase(),
        starred: cell(record, 'starred').toLowerCase(),
      },
      resolvePersonality,
    );

    if (!row.error) {
      const key = row.content.toLowerCase();
      const firstRow = seenContent.get(key);
      if (firstRow !== undefined) {
        return { ...row, input: null, error: `Same content as row ${firstRow}` };
      }
      seenContent.set(key, rowNumber);
    }
    return row;
  });

  return { rows, fileError: null };
}

interface RawRow {
  content: string;
  level: string;
  personality: string;
  threadId: string;
  confidence: string;
  starred: string;
}

type PersonalityLookup = (value: string) => { personality: MemoryImportPersonality } | { error: string };

function validateRow(rowNumber: number, raw: RawRow, resolvePersonality: PersonalityLookup): MemoryImportRow {
  const invalid = (error: string, targetLabel = ''): MemoryImportRow => ({
    rowNumber,
    content: raw.content,
    targetLabel,
    input: null,
    error,
  });

  if (!raw.content) return invalid('Content is empty');

  const level = normalizeLevel(raw.level, raw);
  if (level === null) {
    return invalid(
      raw.level === 'summary'
        ? 'Summaries are written by checkpoints and cannot be imported'
        : `Unknown level "${raw.level}" (use user, personality or thread)`,
    );
  }

  if (!['', 'low', 'medium', 'high'].includes(raw.confidence)) {
    return invalid(`Unknown confidence "${raw.confidence}" (use low, medium or high)`);
  }
  if (!TRUE_VALUES.has(raw.starred) && !FALSE_VALUES.has(raw.starred)) {
    return invalid(`Unknown starred value "${raw.starred}" (use true or false)`);
  }

  const input: CreateMemoryInput = { content: raw.content, level, type: 'Context' };
  if (raw.confidence) input.confidence = raw.confidence as CreateMemoryInput['confidence'];
  if (TRUE_VALUES.has(raw.starred)) input.starred = true;

  switch (level) {
    case 'global':
      if (raw.personality) return invalid('A user memory has no personality; set level to personality or clear it');
      if (raw.threadId) return invalid('thread_id is only used with level thread');
      return { rowNumber, content: raw.content, targetLabel: GLOBAL_SCOPE_LABEL, input, error: null };
    case 'personality': {
      if (raw.threadId) return invalid('thread_id is only used with level thread');
      if (!raw.personality) return invalid('Level personality needs a personality name or ID');
      const match = resolvePersonality(raw.personality);
      if ('error' in match) return invalid(match.error);
      input.pinned_personality_id = match.personality.id;
      return { rowNumber, content: raw.content, targetLabel: `Personality: ${match.personality.label}`, input, error: null };
    }
    default: {
      if (raw.personality) return invalid('A thread memory has no personality; it uses the thread’s');
      if (!raw.threadId) return invalid('Level thread needs a thread_id');
      if (!UUID_PATTERN.test(raw.threadId)) return invalid(`"${raw.threadId}" is not a thread ID`);
      input.chat_id = raw.threadId.toLowerCase();
      return { rowNumber, content: raw.content, targetLabel: `Thread ${raw.threadId.slice(0, 8)}…`, input, error: null };
    }
  }
}

/** The stored level for a row; a blank level is inferred from which of personality/thread_id is set. */
function normalizeLevel(level: string, raw: RawRow): 'global' | 'personality' | 'thread' | null {
  switch (level) {
    case 'user':
    case 'global':
      return 'global';
    case 'personality':
      return 'personality';
    case 'thread':
      return 'thread';
    case '':
      if (raw.threadId && !raw.personality) return 'thread';
      if (raw.personality) return 'personality';
      return 'global';
    default:
      return null;
  }
}

function personalityResolver(personalities: ReadonlyArray<MemoryImportPersonality>): PersonalityLookup {
  return value => {
    const byId = personalities.find(personality => personality.id.toLowerCase() === value.toLowerCase());
    if (byId) return { personality: byId };
    const name = value.toLowerCase();
    const byName = personalities.filter(personality => personality.label.trim().toLowerCase() === name);
    if (byName.length === 1) return { personality: byName[0] };
    if (byName.length > 1) return { error: `Several personalities are named "${value}"; use its ID instead` };
    return { error: `No personality named "${value}"` };
  };
}

function isBlankRecord(record: string[]): boolean {
  return record.every(field => field.trim() === '');
}
