import { ChatMessage, ContextBreakdown } from '../../../core/models/message.model';
import { CONTEXT_HISTORY_MAX, contextHistory, contextTurns, sameTurns, shortTokens } from './context-history.helpers';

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

const turn = (id: string, breakdown: ContextBreakdown) => ({ id, breakdown, afterCheckpoint: false });

describe('contextHistory', () => {
  it('groups the sources and puts unknown or unattributed tokens under Other', () => {
    const [point] = contextHistory([
      turn(
        'a',
        snapshot(
          {
            system_prompt: 100,
            tool_definitions: 50,
            memory_context: 30,
            history_turn: 400,
            tool_result: 15,
            history_tool_calls: 5,
            brand_new: 5,
          },
          { total_tokens: 700 },
        ),
      ),
    ]);
    expect(point.groups).toEqual([150, 30, 400, 20, 100]);
    expect(point.total).toBe(700);
    expect(point.ceiling).toBe(30000);
  });

  it('scales sources that add up to more than the total, as after an Advanced run compacts', () => {
    const [point] = contextHistory([turn('a', snapshot({ history_turn: 100, tool_result: 300 }, { total_tokens: 200 }))]);
    expect(point.groups).toEqual([0, 0, 50, 150, 0]);
  });

  it('keeps the newest replies', () => {
    const many = Array.from({ length: CONTEXT_HISTORY_MAX + 5 }, (_, i) => turn(`t${i}`, snapshot({ history_turn: i + 1 })));
    const history = contextHistory(many);
    expect(history).toHaveLength(CONTEXT_HISTORY_MAX);
    expect(history[0].id).toBe('t5');
  });
});

describe('contextTurns', () => {
  it('marks the first reply after a checkpoint, even past one with no snapshot', () => {
    const at = '2026-12-23T09:00:00Z';
    const breakdown = snapshot({ history_turn: 1 });
    const messages = [
      { id: 'a', context_breakdown: breakdown, checkpoint_completed_at: at },
      { id: 'u' },
      { id: 'b', context_breakdown: breakdown },
      { id: 'no-snapshot', checkpoint_completed_at: at },
      { id: 'c', context_breakdown: breakdown },
      { id: 'd', context_breakdown: breakdown, checkpoint_completed_at: at },
    ] as ChatMessage[];
    const turns = contextTurns(messages);
    expect(turns.map(t => t.afterCheckpoint)).toEqual([false, true, true, false]);
    expect(sameTurns(turns, contextTurns(messages.map(m => ({ ...m, checkpoint_completed_at: null }))))).toBe(false);
  });

  it('takes only messages with a snapshot, and compares by content identity', () => {
    const breakdown = snapshot({ history_turn: 1 });
    const messages = [{ id: 'u' }, { id: 'a', context_breakdown: breakdown }, { id: 'b', context_breakdown: null }] as ChatMessage[];
    const turns = contextTurns(messages);
    expect(turns).toEqual([{ id: 'a', breakdown, afterCheckpoint: false }]);
    expect(sameTurns(turns, contextTurns(messages))).toBe(true);
    expect(sameTurns(turns, [turn('a', { ...breakdown })])).toBe(false);
  });
});

describe('shortTokens', () => {
  it('keeps about three digits and never rounds up to 1000 of a unit', () => {
    expect([0, 885, 1000, 1249, 17_888, 99_949, 99_960, 116_400, 999_499, 999_600, 1_250_000].map(shortTokens)).toEqual([
      '0',
      '885',
      '1k',
      '1.2k',
      '17.9k',
      '99.9k',
      '100k',
      '116k',
      '999k',
      '1m',
      '1.3m',
    ]);
  });
});
