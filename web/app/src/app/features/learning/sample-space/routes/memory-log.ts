import type { CheckpointSnapshot, CompactionEvent, Memory, MemoryMergeEvent } from '../../../../core/models/memory.model';
import type { PersonalityPromptChange } from '../../../../core/models/personality.model';
import { SampleError, SampleRoute, ago, find, notFound, paged } from '../sample-route';
import { compactionEvents, mergeEvents, promptChanges } from './memory-log.data';
import { memories } from './memory.data';
import { messagesOf } from './messages.data';
import { personalities } from './personalities.data';
import { SCRATCHPADS } from './scratchpads';
import { SUMMARIES } from './summaries';
import { CHATS } from './threads.data';

const newestFirst = (a: { created_at: string }, b: { created_at: string }): number => b.created_at.localeCompare(a.created_at);

/** Brings an archived memory back into use, and with it the archive is no longer there to undo. */
export function closeArchive(memory: Memory): void {
  Object.assign(memory, { status: 'active', archived_at: null, archived_by_personality_id: null, archived_by_chat_id: null });
  const open = mergeEvents.find(e => e.merge_type === 'archive' && e.survivor_memory_id === memory.id && !e.reverted_at);
  if (open) open.reverted_at = ago(0);
}

function undo(event: MemoryMergeEvent): MemoryMergeEvent {
  if (event.reverted_at) throw new SampleError(409, 'This was already undone.');
  const kept = find(memories, event.survivor_memory_id, 'Memory');
  if (event.merge_type === 'link') {
    memories.filter(m => m.link_group_id === event.link_group_id).forEach(m => (m.link_group_id = null));
  } else {
    // An edit made since the merge wins over the wording from before it.
    const before = event.source_members?.find(m => m.memory_id === kept.id);
    if (before && kept.content === event.content) kept.content = before.content;
    if (event.merge_type === 'fold_live') kept.chain_metadata = null;
    memories.filter(m => event.source_members?.some(s => s.memory_id === m.id)).forEach(closeArchive);
  }
  return Object.assign(event, { reverted_at: ago(0), updated_at: ago(0) });
}

const MINUTE_MS = 60_000;
const isClose = (a: string, b: string): boolean => Math.abs(Date.parse(a) - Date.parse(b)) < MINUTE_MS;

/** A tidy-up as the API sends it: with the name its thread has now, and the reply it came after, which is where "Open thread" goes. */
const shown = (event: CompactionEvent): CompactionEvent => ({
  ...event,
  chat_name: CHATS.find(chat => chat.id === event.chat_id)?.name,
  assistant_message_id: messagesOf(event.chat_id).find(
    m => m.checkpoint_completed_at && isClose(m.checkpoint_completed_at, event.created_at),
  )?.id,
});

/** Puts a summary or a scratchpad back the way it was. */
function revert(id: string): CheckpointSnapshot {
  const snapshot = compactionEvents
    .flatMap(e => [e.old_summary, e.new_summary, e.old_scratchpad, e.new_scratchpad])
    .find(s => s?.id === id);
  if (!snapshot) throw notFound('Checkpoint');
  if (snapshot.chat_id) SUMMARIES[snapshot.chat_id] = snapshot.content;
  else if (snapshot.personality_id) SCRATCHPADS[snapshot.personality_id] = snapshot.content;
  return snapshot;
}

/** Writes a new prompt into the log. The personality page calls it when a save changed the prompt. */
export function logPromptChange(
  personality_id: string,
  old_prompt: string,
  new_prompt: string,
  reverted_change_id?: string,
): PersonalityPromptChange {
  const change: PersonalityPromptChange = {
    id: crypto.randomUUID(),
    user_id: 'sample-robin',
    personality_id,
    old_prompt,
    new_prompt,
    action: reverted_change_id ? 'revert' : 'edit',
    reverted_change_id,
    created_at: ago(0),
  };
  promptChanges.push(change);
  return change;
}

function restorePrompt(personalityId: string, changeId: string): PersonalityPromptChange {
  const personality = find(personalities, personalityId, 'Personality');
  const change = find(promptChanges, changeId, 'Prompt change');
  const current = personality.system_prompt;
  if (current === change.old_prompt) return change;
  Object.assign(personality, { system_prompt: change.old_prompt, updated_at: ago(0) });
  return logPromptChange(personalityId, current, change.old_prompt, change.id);
}

/** What was done to memories, notes, summaries and prompts, and the way back. */
export const AUDIT_ROUTES: readonly SampleRoute[] = [
  [
    'GET /memory/merge-events',
    ({ query }) => {
      const memory = query.get('memory_id');
      return paged(mergeEvents.filter(e => !memory || e.survivor_memory_id === memory).sort(newestFirst), query);
    },
  ],
  ['POST /memory/merge-events/:id/undo', ({ params }) => undo(find(mergeEvents, params['id'], 'Event'))],
  [
    'GET /memory/compaction-events',
    ({ query }) => {
      const [chat, personality] = [query.get('chat_id'), query.get('personality_id')];
      const found = compactionEvents.filter(e => (!chat || e.chat_id === chat) && (!personality || e.personality_id === personality));
      return paged(found.sort(newestFirst).map(shown), query);
    },
  ],
  ['GET /memory/compaction-events/:id', ({ params }) => shown(find(compactionEvents, params['id'], 'Checkpoint'))],
  ['POST /memory/snapshots/:id/revert', ({ params }) => revert(params['id'])],
  ['GET /personality/:id/prompt-changes', ({ params }) => promptChanges.filter(c => c.personality_id === params['id']).sort(newestFirst)],
  ['POST /personality/:id/prompt-changes/:change/revert', ({ params }) => restorePrompt(params['id'], params['change'])],
];
