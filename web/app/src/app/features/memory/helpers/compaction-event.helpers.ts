import { CompactionEvent, MemoryMergeEvent } from '../../../core/models/memory.model';
import { mergeTypeDescription, mergeTypeLabel } from './memory-vm.helpers';

/** One memory a checkpoint saved or changed, as `app-compaction-memory-list` shows it. */
export interface CompactionMemoryRow {
  key: string;
  badge: string;
  badgeHint?: string;
  /** Merge type, for the badge's colour; absent for a new memory. */
  type?: string;
  content: string;
  memoryId?: string | null;
  /** How many memories were folded into this one, when more than one. */
  folded?: number;
  undone?: boolean;
}

export function summaryChanged(event: CompactionEvent): boolean {
  return (event.old_summary?.content ?? '') !== (event.new_summary?.content ?? '');
}

export function scratchpadChanged(event: CompactionEvent): boolean {
  return (event.old_scratchpad?.content ?? '') !== (event.new_scratchpad?.content ?? '');
}

/** Merge events that changed an existing memory. */
export function updatedMemoryEvents(event: CompactionEvent): MemoryMergeEvent[] {
  return (event.merge_events ?? []).filter(item => item.merge_type !== 'create');
}

/** Source memories that went into a fold (stored duplicates_folded is absorb-count = n-1). */
export function mergedSourceCount(event: MemoryMergeEvent): number {
  const fromMembers = event.source_members?.length ?? 0;
  if (fromMembers > 0) return fromMembers;
  return Math.max(event.duplicates_folded + 1, 0);
}

/** What a checkpoint did to memories in a few words, e.g. "2 created · 1 merged". */
export function compactionMergeSummary(event: CompactionEvent): string {
  const created = event.created_memories?.length ?? 0;
  const updates = updatedMemoryEvents(event);
  if (created === 0 && updates.length === 0) return 'No memory changes';
  const counts = { fold_live: 0, link: 0, archive: 0 } as Record<string, number>;
  for (const me of updates) counts[me.merge_type] = (counts[me.merge_type] ?? 0) + 1;
  const parts: string[] = [];
  if (created) parts.push(`${created} created`);
  if (counts['fold_live']) parts.push(`${counts['fold_live']} merged`);
  if (counts['link']) parts.push(`${counts['link']} linked`);
  if (counts['archive']) parts.push(`${counts['archive']} archived`);
  return parts.join(' · ');
}

export function createdMemoryRows(event: CompactionEvent): CompactionMemoryRow[] {
  return (event.created_memories ?? []).map((memory, i) => ({
    key: `created-${i}`,
    badge: 'Created',
    content: memory.content,
    memoryId: memory.memory_id,
  }));
}

export function updatedMemoryRows(event: CompactionEvent): CompactionMemoryRow[] {
  return updatedMemoryEvents(event).map(me => {
    const folded = me.merge_type === 'fold_live' ? mergedSourceCount(me) : 0;
    return {
      key: me.id,
      badge: mergeTypeLabel(me.merge_type),
      badgeHint: mergeTypeDescription(me.merge_type),
      type: me.merge_type,
      content: me.content,
      memoryId: me.survivor_memory_id,
      folded: folded >= 2 ? folded : undefined,
      undone: !!me.reverted_at,
    };
  });
}
