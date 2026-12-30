import { CompactionEvent, MemoryMergeEvent } from '../../../core/models/memory.model';
import { compactionMergeSummary, createdMemoryRows, updatedMemoryRows } from './compaction-event.helpers';

const at = '2026-08-11T12:00:00Z';
const event = (overrides: Partial<CompactionEvent>): CompactionEvent => ({
  id: 'e1',
  chat_id: 'c1',
  created_at: at,
  updated_at: at,
  ...overrides,
});
const merge = (overrides: Partial<MemoryMergeEvent>): MemoryMergeEvent => ({
  id: 'm1',
  survivor_memory_id: 'mem-1',
  merge_type: 'fold_live',
  content: 'Kept text',
  duplicates_folded: 1,
  created_at: at,
  updated_at: at,
  ...overrides,
});

describe('compaction event helpers', () => {
  it('sums up what happened to memories, archives included', () => {
    expect(compactionMergeSummary(event({}))).toBe('No memory changes');
    expect(compactionMergeSummary(event({ merge_events: [merge({ merge_type: 'archive' })] }))).toBe('1 archived');
    expect(
      compactionMergeSummary(
        event({
          created_memories: [{ content: 'a', scope: 'User' }],
          merge_events: [merge({}), merge({ id: 'm2', merge_type: 'link' }), merge({ id: 'm3', merge_type: 'create' })],
        }),
      ),
    ).toBe('1 created · 1 merged · 1 linked');
  });

  it('keeps two new memories without ids apart', () => {
    const rows = createdMemoryRows(
      event({
        created_memories: [
          { content: 'same', scope: 'User' },
          { content: 'same', scope: 'User' },
        ],
      }),
    );
    expect(new Set(rows.map(r => r.key)).size).toBe(2);
  });

  it('describes updates: fold counts, undone ones, and no row for a create', () => {
    const rows = updatedMemoryRows(
      event({
        merge_events: [
          merge({ reverted_at: at }),
          merge({ id: 'm2', merge_type: 'link', duplicates_folded: 3 }),
          merge({ id: 'm3', merge_type: 'create' }),
        ],
      }),
    );
    expect(rows.map(r => [r.badge, r.folded, r.undone, r.memoryId])).toEqual([
      ['Memories merged', 2, true, 'mem-1'],
      ['Linked related memories', undefined, false, 'mem-1'],
    ]);
  });
});
