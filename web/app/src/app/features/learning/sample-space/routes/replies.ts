import type { Chat } from '../../../../core/models/chat.model';
import type {
  ActiveChatMessageJob,
  AgentPrompt,
  AgentPromptResponse,
  ChatTurnProgress,
  ChatTurnToolCall,
  Job,
} from '../../../../core/models/job.model';
import type { ChatMessage } from '../../../../core/models/message.model';
import type { ExpressionKey } from '../art';
import { PERSONALITIES, THREADS } from '../cast';
import { SampleError, ago, ahead, notFound } from '../sample-route';
import { EVERYDAY_MODEL, MODELS } from './account';
import { Call, Sizes, call, replied } from './message';
import { MESSAGES, messagesOf } from './messages.data';
import { HANA, addHana } from './personalities.data';
import { HANA_APPROVED, HANA_INTRO, hanaDeclined, nextLine } from './replies.data';
import { SUMMARIES } from './summaries';
import { CHATS } from './threads.data';

/** A reply on its way: the screen asks for its job every second and shows what is there so far. */
interface Turn {
  chat: Chat;
  job: Job;
  face: ExpressionKey;
  calls: Call[];
  /** The rest of the text, in the pieces it will arrive in. */
  coming: string[];
  timer?: ReturnType<typeof setInterval>;
  /** Messages sent while this reply was being written. They are answered next. */
  after: ChatMessage[];
}

const PIECES = 5;
const PIECE_MS = 800;

const turns: Turn[] = [];
const isRunning = (turn: Turn): boolean => turn.job.status === 'pending' || turn.job.status === 'processing';
const running = (chatId: string): Turn | undefined => turns.find(t => t.chat.id === chatId && isRunning(t));

function begin(chat: Chat, reference: string, face: ExpressionKey): Turn {
  const job: Job = {
    id: crypto.randomUUID(),
    user_id: 'sample-robin',
    job_type: 'chat_message',
    reference,
    status: 'pending',
    draft_deltas: [],
    created_at: ago(0),
    updated_at: ago(0),
  };
  const turn: Turn = { chat, job, face, calls: [], coming: [], after: [] };
  turns.push(turn);
  return turn;
}

/** Cuts a text between words into a few pieces of about the same length. */
function pieces(text: string): string[] {
  const words = text.split(/(?<=\s)/);
  const size = Math.ceil(words.length / PIECES);
  return Array.from({ length: PIECES }, (_, i) => words.slice(i * size, (i + 1) * size).join('')).filter(Boolean);
}

/** Lets a text arrive piece by piece, and saves it as a message at the end. */
function write(turn: Turn, text: string): Turn {
  turn.coming = pieces(text);
  turn.timer = setInterval(() => {
    turn.job.status = 'processing';
    const next = turn.coming.shift();
    if (next === undefined) finish(turn, 'complete');
    else turn.job.draft_deltas = [...(turn.job.draft_deltas ?? []), next];
  }, PIECE_MS);
  return turn;
}

function finish(turn: Turn, status: 'complete' | 'cancelled'): void {
  clearInterval(turn.timer);
  const text = (turn.job.draft_deltas ?? []).join('');
  if (text) turn.job.result_id = save(turn, text).id;
  Object.assign(turn.job, { status, progress: undefined, updated_at: ago(0) });
  const [next, ...later] = turn.after;
  if (next) answerTo(turn.chat, next).after.push(...later);
}

const tokens = (text: string): number => Math.ceil(text.length / 4);

/** What the reply was sent, counted from what is in the thread since it was last summed up. */
function sizes(chat: Chat): Sizes {
  const all = messagesOf(chat.id);
  const recent = all.slice(all.map(m => !!m.checkpoint_completed_at).lastIndexOf(true) + 1);
  const sum = (count: (m: ChatMessage) => number) => recent.reduce((total, m) => total + count(m), 0);
  return {
    checkpoint_summary: tokens(SUMMARIES[chat.id] ?? ''),
    history_turn: sum(m => tokens(m.message)),
    history_tool_calls: sum(m => (m.tool_calls ?? []).reduce((total, c) => total + tokens(c.tool_input + c.tool_output), 0)),
  };
}

function save(turn: Turn, text: string): ChatMessage {
  const { chat, face, calls } = turn;
  const model = MODELS.find(m => m.id === chat.model_id) ?? EVERYDAY_MODEL;
  const message = replied(
    chat.id,
    ago(0),
    { who: chat.personality_id ?? PERSONALITIES.juno, face, calls, model, sizes: sizes(chat) },
    text,
  );
  add(message);
  return message;
}

export function add(message: ChatMessage): void {
  MESSAGES.push(message);
  const chat = CHATS.find(c => c.id === message.chat_id);
  if (chat) Object.assign(chat, { last_message_time: message.sent_at, updated_at: message.sent_at });
}

/** Starts a reply to a message, or puts it in line behind the one being written. */
export function answerTo(chat: Chat, message: ChatMessage): Turn {
  const busy = running(chat.id);
  if (busy) {
    busy.after.push(message);
    return busy;
  }
  const [face, text] = nextLine(chat.personality_id ?? PERSONALITIES.juno, message.message);
  return write(begin(chat, message.id, face), text);
}

export function jobOf(id: string): Job {
  const turn = turns.find(t => t.job.id === id);
  if (!turn) throw notFound('Job');
  return turn.job;
}

export function cancel(id: string): Job {
  const turn = turns.find(t => t.job.id === id);
  if (!turn) throw notFound('Job');
  if (isRunning(turn)) finish(turn, 'cancelled');
  return turn.job;
}

export function activeIn(chatId: string): ActiveChatMessageJob | undefined {
  const job = running(chatId)?.job;
  return job && { job_id: job.id, status: job.status, job_type: 'chat_message', message_id: job.reference };
}

// The card in "Someone to practise with": Juno has written Hana down and waits for a yes or a no.

const hanaRequest = { name: HANA.name, system_prompt: HANA.system_prompt };
const hanaCall: ChatTurnToolCall = {
  id: 'sample-create-hana',
  name: 'create_personality',
  input: JSON.stringify(hanaRequest),
  status: 'running',
  round: 1,
  started_at: ago(0, 0, 5),
};
const hanaPrompt: AgentPrompt = {
  id: 'sample-approve-hana',
  source: 'tool_approval',
  tool_call_id: hanaCall.id,
  expires_at: ahead(0, 1),
  payload: {
    kind: 'approval',
    title: `Create a new personality, “${HANA.name}”`,
    message: 'Nothing is created unless you approve. You can edit or delete it later on its page.',
    tool_name: hanaCall.name,
    changes: [
      { field: 'name', label: 'Name', after: HANA.name },
      { field: 'system_prompt', label: 'Prompt', after: HANA.system_prompt, long: true },
    ],
  },
};

const inProgress = (progress: ChatTurnProgress): string => JSON.stringify(progress);

const practise = CHATS.find(c => c.id === THREADS.newFriend);
const question = messagesOf(THREADS.newFriend).at(-1);
if (practise && question) {
  Object.assign(begin(practise, question.id, 'happy').job, {
    status: 'processing',
    draft_deltas: [HANA_INTRO],
    progress: inProgress({ tool_calls: [hanaCall], prompt: hanaPrompt }),
  });
}

/** Yes or no to Hana. */
export function answerPrompt(chatId: string, promptId: string, { action, note = '' }: AgentPromptResponse): void {
  const turn = running(chatId);
  if (promptId !== hanaPrompt.id || !turn || turn.timer) throw new SampleError(409, 'This question is no longer open.');
  const yes = action === 'accept';
  const output = yes
    ? {
        status: 'created',
        approved: true,
        personality_id: addHana().id,
        name: HANA.name,
        instruction: 'Tell the user it was created. They can start a thread with it from the personality picker.',
      }
    : { approved: false, changed: false, status: 'declined', instruction: 'The user did not approve this, so nothing was created.', note };
  turn.calls = [call(hanaCall.name, hanaRequest, output)];
  turn.face = yes ? 'happy' : 'content';
  turn.job.progress = inProgress({ tool_calls: [{ ...hanaCall, status: 'complete', output: JSON.stringify(output) }] });
  write(turn, `\n\n${yes ? HANA_APPROVED : hanaDeclined(note.trim())}`);
}
