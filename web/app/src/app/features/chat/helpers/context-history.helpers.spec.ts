import { ChatMessage, ContextBreakdown } from '../../../core/models/message.model';
import { CONTEXT_HISTORY_MAX, contextHistory, contextTurns, sameTurns } from './context-history.helpers';

function snapshot(tokens: Record<string, number>, extra: Partial<ContextBreakdown> = {}): ContextBreakdown {
  const segments = Object.entries(tokens).map(([kind, n]) => ({ kind, tokens: n, segments: 1, cacheable: false }));
  return {
    segments,
    total_tokens: segments.reduce((n, s) => n + s.tokens, 0),
    budget_tokens: 30000,
    captured_at: '2026-12-23T09:00:00Z',
    ...extra,
  };
}

const turn = (id: string, breakdown: ContextBreakdown) => ({ id, breakdown });

describe('contextHistory', () => {
  it('groups the sources and puts unknown or unattributed tokens under Other', () => {
    const [point] = contextHistory([
      turn('a', snapshot({ system_prompt: 100, tool_definitions: 50, memory_context: 30, history_turn: 400, tool_result: 20, brand_new: 5 }, { total_tokens: 700 })),
    ]);
    expect(point.groups).toEqual([150, 30, 400, 20, 100]);
    expect(point.total).toBe(700);
    expect(point.ceiling).toBe(30000);
  });

  it('scales sources that add up to more than the total, as after an Advanced run compacts', () => {
    const [point] = contextHistory([turn('a', snapshot({ history_turn: 100, tool_result: 300 }, { total_tokens: 200 }))]);
    expect(point.groups).toEqual([0, 0, 50, 150, 0]);
  });

  it('marks a checkpoint when the summary changes and the history shrinks, and nothing else', () => {
    const history = contextHistory([
      turn('a', snapshot({ checkpoint_summary: 100, history_turn: 9000 })),
      turn('b', snapshot({ checkpoint_summary: 180, history_turn: 1000 })),
      turn('c', snapshot({ checkpoint_summary: 180, history_turn: 500 })),
      turn('d', snapshot({ checkpoint_summary: 200, history_turn: 600 })),
    ]);
    expect(history.map(p => p.afterCheckpoint)).toEqual([false, true, false, false]);
  });

  it('keeps the newest replies', () => {
    const many = Array.from({ length: CONTEXT_HISTORY_MAX + 5 }, (_, i) => turn(`t${i}`, snapshot({ history_turn: i + 1 })));
    const history = contextHistory(many);
    expect(history).toHaveLength(CONTEXT_HISTORY_MAX);
    expect(history[0].id).toBe('t5');
  });
});

describe('contextTurns', () => {
  it('takes only messages with a snapshot, and compares by content identity', () => {
    const breakdown = snapshot({ history_turn: 1 });
    const messages = [{ id: 'u' }, { id: 'a', context_breakdown: breakdown }, { id: 'b', context_breakdown: null }] as ChatMessage[];
    const turns = contextTurns(messages);
    expect(turns).toEqual([{ id: 'a', breakdown }]);
    expect(sameTurns(turns, contextTurns(messages))).toBe(true);
    expect(sameTurns(turns, [turn('a', { ...breakdown })])).toBe(false);
  });
});
