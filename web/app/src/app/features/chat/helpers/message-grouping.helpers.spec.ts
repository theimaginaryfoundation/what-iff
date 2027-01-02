import { ChatMessage } from '../../../core/models/message.model';
import { ToolCall } from '../../../core/models/toolcall.model';
import {
  GroupedItem,
  appendLiveToolCallGroup,
  appendPendingAssistantGroup,
  groupMessages,
  lastUserTurnWithGenerationError,
  needsJobRunPlaceholder,
  needsPendingAssistantPlaceholder,
  pendingAssistantPlaceholderMessage,
  rerunnableTurn,
  withForkDividers,
  withForkLinks,
} from './message-grouping.helpers';
import { CHAT_PENDING_ASSISTANT_MESSAGE_ID } from '../chat.constants';

/** One string per item, so that a list's layout reads at a glance. */
function layout(groups: readonly GroupedItem[]): string[] {
  return groups.map(g => {
    if (g.kind === 'message-group') return g.messages.map(m => m.id).join(',');
    if (g.kind === 'fork-divider') return `[${g.join}]`;
    if (g.kind === 'fork-links') return `[forks ${g.forks.map(f => f.id).join(',')}]`;
    return `[${g.kind}]`;
  });
}

describe('withForkDividers', () => {
  const fork = { chatId: 'fork', createdAt: '2026-12-20T12:00:00Z' };
  const sent = (id: string, chat_id: string, day: number, extra: Partial<ChatMessage> = {}) =>
    message(id, 'User', { chat_id, sent_at: `2026-12-${day}T09:00:00Z`, ...extra });
  const shape = (...messages: ChatMessage[]) => layout(withForkDividers(groupMessages(messages), messages, fork));

  it('marks where the fork was made, between the copies and what was sent after', () => {
    expect(shape(sent('c1', 'fork', 10), sent('c2', 'fork', 11), sent('n1', 'fork', 21))).toEqual(['c1,c2', '[forked]', 'n1']);
  });

  it('marks it at the end while nothing has been sent, and at the start when nothing was copied', () => {
    expect(shape(sent('c1', 'fork', 10))).toEqual(['c1', '[forked]']);
    expect(shape(sent('n1', 'fork', 21))).toEqual(['[forked]', 'n1']);
  });

  it('also marks where the other thread’s messages end', () => {
    expect(shape(sent('p1', 'original', 8), sent('p2', 'parent', 9), sent('c1', 'fork', 10), sent('n1', 'fork', 21))).toEqual([
      'p1,p2',
      '[original]',
      'c1',
      '[forked]',
      'n1',
    ]);
  });

  it('still says that the model changed where the fork was made', () => {
    const by = (generation_model: string) => ({ generation_model });
    expect(shape(sent('c1', 'fork', 10, by('a')), sent('n1', 'fork', 21, by('b')))).toEqual([
      'c1',
      '[forked]',
      '[model-change-divider]',
      'n1',
    ]);
  });

  it('marks nothing until the thread’s own messages are loaded', () => {
    expect(shape()).toEqual([]);
    expect(shape(sent('p1', 'parent', 8))).toEqual(['p1']);
  });
});

describe('withForkLinks', () => {
  const groups = groupMessages([message('u1', 'User'), message('a1', 'Assistant'), message('a2', 'Assistant'), message('u2', 'User')]);
  const fork = (id: string, forked_from_message_id?: string) => ({ id, name: id, forked_from_message_id });

  it('links each fork under the message it was forked from, oldest first', () => {
    expect(layout(withForkLinks(groups, [fork('newer', 'a1'), fork('last', 'u2'), fork('older', 'a1')]))).toEqual([
      'u1',
      'a1',
      '[forks older,newer]',
      'a2',
      'u2',
      '[forks last]',
    ]);
  });

  it('leaves out a fork whose message is not loaded or not known', () => {
    expect(layout(withForkLinks(groups, [fork('f1', 'further-up'), fork('f2')]))).toEqual(['u1', 'a1,a2', 'u2']);
  });

  it('goes under the whole reply when that has tool calls', () => {
    const reply = message('a1', 'Assistant', { tool_calls: [{ id: 't1', name: 'search' } as unknown as ToolCall] });
    expect(layout(withForkLinks(groupMessages([reply, message('a2', 'Assistant')]), [fork('f1', 'a1')]))).toEqual([
      '[tool-call-group]',
      'a1',
      '[forks f1]',
      'a2',
    ]);
  });
});

describe('rerunnableTurn', () => {
  const asked = message('u', 'User');
  const reply = message('a', 'Assistant');
  const rerunnable = (...messages: ChatMessage[]) => rerunnableTurn(messages)?.reply.id ?? null;

  it('is the reply right after the latest message', () => {
    expect(rerunnableTurn([message('old', 'Assistant'), asked, reply])).toEqual({ asked, reply });
    expect(rerunnable(asked, reply, message('u2', 'User'))).toBeNull();
    expect(rerunnable(reply)).toBeNull();
    expect(rerunnable()).toBeNull();
  });

  it('is not a scheduled job’s reply, or a second post after the reply', () => {
    expect(rerunnable(asked, message('a', 'Assistant', { job_run: { agent_job_id: 'j' } }))).toBeNull();
    expect(rerunnable(asked, reply, message('post', 'Assistant'))).toBeNull();
  });

  it('is not a reply that took in a follow-up, unless the message before simply failed', () => {
    expect(rerunnable(message('first', 'User'), asked, reply)).toBeNull();
    expect(rerunnable(message('first', 'User', { last_error_message: 'Failed' }), asked, reply)).toBe('a');
  });
});

describe('groupMessages', () => {
  it('returns an empty list for no messages', () => {
    expect(groupMessages([])).toEqual([]);
  });

  it('clusters consecutive messages from the same author', () => {
    const groups = groupMessages([message('1', 'User'), message('2', 'User'), message('3', 'Assistant')]);

    expect(groups.length).toBe(2);
    expect(groups[0].kind).toBe('message-group');
    if (groups[0].kind === 'message-group') {
      expect(groups[0].messages.map(m => m.id)).toEqual(['1', '2']);
    }
  });

  it('splits assistant groups when generation personality changes', () => {
    const groups = groupMessages([
      message('1', 'Assistant', { generation_personality: 'Kai' }),
      message('2', 'Assistant', { generation_personality: 'Mira' }),
    ]);

    expect(groups.map(g => g.kind)).toEqual(['message-group', 'message-group']);
    expect(groups[0].kind).toBe('message-group');
    expect(groups[1].kind).toBe('message-group');
    if (groups[0].kind === 'message-group' && groups[1].kind === 'message-group') {
      expect(groups[0].messages.map(m => m.id)).toEqual(['1']);
      expect(groups[1].messages.map(m => m.id)).toEqual(['2']);
    }
  });

  it('splits assistant groups when generation expression changes', () => {
    const groups = groupMessages([
      message('1', 'Assistant', {
        generation_personality: 'Kai',
        generation_expression_key: 'happy',
        generation_expression_image_url: '/api/image-gallery/happy?size=full',
      }),
      message('2', 'Assistant', {
        generation_personality: 'Kai',
        generation_expression_key: 'sad',
        generation_expression_image_url: '/api/image-gallery/sad?size=full',
      }),
    ]);

    expect(groups.map(g => g.kind)).toEqual(['message-group', 'message-group']);
    if (groups[0].kind === 'message-group' && groups[1].kind === 'message-group') {
      expect(groups[0].messages.map(m => m.id)).toEqual(['1']);
      expect(groups[1].messages.map(m => m.id)).toEqual(['2']);
    }
  });

  it('keeps system-like messages as standalone items', () => {
    const groups = groupMessages([
      message('1', 'User'),
      { ...message('2', 'Assistant'), origin: 'System' as ChatMessage['origin'] },
      message('3', 'User'),
    ]);

    expect(groups.map(g => g.kind)).toEqual(['message-group', 'system-message', 'message-group']);
  });

  it('adds a model-change divider when assistant model changes', () => {
    const groups = groupMessages([
      message('1', 'Assistant', { generation_model: 'gpt-a' }),
      message('2', 'Assistant', { generation_model: 'gpt-b' }),
    ]);

    expect(groups.map(g => g.kind)).toEqual(['message-group', 'model-change-divider', 'message-group']);
    const divider = groups[1];
    expect(divider.kind).toBe('model-change-divider');
    if (divider.kind === 'model-change-divider') {
      expect(divider.previousModel).toBe('gpt-a');
      expect(divider.model).toBe('gpt-b');
    }
  });

  it('emits tool-call groups before the related message bubble', () => {
    const groups = groupMessages([
      message('1', 'Assistant', {
        tool_calls: [
          {
            id: 'tool-1',
            chat_message_id: '1',
            tool_name: 'search',
            tool_input: '{}',
            tool_output: '{}',
            tool_error: '',
            created_at: '2024-01-01T00:00:00Z',
            updated_at: '2024-01-01T00:00:00Z',
          },
        ],
      }),
    ]);

    expect(groups.map(g => g.kind)).toEqual(['tool-call-group', 'message-group']);
  });

  it('does not emit an empty assistant bubble when a message only contains tool calls', () => {
    const groups = groupMessages([
      message('1', 'Assistant', {
        message: '   ',
        tool_calls: [
          {
            id: 'tool-1',
            chat_message_id: '1',
            tool_name: 'search',
            tool_input: '{}',
            tool_output: '{}',
            tool_error: '',
            created_at: '2024-01-01T00:00:00Z',
            updated_at: '2024-01-01T00:00:00Z',
          },
        ],
      }),
    ]);

    expect(groups.map(g => g.kind)).toEqual(['tool-call-group']);
  });

  it('keeps the bubble of a reply that only shows a connector form', () => {
    const groups = groupMessages([
      message('1', 'Assistant', {
        message: '',
        tool_calls: [
          {
            id: 'tool-1',
            chat_message_id: '1',
            tool_name: 'mcp__e6e3ca45__issue_write',
            tool_input: '{}',
            tool_output: '',
            tool_error: 'An interactive form has been shown to the user.',
            app: { server_id: 's', resource_uri: 'ui://github/issue-write', tool_name: 'issue_write' },
            created_at: '2024-01-01T00:00:00Z',
            updated_at: '2024-01-01T00:00:00Z',
          },
        ],
      }),
    ]);

    expect(groups.map(g => g.kind)).toEqual(['tool-call-group', 'message-group']);
  });

  it("leaves an Advanced reply's step tool calls to its working notes", () => {
    const tool = (id: string) => ({
      id,
      chat_message_id: '1',
      tool_name: 'search',
      tool_input: '{}',
      tool_output: '{}',
      tool_error: '',
      created_at: '2024-01-01T00:00:00Z',
      updated_at: '2024-01-01T00:00:00Z',
    });
    const agent_run = { version: 1, steps: [{ step: 1, events: [{ kind: 'tool_call', tool_call_id: 'tool-1' }] }] };

    const noted = groupMessages([message('1', 'Assistant', { message: '', tool_calls: [tool('tool-1')], agent_run })]);
    expect(noted.map(g => g.kind)).toEqual(['message-group']);

    const mixed = groupMessages([message('1', 'Assistant', { message: '', tool_calls: [tool('tool-1'), tool('tool-2')], agent_run })]);
    expect(mixed.map(g => g.kind)).toEqual(['tool-call-group', 'message-group']);
    expect(mixed[0].kind === 'tool-call-group' && mixed[0].toolCalls.map(c => c.id)).toEqual(['tool-2']);
  });
});

describe('needsPendingAssistantPlaceholder', () => {
  it('is false when no assistant job is pending', () => {
    expect(needsPendingAssistantPlaceholder([message('1', 'User')], false)).toBe(false);
  });

  it('is true when a job is pending on an empty chat', () => {
    expect(needsPendingAssistantPlaceholder([], true)).toBe(true);
  });

  it('is true when a job is pending, user last, no assistant after', () => {
    expect(needsPendingAssistantPlaceholder([message('1', 'User')], true)).toBe(true);
  });

  it('is false once an assistant message exists after the last user', () => {
    expect(needsPendingAssistantPlaceholder([message('1', 'User'), message('2', 'Assistant')], true)).toBe(false);
  });
});

describe('needsJobRunPlaceholder', () => {
  const history = [message('1', 'User'), message('2', 'Assistant')];

  it('shows a run after an earlier reply, which the user-turn rule would hide', () => {
    expect(needsPendingAssistantPlaceholder(history, true)).toBe(false);
    expect(needsJobRunPlaceholder(history, true, '2')).toBe(true);
  });

  it("is false once the run's reply lands after the anchor, or when nothing is pending", () => {
    expect(needsJobRunPlaceholder([...history, message('3', 'Assistant')], true, '2')).toBe(false);
    expect(needsJobRunPlaceholder(history, false, '2')).toBe(false);
  });

  it('treats an empty thread or an anchor no longer loaded as "any reply"', () => {
    expect(needsJobRunPlaceholder([], true, null)).toBe(true);
    expect(needsJobRunPlaceholder(history, true, null)).toBe(false);
    expect(needsJobRunPlaceholder(history, true, 'gone')).toBe(false);
  });
});

describe('appendPendingAssistantGroup', () => {
  it('appends a single-assistant message group', () => {
    const pending = pendingAssistantPlaceholderMessage({
      chatId: 'chat-1',
      draftText: 'Hello',
      generationPersonality: 'Kai',
      thinkingImageUrl: 'https://example.com/t.jpg',
    });
    expect(pending.id).toBe(CHAT_PENDING_ASSISTANT_MESSAGE_ID);
    expect(pending.message).toBe('Hello');
    expect(pending.model_reasoning).toBeUndefined();

    const thinking = pendingAssistantPlaceholderMessage({
      chatId: 'chat-1',
      draftText: '',
      draftReasoning: 'Weighing options',
      generationPersonality: 'Kai',
      thinkingImageUrl: null,
    });
    expect(thinking.model_reasoning).toBe('Weighing options');

    const queued = pendingAssistantPlaceholderMessage({
      chatId: 'chat-1',
      draftText: '',
      pendingStatus: 'Waiting for the previous reply…',
      generationPersonality: 'Kai',
      thinkingImageUrl: null,
    });
    expect(queued.pending_status).toBe('Waiting for the previous reply…');
    expect(pending.pending_status).toBeUndefined();

    const run = { agent_job_id: 'job-1', title: 'Weekly meal planning', prompt: 'Plan.' };
    const jobRun = pendingAssistantPlaceholderMessage({
      chatId: 'chat-1',
      draftText: '',
      pendingLabel: 'Job running',
      jobRun: run,
      generationPersonality: 'Kai',
      thinkingImageUrl: null,
    });
    expect(jobRun.job_run).toEqual(run);
    expect(pending.job_run).toBeUndefined();

    const extended = appendPendingAssistantGroup([], pending);
    expect(extended.length).toBe(1);
    expect(extended[0].kind).toBe('message-group');
    if (extended[0].kind === 'message-group') {
      expect(extended[0].messages).toEqual([pending]);
    }
  });
});

describe('appendLiveToolCallGroup', () => {
  const pending = pendingAssistantPlaceholderMessage({
    chatId: 'chat-1',
    draftText: '',
    generationPersonality: 'Kai',
    thinkingImageUrl: null,
  });

  it('adds nothing while the turn has made no tool calls', () => {
    expect(appendLiveToolCallGroup([], pending, [])).toEqual([]);
  });

  it('maps the timeline to a live tool-call group, splitting output by status', () => {
    const groups = appendLiveToolCallGroup([], pending, [
      {
        id: 'c1',
        name: 'recall_memories',
        input: '{"query":"fox"}',
        status: 'complete',
        output: '[1]',
        round: 0,
        started_at: 't0',
        finished_at: 't1',
      },
      { id: 'c2', name: 'fetch_url', status: 'error', output: 'timeout', round: 1, started_at: 't2', finished_at: 't3' },
      { id: 'c3', name: 'web_search', input: '{}', status: 'running', round: 1, started_at: 't4' },
    ]);

    expect(groups.length).toBe(1);
    const group = groups[0];
    expect(group.kind).toBe('tool-call-group');
    if (group.kind !== 'tool-call-group') return;
    expect(group.live).toBe(true);
    expect(group.message).toBe(pending);
    expect(group.toolCalls.map(c => [c.tool_name, c.status, c.tool_output, c.tool_error])).toEqual([
      ['recall_memories', 'complete', '[1]', ''],
      ['fetch_url', 'error', '', 'timeout'],
      ['web_search', 'running', '', ''],
    ]);
    expect(new Set(group.toolCalls.map(c => c.id)).size).toBe(3);

    const dupes = appendLiveToolCallGroup([], pending, [
      { id: '', name: 'a', status: 'complete', round: 0, started_at: 't0' },
      { id: '', name: 'b', status: 'running', round: 0, started_at: 't1' },
    ])[0];
    if (dupes.kind === 'tool-call-group') {
      expect(new Set(dupes.toolCalls.map(c => c.id)).size).toBe(2);
    }
    expect(group.toolCalls[2].updated_at).toBe('t4');
  });

  it("keeps a call's id when older calls drop off the front, and carries its step", () => {
    const calls = [
      { id: 'a', name: 'x', status: 'complete' as const, round: 0, step: 1, started_at: 't0' },
      { id: 'b', name: 'y', status: 'running' as const, round: 0, step: 2, started_at: 't1' },
    ];
    const before = appendLiveToolCallGroup([], pending, calls)[0];
    const after = appendLiveToolCallGroup([], pending, calls.slice(1))[0];
    if (before.kind !== 'tool-call-group' || after.kind !== 'tool-call-group') throw new Error('expected tool-call groups');
    expect(after.toolCalls[0].id).toBe(before.toolCalls[1].id);
    expect(after.toolCalls[0].step).toBe(2);
  });

  it("shows an Advanced turn's step and plan even before its first tool call", () => {
    const advanced = { step: 1, plan: [{ content: 'Look it up', status: 'in_progress' as const }] };
    const [group] = appendLiveToolCallGroup([], pending, [], advanced);
    expect(group.kind).toBe('tool-call-group');
    if (group.kind !== 'tool-call-group') return;
    expect(group.advanced).toEqual(advanced);
    expect(group.toolCalls).toEqual([]);
  });
});

describe('appendLiveToolCallGroup: memory load row', () => {
  const pending = pendingAssistantPlaceholderMessage({
    chatId: 'chat-1',
    draftText: '',
    generationPersonality: 'Kai',
    thinkingImageUrl: null,
  });
  const memory = { id: 'memory-enrichment', name: 'Load Memory', round: 0, started_at: 't0' };

  it('shows a running Load Memory row as an in-progress tool while memories load', () => {
    const group = appendLiveToolCallGroup([], pending, [{ ...memory, status: 'running' }])[0];
    expect(group.kind).toBe('tool-call-group');
    if (group.kind !== 'tool-call-group') return;
    expect(group.live).toBe(true);
    expect(group.toolCalls.map(c => [c.tool_name, c.status, c.tool_output])).toEqual([['Load Memory', 'running', '']]);
  });

  it('keeps the completed row, with the retrieved memories, ahead of later tool calls', () => {
    const group = appendLiveToolCallGroup([], pending, [
      { ...memory, status: 'complete', output: 'Retrieved memories:\n\n User likes tea', finished_at: 't1' },
      { id: 'call-1', name: 'find_context', status: 'running', round: 0, started_at: 't2' },
    ])[0];
    if (group.kind !== 'tool-call-group') throw new Error('expected a tool-call group');
    expect(group.toolCalls.map(c => c.tool_name)).toEqual(['Load Memory', 'find_context']);
    expect(group.toolCalls[0].tool_output).toContain('User likes tea');
  });
});

describe('lastUserTurnWithGenerationError', () => {
  it('returns the user message when it has an error and no assistant follows', () => {
    const u = message('u1', 'User', { last_error_message: 'boom' });
    expect(lastUserTurnWithGenerationError([u])).toBe(u);
  });

  it('returns null when an assistant replied after the user', () => {
    const u = message('u1', 'User', { last_error_message: 'boom' });
    const a = message('a1', 'Assistant');
    expect(lastUserTurnWithGenerationError([u, a])).toBeNull();
  });

  it('returns null without last_error_message', () => {
    expect(lastUserTurnWithGenerationError([message('u1', 'User')])).toBeNull();
  });
});

function message(id: string, origin: ChatMessage['origin'], overrides: Partial<ChatMessage> = {}): ChatMessage {
  return {
    id,
    chat_id: 'chat-1',
    message: `Message ${id}`,
    origin,
    sent_at: '2024-01-01T00:00:00Z',
    ...overrides,
  };
}
