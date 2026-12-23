import { ChatMessage, ContextBreakdown } from '../../../core/models/message.model';
import { contextBudgetView } from './context-budget.helpers';

/** One reply that captured a Context X-ray. */
export interface ContextTurn {
  id: string;
  breakdown: ContextBreakdown;
}

/** The broad sources the history chart stacks, bottom first. The X-ray's rows carry the exact kinds. */
export const CONTEXT_GROUPS = [
  { key: 'instructions', label: 'Instructions', hint: 'System prompt, mode, skills and tool definitions' },
  { key: 'memory', label: 'Memory', hint: 'Memories, scratchpad, fetched context and the thread summary' },
  { key: 'conversation', label: 'Conversation', hint: 'Recent messages, word for word' },
  { key: 'files', label: 'Files and tools', hint: 'Attachments and tool results' },
  { key: 'other', label: 'Other', hint: 'Images, vendor prompt and anything not attributed' },
] as const;

export type ContextGroupKey = (typeof CONTEXT_GROUPS)[number]['key'];

const GROUP_BY_KIND: Record<string, ContextGroupKey> = {
  system_prompt: 'instructions',
  mood: 'instructions',
  skills: 'instructions',
  skills_index: 'instructions',
  developer_context: 'instructions',
  expression_portrait: 'instructions',
  tool_definitions: 'instructions',
  checkpoint_summary: 'memory',
  scratchpad: 'memory',
  memory_context: 'memory',
  retrieved_context: 'memory',
  history_turn: 'conversation',
  user_message: 'conversation',
  attachment_context: 'files',
  tool_result: 'files',
};

/** One column of the chart. */
export interface ContextHistoryPoint {
  id: string;
  breakdown: ContextBreakdown;
  capturedAt: string;
  total: number;
  /** Tokens per group, in CONTEXT_GROUPS order; they add up to the total. */
  groups: number[];
  /** The limit the turn was read against, as the X-ray gauge shows it; 0 when none was recorded. */
  ceiling: number;
  /** Older turns were folded into the thread summary between the previous reply and this one. */
  afterCheckpoint: boolean;
}

/** The most columns the panel's width can show and still be tapped. */
export const CONTEXT_HISTORY_MAX = 40;

/** How far the verbatim history must fall, with a new summary, to read as a checkpoint. */
const CHECKPOINT_DROP = 0.75;

/** The replies with a snapshot among a thread's loaded messages, oldest first. */
export function contextTurns(messages: readonly ChatMessage[]): ContextTurn[] {
  return messages.flatMap(m => (m.context_breakdown?.segments?.length ? [{ id: m.id, breakdown: m.context_breakdown }] : []));
}

export function sameTurns(a: readonly ContextTurn[], b: readonly ContextTurn[]): boolean {
  return a.length === b.length && a.every((turn, i) => turn.id === b[i].id && turn.breakdown === b[i].breakdown);
}

export function contextHistory(turns: readonly ContextTurn[]): ContextHistoryPoint[] {
  const points = turns.map(({ id, breakdown }, i): ContextHistoryPoint => {
    const groups = groupTokens(breakdown);
    const sum = groups.reduce((n, tokens) => n + tokens, 0);
    const total = breakdown.total_tokens > 0 ? breakdown.total_tokens : sum;
    if (sum > total) {
      // An Advanced run that compacted counts tool results it no longer carries: show shares of the total.
      groups.forEach((tokens, g) => (groups[g] = (tokens * total) / sum));
    } else {
      groups[groups.length - 1] += total - sum;
    }
    return {
      id,
      breakdown,
      capturedAt: breakdown.captured_at,
      total,
      groups,
      ceiling: contextBudgetView(breakdown, total).main.ceiling,
      afterCheckpoint: i > 0 && checkpointedBetween(turns[i - 1].breakdown, breakdown),
    };
  });
  return points.slice(-CONTEXT_HISTORY_MAX);
}

function groupTokens(breakdown: ContextBreakdown): number[] {
  const groups = CONTEXT_GROUPS.map(() => 0);
  for (const segment of breakdown.segments) {
    if (!(segment?.tokens > 0)) continue;
    const key = GROUP_BY_KIND[segment.kind] ?? 'other';
    groups[CONTEXT_GROUPS.findIndex(group => group.key === key)] += segment.tokens;
  }
  return groups;
}

function kindTokens(breakdown: ContextBreakdown, kind: string): number {
  return breakdown.segments.reduce((n, s) => n + (s?.kind === kind ? s.tokens : 0), 0);
}

/** Snapshots do not record checkpoints, so this reads one from what it does: the summary changes and the history shrinks. */
function checkpointedBetween(before: ContextBreakdown, after: ContextBreakdown): boolean {
  const summary = kindTokens(after, 'checkpoint_summary');
  return (
    summary > 0 &&
    summary !== kindTokens(before, 'checkpoint_summary') &&
    kindTokens(after, 'history_turn') < CHECKPOINT_DROP * kindTokens(before, 'history_turn')
  );
}
