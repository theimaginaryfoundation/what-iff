import { Params } from '@angular/router';

import { MemoryFilters, MemoryProvenance, MemorySort } from '../../../core/models/memory.model';

export type MemoryScopeFilter = 'all' | 'user' | 'chat';
export type MemoryLevelFilter = 'all' | 'global' | 'personality' | 'thread' | 'summary';
/**
 * Active / Archived are status filters; Summaries is a dedicated view of checkpoint summaries, and
 * Entities shows the agent-written entity wiki (ADR 0x034) instead of memories.
 */
export type MemoryStatusFilter = 'active' | 'inactive' | 'summaries' | 'entities';
/** `all` sends no provenance filter; `external` lists what was learned in relay threads (Discord, Buzz or Slack). */
export type MemoryProvenanceFilter = 'all' | MemoryProvenance;
/** Persona-filter sentinel for unpinned User memories shared across all personas. */
export const GLOBAL_PERSONALITY_FILTER = '__global__';

export interface MemoryViewFilters {
  scope: MemoryScopeFilter;
  level: MemoryLevelFilter;
  status: MemoryStatusFilter;
  sort: MemorySort;
  provenance: MemoryProvenanceFilter;
  query: string;
  /**
   * Whose memories to list: blank for everyone's, {@link GLOBAL_PERSONALITY_FILTER}, one personality
   * id, or several joined by commas. The same text is the URL's `personality_id`.
   */
  personalityId: string;
  chatId: string;
  minDate: string;
  maxDate: string;
}

export const DEFAULT_MEMORY_VIEW_FILTERS: MemoryViewFilters = {
  scope: 'user',
  level: 'all',
  status: 'active',
  sort: 'created_desc',
  provenance: 'all',
  query: '',
  personalityId: '',
  chatId: '',
  minDate: '',
  maxDate: '',
};

/** The personalities a filter picks out; empty for everyone's memories and for the global ones. */
export function filteredPersonalityIds(filters: Pick<MemoryViewFilters, 'personalityId'>): string[] {
  if (filters.personalityId === GLOBAL_PERSONALITY_FILTER) return [];
  return filters.personalityId
    .split(',')
    .map(id => id.trim())
    .filter(id => id.length > 0);
}

export function parseQueryParams(params: Params): MemoryViewFilters {
  const scope = normalizeScope(params['scope']);
  let level = normalizeLevel(params['level']);
  let status = normalizeStatus(params['status']);

  // Legacy deep links used level=summary; treat that as the Summaries status tab.
  if (status === 'summaries' || level === 'summary') {
    status = 'summaries';
    level = 'all';
  }

  const dates = normalizeDateRange(String(params['min_date'] ?? '').trim(), String(params['max_date'] ?? '').trim());

  return {
    scope,
    level,
    status,
    sort: normalizeSort(params['sort']),
    provenance: normalizeProvenance(params['provenance']) ?? 'all',
    query: String(params['query'] ?? '').trim(),
    personalityId: String(params['personality_id'] ?? '').trim(),
    chatId: String(params['chat'] ?? params['chat_id'] ?? '').trim(),
    minDate: dates.minDate,
    maxDate: dates.maxDate,
  };
}

export function serializeFilters(filters: MemoryViewFilters): Params {
  const params: Params = {};
  if (filters.scope !== 'all') params['scope'] = filters.scope;
  if (filters.status === 'summaries') {
    params['status'] = 'summaries';
  } else {
    if (filters.level !== 'all' && filters.level !== 'summary') params['level'] = filters.level;
    if (filters.status !== 'active') params['status'] = filters.status;
  }
  if (filters.sort !== 'created_desc') params['sort'] = filters.sort;
  if (filters.provenance !== 'all') params['provenance'] = filters.provenance;
  if (filters.query.trim()) params['query'] = filters.query.trim();
  if (filters.personalityId.trim()) params['personality_id'] = filters.personalityId.trim();
  if (filters.chatId.trim()) params['chat'] = filters.chatId.trim();
  const dates = normalizeDateRange(filters.minDate, filters.maxDate);
  if (dates.minDate) params['min_date'] = dates.minDate;
  if (dates.maxDate) params['max_date'] = dates.maxDate;
  return params;
}

export function toApiFilters(filters: MemoryViewFilters): MemoryFilters {
  const api: MemoryFilters = {};
  if (filters.query.trim()) api.query = filters.query.trim();
  api.sort = filters.sort;
  if (filters.provenance !== 'all') api.provenance = filters.provenance;
  const personalityIds = filteredPersonalityIds(filters);
  if (filters.personalityId === GLOBAL_PERSONALITY_FILTER) {
    api.global_only = true;
  } else if (personalityIds.length > 0) {
    api.pinned_personality_ids = personalityIds;
  }
  if (filters.chatId.trim()) api.chat_id = filters.chatId.trim();

  const dates = normalizeDateRange(filters.minDate, filters.maxDate);
  if (dates.minDate) api.min_date = `${dates.minDate}T00:00:00.000Z`;
  if (dates.maxDate) api.max_date = `${dates.maxDate}T23:59:59.999Z`;

  if (filters.status === 'summaries') {
    api.level = 'summary';
    api.status = 'active';
    return api;
  }

  // The Entities tab loads entities, not memories (MemoryViewService.load skips it).
  api.status = filters.status === 'entities' ? 'active' : filters.status;
  if (filters.scope === 'user') {
    api.scope = 'User';
  }
  const resolvedLevel = resolveLevel(filters);
  if (resolvedLevel) {
    api.level = resolvedLevel;
  }
  return api;
}

/** YYYY-MM-DD only; drops invalid values and clamps an inverted range. */
export function normalizeDateRange(minDate: string, maxDate: string): { minDate: string; maxDate: string; error: string | null } {
  let min = sanitizeIsoDate(minDate);
  let max = sanitizeIsoDate(maxDate);
  let error: string | null = null;

  if (minDate.trim() && !min) {
    error = 'Start date must be a valid date (YYYY-MM-DD).';
  } else if (maxDate.trim() && !max) {
    error = 'End date must be a valid date (YYYY-MM-DD).';
  }

  if (min && max && min > max) {
    max = min;
    error = 'End date can’t be before start date — adjusted To to match From.';
  }

  return { minDate: min, maxDate: max, error };
}

function sanitizeIsoDate(raw: string): string {
  const value = raw.trim();
  if (!value) return '';
  if (!/^\d{4}-\d{2}-\d{2}$/.test(value)) return '';
  const [year, month, day] = value.split('-').map(Number);
  const date = new Date(Date.UTC(year, month - 1, day));
  if (date.getUTCFullYear() !== year || date.getUTCMonth() !== month - 1 || date.getUTCDate() !== day) {
    return '';
  }
  return value;
}

function resolveLevel(filters: MemoryViewFilters): Exclude<MemoryLevelFilter, 'all'> | undefined {
  if (filters.level !== 'all' && filters.level !== 'summary') {
    return filters.level;
  }
  if (filters.scope === 'chat') return 'thread';
  return undefined;
}

function normalizeScope(raw: unknown): MemoryScopeFilter {
  if (raw === 'user' || raw === 'chat') return raw;
  return DEFAULT_MEMORY_VIEW_FILTERS.scope;
}

function normalizeLevel(raw: unknown): MemoryLevelFilter {
  if (raw === 'global' || raw === 'personality' || raw === 'thread' || raw === 'summary') return raw;
  return 'all';
}

function normalizeStatus(raw: unknown): MemoryStatusFilter {
  if (raw === 'inactive' || raw === 'summaries' || raw === 'entities') return raw;
  return 'active';
}

function normalizeSort(raw: unknown): MemorySort {
  if (raw === 'created_asc' || raw === 'updated_desc') return raw;
  return 'created_desc';
}

/** Narrows an unknown value (URL param, API field) to a known provenance, or null. */
export function normalizeProvenance(raw: unknown): MemoryProvenance | null {
  return raw === 'user' || raw === 'external' ? raw : null;
}
