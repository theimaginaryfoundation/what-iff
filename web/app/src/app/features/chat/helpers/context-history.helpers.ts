import { ChatMessage, ContextBreakdown } from '../../../core/models/message.model';
import { contextBudgetView } from './context-budget.helpers';

/** One reply that captured a Context X-ray. */
export interface ContextTurn {
  id: string;
  breakdown: ContextBreakdown;
  /** Older turns were folded into the thread summary since the previous turn. */
  afterCheckpoint: boolean;
}

/** The broad sources the history chart stacks, bottom first. The X-ray's rows carry the exact kinds. */
export const CONTEXT_GROUPS = [
  { key: 'instructions', label: 'Instructions', hint: 'System prompt, mode, skills and tool definitions' },
  { key: 'memory', label: 'Memory', hint: 'Memories, scratchpad, fetched context and the thread summary' },
  { key: 'conversation', label: 'Conversation', hint: 'Recent messages, word for word' },
  { key: 'files', label: 'Files and tools', hint: 'Attachments, tool results and earlier tool calls' },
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
  history_tool_calls: 'files',
};

const GROUP_INDEX = Object.fromEntries(CONTEXT_GROUPS.map((group, i) => [group.key, i])) as Record<ContextGroupKey, number>;

/** One column of the chart. */
export interface ContextHistoryPoint extends ContextTurn {
  capturedAt: string;
  total: number;
  /** Tokens per group, in CONTEXT_GROUPS order; they add up to the total. */
  groups: number[];
  /** The limit the turn was read against, as the X-ray gauge shows it; 0 when none was recorded. */
  ceiling: number;
}

/** The most columns shown. They fit the panel with a mouse; on touch they are wider and scroll. */
export const CONTEXT_HISTORY_MAX = 40;

/** The replies with a snapshot among a thread's loaded messages, oldest first. */
export function contextTurns(messages: readonly ChatMessage[]): ContextTurn[] {
  const turns: ContextTurn[] = [];
  let checkpointed = false;
  for (const m of messages) {
    if (m.context_breakdown?.segments?.length) {
      turns.push({ id: m.id, breakdown: m.context_breakdown, afterCheckpoint: checkpointed });
      checkpointed = false;
    }
    // A checkpoint runs after a reply and is stamped on it, so the next reply is the first to feel it.
    if (m.checkpoint_completed_at?.trim()) checkpointed = true;
  }
  return turns;
}

export function sameTurns(a: readonly ContextTurn[], b: readonly ContextTurn[]): boolean {
  return (
    a.length === b.length &&
    a.every((turn, i) => turn.id === b[i].id && turn.breakdown === b[i].breakdown && turn.afterCheckpoint === b[i].afterCheckpoint)
  );
}

export function contextHistory(turns: readonly ContextTurn[]): ContextHistoryPoint[] {
  const points = turns.map(({ id, breakdown, afterCheckpoint }): ContextHistoryPoint => {
    let groups = groupTokens(breakdown);
    const sum = groups.reduce((n, tokens) => n + tokens, 0);
    const total = breakdown.total_tokens > 0 ? breakdown.total_tokens : sum;
    if (sum > total) {
      // An Advanced run that compacted counts tool results it no longer carries: show shares of the total.
      groups = groups.map(tokens => (tokens * total) / sum);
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
      afterCheckpoint,
    };
  });
  return points.slice(-CONTEXT_HISTORY_MAX);
}

/** A token count cut to about three digits: 885, 1.2k, 17.9k, 116k, 1.1m. */
export function shortTokens(tokens: number): string {
  const n = Math.round(tokens);
  if (n < 1000) return String(n);
  // 999,500 and up would round to "1000k".
  const [value, unit] = n < 999_500 ? [n / 1000, 'k'] : [n / 1_000_000, 'm'];
  return (value < 99.95 ? value.toFixed(1).replace(/\.0$/, '') : String(Math.round(value))) + unit;
}

function groupTokens(breakdown: ContextBreakdown): number[] {
  const groups = CONTEXT_GROUPS.map(() => 0);
  for (const segment of breakdown.segments) {
    if (!(segment?.tokens > 0)) continue;
    groups[GROUP_INDEX[GROUP_BY_KIND[segment.kind] ?? 'other']] += segment.tokens;
  }
  return groups;
}
