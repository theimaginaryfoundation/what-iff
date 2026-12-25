import type { AgentJob } from '../../../../core/models/agent-job.model';
import { PERSONALITIES } from '../cast';
import { SampleCall, SampleError, SampleRoute, ago, find, paged, remove } from '../sample-route';
import { RUN_BY_HAND, RUN_NOTHING, jobs } from './jobs.data';
import { jobRun, replied } from './message';
import { add } from './replies';
import { readSchedule } from './schedule';
import { skills } from './skills.data';
import { createThread } from './threads';
import { CHATS } from './threads.data';

const job = ({ params }: SampleCall): AgentJob => find(jobs, params['id'], 'Job');

function matching({ query }: SampleCall): AgentJob[] {
  const statuses = query.get('status')?.split(',');
  const type = query.get('schedule_type');
  const search = query.get('search')?.toLowerCase() ?? '';
  return jobs.filter(
    j =>
      (!statuses || statuses.includes(j.status)) &&
      (!type || j.schedule_type === type) &&
      `${j.title} ${j.prompt}`.toLowerCase().includes(search),
  );
}

/** The form sends every field, with '' for "not set". */
function save(target: AgentJob, body: SampleCall['body']): AgentJob {
  const sent = Object.fromEntries(Object.entries(body).map(([key, value]) => [key, value === '' ? null : value]));
  Object.assign(target, sent, { updated_at: ago(0) });
  const input = body['schedule_input'];
  if (typeof input === 'string' && input) {
    const { next_runs, human_summary, ...schedule } = readSchedule(input);
    Object.assign(target, schedule, { timezone: target.timezone, next_run_at: next_runs[0] });
  }
  return target;
}

function create(body: SampleCall['body']): AgentJob {
  const created = save(
    {
      id: crypto.randomUUID(),
      user_id: 'sample-robin',
      prompt: '',
      schedule_input: '',
      schedule_type: 'cron',
      timezone: 'UTC',
      status: 'active',
      run_count: 0,
      rituals: [],
      created_at: ago(0),
      updated_at: ago(0),
    },
    body,
  );
  jobs.unshift(created);
  return created;
}

/** Robin's own jobs have an answer ready. One made here can only show where its answer would go. */
function runNow(target: AgentJob): { status: string } {
  target.chat_id ??= createThread({ name: target.title ?? 'A new job', personality_id: target.personality_id ?? undefined }).id;
  const chat = CHATS.find(c => c.id === target.chat_id);
  add(
    replied(
      target.chat_id,
      ago(0),
      { who: target.personality_id ?? chat?.personality_id ?? PERSONALITIES.juno, face: 'content' },
      RUN_BY_HAND[target.id] ?? RUN_NOTHING,
      { job_run: jobRun(target) },
    ),
  );
  target.run_count += 1;
  target.last_run_at = ago(0);
  if (target.schedule_type === 'at') Object.assign(target, { status: 'complete', next_run_at: null });
  return { status: 'started' };
}

function attachSkill(target: AgentJob, skillId: string): void {
  const attached = target.rituals ?? [];
  if (attached.some(s => s.id === skillId)) throw new SampleError(409, 'That skill is already on this job.');
  target.rituals = [...attached, find(skills, skillId, 'Skill')];
}

export const JOB_ROUTES: readonly SampleRoute[] = [
  ['GET /agent-job', call => paged(matching(call), call.query)],
  ['POST /agent-job', ({ body }) => create(body)],
  ['POST /agent-job/schedule/parse', ({ body }) => readSchedule(String(body['schedule_input']))],
  ['GET /agent-job/:id', job],
  ['PUT /agent-job/:id', call => save(job(call), call.body)],
  ['DELETE /agent-job/:id', ({ params }) => remove(jobs, params['id'])],
  ['PUT /agent-job/:id/status', call => Object.assign(job(call), { status: call.body['status'] })],
  ['POST /agent-job/:id/run', call => runNow(job(call))],
  ['POST /agent-job/:id/rituals/:skill', call => attachSkill(job(call), call.params['skill'])],
  [
    'DELETE /agent-job/:id/rituals/:skill',
    call => {
      job(call).rituals = job(call).rituals?.filter(s => s.id !== call.params['skill']);
    },
  ],
];
