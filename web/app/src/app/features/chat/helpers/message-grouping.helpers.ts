import { ChatMessage, JobRun } from '../../../core/models/message.model';
import { ChatTurnAdvancedProgress, ChatTurnToolCall } from '../../../core/models/job.model';
import { ThreadBranch } from '../../../core/models/chat.model';
import { ToolCall, ToolCallView } from '../../../core/models/toolcall.model';

import { CHAT_PENDING_ASSISTANT_MESSAGE_ID } from '../chat.constants';
import { toolCallsOutsideAgentRun } from './agent-run.helpers';
import type { ExpressionRunItem } from './expression-runs.helpers';

export type GroupedItem =
  MessageGroupItem | ToolCallGroupItem | ModelChangeDividerItem | ForkDividerItem | ForkLinksItem | SystemMessageItem | ExpressionRunItem;

export interface MessageGroupItem {
  readonly kind: 'message-group';
  readonly origin: ChatMessage['origin'];
  readonly assistantPersonalityKey?: string;
  readonly assistantExpressionSignature?: string;
  messages: readonly ChatMessage[];
}

export interface ToolCallGroupItem {
  readonly kind: 'tool-call-group';
  readonly message: ChatMessage;
  readonly toolCalls: readonly ToolCallView[];
  /** The in-flight turn's timeline (shown expanded, rows carry a status) rather than saved calls. */
  readonly live?: boolean;
  /** Live Advanced turns only (ADR 0x026): the current step and plan. */
  readonly advanced?: ChatTurnAdvancedProgress | null;
}

export interface ModelChangeDividerItem {
  readonly kind: 'model-change-divider';
  readonly model: string;
  readonly previousModel?: string;
  readonly messageId: string;
}

/** A fork's two joins; see `withForkDividers`. */
export interface ForkDividerItem {
  readonly kind: 'fork-divider';
  /** `forked`: new messages start below. `original`: the messages above were not copied. */
  readonly join: 'forked' | 'original';
}

/** In a thread others were forked from: the forks made at the message above. */
export interface ForkLinksItem {
  readonly kind: 'fork-links';
  readonly messageId: string;
  /** Oldest first. */
  readonly forks: readonly ThreadBranch[];
}

export interface SystemMessageItem {
  readonly kind: 'system-message';
  readonly message: ChatMessage;
}

/**
 * Converts flat messages into render-ready groups. The helper intentionally
 * knows only about message shape, not Angular, so list rendering can stay dumb.
 *
 * Assistant rows may have an empty `message` body when the model only emitted tool calls
 * (tool-heavy turns); such rows still get a message-group so the tool-call strip renders.
 * The chat UI treats empty body as valid in this pipeline (server persists empty strings).
 */
export function groupMessages(messages: readonly ChatMessage[]): GroupedItem[] {
  const groups: GroupedItem[] = [];
  let currentGroup: MessageGroupItem | null = null;
  let previousModel: string | undefined;

  for (const message of messages) {
    const model = normalizedModel(message.generation_model);
    if (model && previousModel && model !== previousModel) {
      groups.push({
        kind: 'model-change-divider',
        model,
        previousModel,
        messageId: message.id,
      });
      currentGroup = null;
    }
    if (model) previousModel = model;

    if (isSystemMessage(message)) {
      groups.push({ kind: 'system-message', message });
      currentGroup = null;
      continue;
    }

    // An Advanced reply's step tool calls show in its working notes, not here (ADR 0x026).
    const toolCalls = toolCallsOutsideAgentRun(message);
    if (toolCalls.length) {
      groups.push({ kind: 'tool-call-group', message, toolCalls });
      currentGroup = null;
      if (!hasRenderableMessageBody(message) && toolCalls.length === message.tool_calls?.length) {
        continue;
      }
    }

    if (
      currentGroup &&
      currentGroup.origin === message.origin &&
      currentGroup.assistantPersonalityKey === assistantPersonalityKey(message) &&
      currentGroup.assistantExpressionSignature === assistantExpressionSignature(message)
    ) {
      currentGroup.messages = [...currentGroup.messages, message];
      continue;
    }

    currentGroup = {
      kind: 'message-group',
      origin: message.origin,
      assistantPersonalityKey: assistantPersonalityKey(message),
      assistantExpressionSignature: assistantExpressionSignature(message),
      messages: [message],
    };
    groups.push(currentGroup);
  }

  return groups;
}

/**
 * Marks a fork's two joins in its history:
 * - where it was forked: before the first message sent after the fork was made (the copies keep
 *   their times), or after the last one while nothing has been sent;
 * - where its copies start, when the thread it came from continues above them. Those messages
 *   belong to the other thread, so their `chat_id` is that thread's.
 */
export function withForkDividers(
  groups: readonly GroupedItem[],
  messages: readonly ChatMessage[],
  fork: { readonly chatId: string; readonly createdAt: string },
): readonly GroupedItem[] {
  const firstOwn = messages.findIndex(m => m.chat_id === fork.chatId);
  if (firstOwn < 0) return groups;
  const made = Date.parse(fork.createdAt);
  const firstNew = messages.findIndex((m, i) => i >= firstOwn && Date.parse(m.sent_at) > made);
  const lastCopy = messages.at(firstNew < 0 ? -1 : firstNew - 1);
  const marked = firstOwn > 0 ? insertAfter(groups, messages[firstOwn - 1].id, { kind: 'fork-divider', join: 'original' }) : groups;
  // A fork made before the first message has no copies, and starts where it was forked.
  return firstNew === 0
    ? [{ kind: 'fork-divider', join: 'forked' }, ...marked]
    : insertAfter(marked, lastCopy!.id, { kind: 'fork-divider', join: 'forked' });
}

/** Puts links to the threads forked off this one under the messages they were forked from. */
export function withForkLinks(groups: readonly GroupedItem[], branches: readonly ThreadBranch[]): readonly GroupedItem[] {
  const byMessage = new Map<string, ThreadBranch[]>();
  for (const branch of branches) {
    const messageId = branch.forked_from_message_id;
    // They come newest first.
    if (messageId) byMessage.set(messageId, [branch, ...(byMessage.get(messageId) ?? [])]);
  }
  let marked = groups;
  for (const [messageId, forks] of byMessage) marked = insertAfter(marked, messageId, { kind: 'fork-links', messageId, forks });
  return marked;
}

/** Inserts an item under a message, splitting the group it is in. Unchanged when it is not loaded. */
function insertAfter(groups: readonly GroupedItem[], messageId: string, item: GroupedItem): readonly GroupedItem[] {
  // A reply's tool calls and its text are two items; the later one ends the message.
  for (let i = groups.length - 1; i >= 0; i--) {
    const group = groups[i];
    if (group.kind === 'message-group') {
      const at = group.messages.findIndex(m => m.id === messageId) + 1;
      if (at === 0) continue;
      const rest = group.messages.slice(at);
      const split = rest.length ? [{ ...group, messages: group.messages.slice(0, at) }, item, { ...group, messages: rest }] : [group, item];
      return [...groups.slice(0, i), ...split, ...groups.slice(i + 1)];
    }
    if ((group.kind === 'tool-call-group' || group.kind === 'system-message') && group.message.id === messageId) {
      return [...groups.slice(0, i + 1), item, ...groups.slice(i + 1)];
    }
  }
  return groups;
}

/**
 * The latest turn, when its reply can be run again: one reply right after the message it answers.
 * Not a scheduled job's, and not one that took in a follow-up sent while it ran (ADR 0x042): the
 * server would answer the follow-up alone and keep this reply.
 */
export function rerunnableTurn(messages: readonly ChatMessage[]): { asked: ChatMessage; reply: ChatMessage } | null {
  const [before, asked, reply] = [messages.at(-3), messages.at(-2), messages.at(-1)];
  if (reply?.origin !== 'Assistant' || reply.job_run || asked?.origin !== 'User') return null;
  const followUp = before?.origin === 'User' && !before.last_error_message;
  return followUp ? null : { asked, reply };
}

function isSystemMessage(message: ChatMessage): boolean {
  return message.origin !== 'User' && message.origin !== 'Assistant';
}

function normalizedModel(model?: string): string | undefined {
  const trimmed = model?.trim();
  return trimmed ? trimmed : undefined;
}

function hasRenderableMessageBody(message: ChatMessage): boolean {
  // An app view is drawn in the bubble, so a reply with only a view (a form to submit) keeps its bubble.
  return Boolean(message.message?.trim() || message.attachments?.length || message.tool_calls?.some(call => call.app?.resource_uri));
}

function assistantPersonalityKey(message: ChatMessage): string | undefined {
  if (message.origin !== 'Assistant') return undefined;
  const personality = message.generation_personality?.trim();
  return personality ? personality.toLowerCase() : '__default_assistant__';
}

function assistantExpressionSignature(message: ChatMessage): string | undefined {
  if (message.origin !== 'Assistant') return undefined;
  const key = message.generation_expression_key?.trim().toLowerCase() || '__default_expression_key__';
  const image = message.generation_expression_image_url?.trim() || '__default_expression_image__';
  return `${key}::${image}`;
}

/** Timestamp shown only for pending bubble chrome (hidden while composing); stable so grouping does not thrash. */
const CHAT_PENDING_ASSISTANT_PLACEHOLDER_SENT_AT = '1970-01-01T00:00:00.000Z';

/**
 * Synthetic assistant row pre-painted while a chat job is polled before any Assistant message exists after the latest user turn.
 */
export function pendingAssistantPlaceholderMessage(opts: {
  chatId: string;
  draftText: string;
  /** Live model reasoning streamed so far (GLM, MiMo); empty when none. */
  draftReasoning?: string;
  /** Why the reply has not started (queued behind an earlier turn); shown instead of the dots. */
  pendingStatus?: string;
  /** Marks whose turn this is when it is not a reply to the user (a job's run, ADR 0x039). */
  pendingLabel?: string;
  /** The agent job a running job turn is for, from its ticket (ADR 0x040). */
  jobRun?: JobRun | null;
  generationPersonality: string;
  thinkingImageUrl: string | null;
}): ChatMessage {
  return {
    id: CHAT_PENDING_ASSISTANT_MESSAGE_ID,
    chat_id: opts.chatId,
    message: opts.draftText,
    model_reasoning: opts.draftReasoning || undefined,
    pending_status: opts.pendingStatus,
    pending_label: opts.pendingLabel,
    job_run: opts.jobRun ?? undefined,
    origin: 'Assistant',
    sent_at: CHAT_PENDING_ASSISTANT_PLACEHOLDER_SENT_AT,
    generation_personality: opts.generationPersonality,
    generation_expression_key: 'thinking',
    generation_expression_image_url: opts.thinkingImageUrl ?? undefined,
  };
}

/**
 * True while a chat_message job is pending (not streaming) and no Assistant message has arrived yet after the last user message.
 */
export function needsPendingAssistantPlaceholder(messages: readonly ChatMessage[], assistantJobPending: boolean): boolean {
  if (!assistantJobPending) return false;
  if (messages.length === 0) return true;
  let lastUserIdx = -1;
  for (let i = messages.length - 1; i >= 0; i--) {
    if (messages[i].origin === 'User') {
      lastUserIdx = i;
      break;
    }
  }
  if (lastUserIdx < 0) return false;
  for (let i = lastUserIdx + 1; i < messages.length; i++) {
    if (messages[i].origin === 'Assistant') return false;
  }
  return true;
}

/**
 * True while a followed job's run (ADR 0x039) is in flight and its reply has not arrived: no
 * Assistant message yet after the message that was newest when the run was picked up. The run
 * answers no user message, so needsPendingAssistantPlaceholder's "last user turn" rule can't apply.
 */
export function needsJobRunPlaceholder(
  messages: readonly ChatMessage[],
  assistantJobPending: boolean,
  afterMessageId: string | null,
): boolean {
  if (!assistantJobPending) return false;
  const afterIdx = afterMessageId ? messages.findIndex(message => message.id === afterMessageId) : -1;
  for (let i = afterIdx + 1; i < messages.length; i++) {
    if (messages[i].origin === 'Assistant') return false;
  }
  return true;
}

export function appendPendingAssistantGroup(groups: readonly GroupedItem[], pendingMessage: ChatMessage): GroupedItem[] {
  const item: MessageGroupItem = {
    kind: 'message-group',
    origin: 'Assistant',
    assistantPersonalityKey: assistantPersonalityKey(pendingMessage),
    assistantExpressionSignature: assistantExpressionSignature(pendingMessage),
    messages: [pendingMessage],
  };
  return [...groups, item];
}

/**
 * The in-flight turn's tool timeline as a tool-call group, placed where the saved calls will land
 * once the reply is persisted (just before the reply), so the list doesn't jump on completion.
 */
export function appendLiveToolCallGroup(
  groups: readonly GroupedItem[],
  pendingMessage: ChatMessage,
  liveCalls: readonly ChatTurnToolCall[],
  advanced: ChatTurnAdvancedProgress | null = null,
): GroupedItem[] {
  if (liveCalls.length === 0 && !advanced) return [...groups];
  const seen = new Map<string, number>();
  const item: ToolCallGroupItem = {
    kind: 'tool-call-group',
    message: pendingMessage,
    toolCalls: liveCalls.map(call => {
      // View id scheme: live-<step>-<round>-<tool call id>-<occurrence>.
      // - Not the list position: an Advanced turn keeps only its newest calls (60), so older ones
      //   drop off the front and positions shift on every poll.
      // - A call keeps its id from running to finished, so its row (and expansion state) is stable.
      // - occurrence counts calls sharing step, round and id within the current window, for
      //   providers that repeat or omit ids. If an earlier duplicate drops off the front, a later
      //   one's occurrence (and so its id) shifts; that needs a repeated id in the same step and
      //   round, and only re-mounts that row.
      // - Saved messages use the persisted ToolCall ids instead, so nothing here outlives the turn.
      const key = `${call.step ?? 0}-${call.round}-${call.id}`;
      const occurrence = seen.get(key) ?? 0;
      seen.set(key, occurrence + 1);
      return liveToolCallView(call, `live-${key}-${occurrence}`, pendingMessage.id);
    }),
    live: true,
    advanced,
  };
  return [...groups, item];
}

function liveToolCallView(call: ChatTurnToolCall, id: string, messageId: string): ToolCallView {
  const output = call.output ?? '';
  return {
    id,
    chat_message_id: messageId,
    tool_name: call.name,
    tool_input: call.input ?? '',
    tool_output: call.status === 'complete' ? output : '',
    tool_error: call.status === 'error' ? output : '',
    created_at: call.started_at,
    updated_at: call.finished_at ?? call.started_at,
    ...(call.step ? { step: call.step } : {}),
    status: call.status,
  };
}

/**
 * The latest user turn that failed async generation and has no assistant reply after it in the list.
 * Used for composer retry affordance and resuming job polling after refresh.
 */
export function lastUserTurnWithGenerationError(messages: readonly ChatMessage[]): ChatMessage | null {
  let lastUserIdx = -1;
  for (let i = messages.length - 1; i >= 0; i--) {
    if (messages[i].origin === 'User') {
      lastUserIdx = i;
      break;
    }
  }
  if (lastUserIdx < 0) {
    return null;
  }
  const userMsg = messages[lastUserIdx];
  const err = userMsg.last_error_message?.trim();
  if (!err) {
    return null;
  }
  const hasAssistantAfter = messages.slice(lastUserIdx + 1).some(m => m.origin === 'Assistant');
  if (hasAssistantAfter) {
    return null;
  }
  return userMsg;
}
