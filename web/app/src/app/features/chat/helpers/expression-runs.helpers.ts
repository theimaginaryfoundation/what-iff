import { ChatTurnToolCall } from '../../../core/models/job.model';
import { ChatMessage } from '../../../core/models/message.model';
import { ChatExpressionRun } from '../../../core/models/personality-media-job.model';
import { ToolCallView } from '../../../core/models/toolcall.model';
import {
  GENERATE_EXPRESSIONS_TOOL,
  parseGenerateExpressionsOutput,
} from '../components/expression-candidates-card/expression-candidates-card.helpers';
import type { GroupedItem } from './message-grouping.helpers';

/**
 * A candidates card for an agent's expression run that no tool call in the thread shows: a
 * standard turn saves its tool calls with its reply, so a turn stopped while generate_expressions
 * waited (or before its reply was saved) leaves the run with no card of its own.
 */
export interface ExpressionRunItem {
  readonly kind: 'expression-run';
  /** A stand-in generate_expressions call, so the card reads the run as it reads a tool result. */
  readonly toolCall: ToolCallView;
  readonly createdAt: string;
}

/** The run as a generate_expressions result: ready with its candidates, or pending. */
export function expressionRunToolCall(run: ChatExpressionRun): ToolCallView {
  const output = {
    status: run.status === 'complete' ? 'ready' : 'pending',
    personality_id: run.personality_id,
    personality_name: run.personality_name,
    job_id: run.job_id,
    candidates: run.candidates,
  };
  return {
    id: `expression-run-${run.job_id}`,
    chat_message_id: '',
    tool_name: GENERATE_EXPRESSIONS_TOOL,
    tool_input: '',
    tool_output: JSON.stringify(output),
    tool_error: '',
    created_at: run.created_at,
    updated_at: run.created_at,
  };
}

/** The runs a generate_expressions call in the thread already shows a card for, by job id. */
export function expressionJobIdsShown(messages: readonly ChatMessage[], liveCalls: readonly ChatTurnToolCall[]): Set<string> {
  const ids = new Set<string>();
  const add = (name: string, output: string | undefined) => {
    if (name !== GENERATE_EXPRESSIONS_TOOL) return;
    const jobId = parseGenerateExpressionsOutput(output)?.job_id;
    if (jobId) ids.add(jobId);
  };
  for (const m of messages) {
    for (const call of m.tool_calls ?? []) add(call.tool_name, call.tool_output);
  }
  for (const call of liveCalls) add(call.name, call.output);
  return ids;
}

/**
 * Adds a card for each run no tool call shows, in time order among the groups. With older history
 * not loaded, a run from before the oldest loaded message is left out: its tool call may be in
 * that history.
 */
export function withExpressionRuns(
  groups: readonly GroupedItem[],
  runs: readonly ChatExpressionRun[],
  shown: ReadonlySet<string>,
  oldestLoadedAt: string | null,
  hasMoreOlder: boolean,
): GroupedItem[] {
  const floor = hasMoreOlder && oldestLoadedAt ? Date.parse(oldestLoadedAt) : -Infinity;
  const pending = runs
    .filter(run => !shown.has(run.job_id) && Date.parse(run.created_at) >= floor)
    .sort((a, b) => Date.parse(a.created_at) - Date.parse(b.created_at));
  if (!pending.length) return [...groups];

  const out: GroupedItem[] = [];
  let next = 0;
  for (const group of groups) {
    const at = groupTime(group);
    while (next < pending.length && at !== null && Date.parse(pending[next].created_at) < at) {
      out.push(runItem(pending[next++]));
    }
    out.push(group);
  }
  while (next < pending.length) out.push(runItem(pending[next++]));
  return out;
}

function runItem(run: ChatExpressionRun): ExpressionRunItem {
  return { kind: 'expression-run', toolCall: expressionRunToolCall(run), createdAt: run.created_at };
}

/** When a group happened, or null for one with no time of its own (a model-change divider). */
function groupTime(group: GroupedItem): number | null {
  switch (group.kind) {
    case 'message-group':
      return group.messages.length ? Date.parse(group.messages[0].sent_at) : null;
    case 'tool-call-group':
    case 'system-message':
      return Date.parse(group.message.sent_at);
    case 'expression-run':
      return Date.parse(group.createdAt);
    default:
      return null;
  }
}
