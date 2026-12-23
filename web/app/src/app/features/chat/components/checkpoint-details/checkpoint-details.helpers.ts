import { AgentPromptChange } from '../../../../core/models/job.model';
import { CompactionEvent } from '../../../../core/models/memory.model';
import { scratchpadChanged, summaryChanged } from '../../../memory/helpers/compaction-event.helpers';

/** How long after its last write a checkpoint record without its new summary still counts as finishing. */
const FINISHING_MS = 2 * 60 * 1000;

/** Part of a checkpoint that did not complete, in words. */
export interface CheckpointNote {
  text: string;
  /** The record is still being written, so looking again helps. */
  running?: boolean;
}

/** What the checkpoint rewrote, as field changes; a text it wrote for the first time has no "before". */
export function checkpointTextChanges(event: CompactionEvent): AgentPromptChange[] {
  const changes: AgentPromptChange[] = [];
  const add = (field: string, label: string, before: string | undefined, after: string) =>
    changes.push({ field, label: before ? label : `${label} (new)`, before: before || undefined, after, long: true });
  // Without the new text there is nothing to compare: a diff would show the old one as deleted.
  if (event.new_summary && summaryChanged(event)) add('summary', 'Thread summary', event.old_summary?.content, event.new_summary.content);
  if (event.new_scratchpad && scratchpadChanged(event)) {
    add('scratchpad', 'Scratchpad', event.old_scratchpad?.content, event.new_scratchpad.content);
  }
  return changes;
}

/** The texts the checkpoint wrote back exactly as they were. */
export function checkpointUnchanged(event: CompactionEvent): string[] {
  const unchanged: string[] = [];
  if (event.new_summary && !summaryChanged(event)) unchanged.push('Thread summary');
  if (event.new_scratchpad && !scratchpadChanged(event)) unchanged.push('Scratchpad');
  return unchanged;
}

/** The steps of the checkpoint that are still running or did not finish. */
export function checkpointNotes(event: CompactionEvent, now = Date.now()): CheckpointNote[] {
  if (!event.new_summary && Math.abs(now - Date.parse(event.updated_at)) < FINISHING_MS) {
    return [{ text: 'This checkpoint is still finishing, so some of it may be missing below.', running: true }];
  }
  const notes: CheckpointNote[] = [];
  if (event.personality_id && !event.new_scratchpad) notes.push({ text: 'The scratchpad could not be updated at this checkpoint.' });
  // "running" on a finished checkpoint means the extraction died part way.
  const extraction = event.extraction_log?.status;
  if (extraction === 'failed' || extraction === 'running') {
    notes.push({ text: 'Saving memories stopped part way. Anything saved before that is listed below.' });
  }
  if (!event.new_summary) notes.push({ text: 'The new thread summary was not recorded, so what changed in it cannot be shown.' });
  return notes;
}
