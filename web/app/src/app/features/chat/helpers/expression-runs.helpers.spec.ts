import { of, throwError } from 'rxjs';

import { ChatTurnToolCall } from '../../../core/models/job.model';
import { ChatMessage } from '../../../core/models/message.model';
import { ChatExpressionRun } from '../../../core/models/personality-media-job.model';
import { ExpressionRunsService } from '../../../core/services/expression-runs.service';
import { parseGenerateExpressionsOutput } from '../components/expression-candidates-card/expression-candidates-card.helpers';
import { ExpressionRunsTracker } from '../expression-runs-tracker';
import { expressionJobIdsShown, expressionRunToolCall, withExpressionRuns } from './expression-runs.helpers';
import { GroupedItem, groupMessages } from './message-grouping.helpers';

function run(jobId: string, createdAt: string, status: ChatExpressionRun['status'] = 'complete'): ChatExpressionRun {
  return {
    job_id: jobId,
    status,
    personality_id: 'p-1',
    personality_name: 'Vix',
    candidates: status === 'complete' ? [{ candidate_id: `img-${jobId}`, expression: 'smug' }] : [],
    created_at: createdAt,
  };
}

function message(id: string, origin: 'User' | 'Assistant', sentAt: string, toolOutput?: string): ChatMessage {
  return {
    id,
    chat_id: 'c-1',
    message: id,
    origin,
    sent_at: sentAt,
    tool_calls: toolOutput
      ? [
          {
            id: `tc-${id}`,
            chat_message_id: id,
            tool_name: 'generate_expressions',
            tool_input: '{}',
            tool_output: toolOutput,
            tool_error: '',
            created_at: sentAt,
            updated_at: sentAt,
          },
        ]
      : undefined,
  } as ChatMessage;
}

const kinds = (groups: readonly GroupedItem[]) =>
  groups.map(g => (g.kind === 'message-group' ? `msg:${g.messages[0].id}` : g.kind === 'expression-run' ? `run:${g.toolCall.id}` : g.kind));

describe('expression run helpers', () => {
  it('turns a run into a generate_expressions result the card reads', () => {
    const ready = parseGenerateExpressionsOutput(expressionRunToolCall(run('j1', '2026-12-03T10:00:00Z')).tool_output);
    expect(ready).toMatchObject({ status: 'ready', personality_id: 'p-1', personality_name: 'Vix', job_id: 'j1' });
    expect(ready?.candidates).toEqual([{ candidate_id: 'img-j1', expression: 'smug' }]);

    const pending = parseGenerateExpressionsOutput(expressionRunToolCall(run('j2', '2026-12-03T10:00:00Z', 'processing')).tool_output);
    expect(pending?.status).toBe('pending');
  });

  it('knows which runs a saved or live tool call already shows', () => {
    const saved = message(
      'a1',
      'Assistant',
      '2026-12-03T10:01:00Z',
      JSON.stringify({ status: 'ready', personality_id: 'p-1', job_id: 'j1' }),
    );
    const live: ChatTurnToolCall[] = [
      {
        id: 'x',
        name: 'generate_expressions',
        status: 'complete',
        output: JSON.stringify({ status: 'pending', personality_id: 'p-1', job_id: 'j2' }),
        round: 0,
        started_at: '',
      },
      { id: 'y', name: 'generate_expressions', status: 'running', round: 0, started_at: '' },
      { id: 'z', name: 'list', status: 'complete', output: JSON.stringify({ job_id: 'j3' }), round: 0, started_at: '' },
    ];
    expect([...expressionJobIdsShown([saved], live)].sort()).toEqual(['j1', 'j2']);
  });

  it('adds a card for each run no tool call shows, in time order', () => {
    const groups = groupMessages([
      message('u1', 'User', '2026-12-03T10:00:00Z'),
      message('a1', 'Assistant', '2026-12-03T10:02:00Z'),
      message('u2', 'User', '2026-12-03T10:05:00Z'),
    ]);
    const out = withExpressionRuns(
      groups,
      [run('late', '2026-12-03T10:06:00Z'), run('stopped', '2026-12-03T10:00:30Z'), run('shown', '2026-12-03T10:01:00Z')],
      new Set(['shown']),
      '2026-12-03T10:00:00Z',
      false,
    );
    expect(kinds(out)).toEqual(['msg:u1', 'run:expression-run-stopped', 'msg:a1', 'msg:u2', 'run:expression-run-late']);
  });

  it('leaves out a run older than loaded history only while more history can load', () => {
    const groups = groupMessages([message('u1', 'User', '2026-12-03T10:00:00Z')]);
    const old = [run('old', '2026-12-03T09:00:00Z')];
    expect(kinds(withExpressionRuns(groups, old, new Set(), '2026-12-03T10:00:00Z', true))).toEqual(['msg:u1']);
    expect(kinds(withExpressionRuns(groups, old, new Set(), '2026-12-03T10:00:00Z', false))).toEqual(['run:expression-run-old', 'msg:u1']);
  });
});

describe('ExpressionRunsTracker', () => {
  it('loads the chat runs, keeps only the latest load, and clears on a chat switch', async () => {
    const list = vi.fn().mockReturnValue(of([run('j1', '2026-12-03T10:00:00Z')]));
    const tracker = new ExpressionRunsTracker({ list } as unknown as ExpressionRunsService);
    await tracker.load('c-1');
    expect(list).toHaveBeenCalledWith('c-1');
    expect(tracker.runs().map(r => r.job_id)).toEqual(['j1']);

    list.mockReturnValue(throwError(() => new Error('down')));
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    await tracker.load('c-2');
    expect(tracker.runs()).toEqual([]);
    expect(warn).toHaveBeenCalled();
    warn.mockRestore();

    await tracker.load(null);
    expect(tracker.runs()).toEqual([]);
  });
});
