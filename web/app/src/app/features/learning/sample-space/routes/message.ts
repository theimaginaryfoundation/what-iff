import type { AgentJob } from '../../../../core/models/agent-job.model';
import type { ChatMessage, ContextBreakdown, JobRun } from '../../../../core/models/message.model';
import type { Model } from '../../../../core/models/model.model';
import type { ToolCall } from '../../../../core/models/toolcall.model';
import type { ExpressionKey } from '../art';
import { EVERYDAY_MODEL } from './account';
import { personalities, portraitUrl } from './personalities.data';

export type Call = Pick<ToolCall, 'tool_name' | 'tool_input' | 'tool_output'> & { step?: number };

/** A tool call the way the API keeps it: what went in and what came back, as text. */
export function call(tool_name: string, input: object | string, output: object | string, step?: number): Call {
  const text = (value: object | string) => (typeof value === 'string' ? value : JSON.stringify(value));
  return { tool_name, tool_input: text(input), tool_output: text(output), step };
}

/** The label of a message that a job wrote. */
export const jobRun = ({ id, title, prompt }: AgentJob): JobRun => ({ agent_job_id: id, title: title ?? undefined, prompt });

type Kind =
  | 'tool_definitions'
  | 'system_prompt'
  | 'scratchpad'
  | 'memory_context'
  | 'skills_index'
  | 'developer_context'
  | 'checkpoint_summary'
  | 'history_turn'
  | 'history_tool_calls'
  | 'tool_result'
  | 'attachment_context'
  | 'vendor_prompt_other'
  | 'user_message';
export type Sizes = Partial<Record<Kind, number>>;

/** What nearly every reply is sent, in tokens. */
const USUAL: Sizes = {
  tool_definitions: 8210,
  system_prompt: 1880,
  scratchpad: 310,
  memory_context: 420,
  skills_index: 160,
  developer_context: 240,
  vendor_prompt_other: 190,
  user_message: 60,
};
/** How many pieces some of these come in; the rest is one. */
const PIECES: Partial<Record<string, number>> = { tool_definitions: 27, memory_context: 4, history_turn: 6, tool_result: 2 };
const CACHEABLE: readonly string[] = ['tool_definitions', 'system_prompt', 'skills_index', 'checkpoint_summary'];

/** Past this many tokens the older messages are folded into the summary. */
const CHECKPOINT_AT = 30_000;

/** What the model was given for one reply. Name what differs from the usual, in tokens. */
export function briefing(captured_at: string, sizes: Sizes, model: Model = EVERYDAY_MODEL): ContextBreakdown {
  const segments = Object.entries({ ...USUAL, ...sizes })
    .filter(([, tokens]) => tokens > 0)
    .map(([kind, tokens]) => ({ kind, segments: PIECES[kind] ?? 1, tokens, cacheable: CACHEABLE.includes(kind) }));
  const total_tokens = segments.reduce((sum, s) => sum + s.tokens, 0);
  return {
    version: 1,
    segments,
    total_tokens,
    budget_tokens: CHECKPOINT_AT,
    checkpoint_input_tokens: total_tokens,
    agent_loop: 'standard',
    model: model.name,
    provider: model.provider,
    captured_at,
  };
}

let written = 0;
const newId = (): string => `6d5e0000-0000-4000-8000-${String(++written).padStart(12, '0')}`;

/** Something Robin wrote. */
export function asked(chat_id: string, sent_at: string, message: string, extra: Partial<ChatMessage> = {}): ChatMessage {
  return { id: newId(), chat_id, message, origin: 'User', read_status: 'read', sent_at, ...extra };
}

interface Reply {
  who: string;
  face: ExpressionKey;
  /** What the reply took, where it differs from the usual. */
  sizes?: Sizes;
  calls?: readonly Call[];
  model?: Model;
}

/** What somebody in the cast wrote back. */
export function replied(
  chat_id: string,
  sent_at: string,
  { who, face, sizes = {}, calls = [], model = EVERYDAY_MODEL }: Reply,
  message: string,
  extra: Partial<ChatMessage> = {},
): ChatMessage {
  const id = extra.id ?? newId();
  return {
    id,
    chat_id,
    message,
    origin: 'Assistant',
    read_status: 'read',
    generation_model: model.name,
    generation_personality: personalities.find(p => p.id === who)?.name,
    generation_expression_key: face,
    generation_expression_image_url: portraitUrl(who, face),
    sent_at,
    tool_calls: calls.map(made => ({
      ...made,
      id: newId(),
      chat_message_id: id,
      tool_error: '',
      created_at: sent_at,
      updated_at: sent_at,
    })),
    context_breakdown: briefing(sent_at, sizes, model),
    ...extra,
  };
}
