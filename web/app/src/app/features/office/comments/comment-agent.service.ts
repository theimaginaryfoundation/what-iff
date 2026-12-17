import { Injectable, Signal, computed, effect, inject, signal, untracked } from '@angular/core';

import { CommentMessage, CommentRef } from '../../../core/models/message.model';
import { FileWorkspaceService } from '../../file-workspace/file-workspace.service';
import { CommentPerson, CommentThread } from './comment-threads';

/** The agent a person can mention in a comment: the agent of the chat the file is open in. */
export function agentPersonId(personalityId: string | null): string {
  return `agent:${personalityId ?? 'chat'}`;
}

/** A chat message as NewReplies reads it. */
interface ReplyLike {
  id: string;
  origin: string;
  sent_at?: string | null;
  comment_refs?: readonly { file_id: string }[] | null;
}

/**
 * The files a chat's new replies comment on (their `comment_refs`), each reply once. What the chat
 * holds when it has loaded is the baseline, so opening a chat (or loading older messages) does not
 * reload files for replies that landed before; a reply counts once its refs arrive (it may first
 * show while it is still being written).
 */
export class NewReplies {
  private primed = false;
  /** The newest message of the baseline: an older one is not new. */
  private since = '';
  private readonly handled = new Set<string>();

  /** The chat is (re)loading: what it holds once loaded is the next baseline. */
  reset(): void {
    this.primed = false;
    this.since = '';
    this.handled.clear();
  }

  /** The files the replies among `messages` not handled yet comment on. */
  filesCommentedOn(messages: readonly ReplyLike[]): string[] {
    if (!this.primed) {
      this.primed = true;
      for (const m of messages) {
        if ((m.sent_at ?? '') > this.since) this.since = m.sent_at ?? '';
        if (m.comment_refs?.length) this.handled.add(m.id);
      }
      return [];
    }
    const files: string[] = [];
    for (const m of messages) {
      if (m.origin !== 'Assistant' || !m.comment_refs?.length || this.handled.has(m.id)) continue;
      this.handled.add(m.id);
      if ((m.sent_at ?? '') < this.since) continue;
      for (const ref of m.comment_refs) files.push(ref.file_id);
    }
    return files;
  }
}

/**
 * The open chat, as comments see it (ADR 0x046): its agent, and how to send it a comment. The
 * chat page registers itself while it is shown; the file workspace sits outside it, in the layout.
 */
export interface CommentAgentHost {
  readonly chatId: Signal<string | null>;
  readonly agent: Signal<CommentPerson | null>;
  /**
   * Sends the comment to the agent as a message of chat `chatId` (the chat it was posted in, which
   * may no longer be the one shown); false when it was not sent.
   */
  sendComment(chatId: string, text: string, comment: CommentMessage, ref: CommentRef): Promise<boolean>;
}

/**
 * What a comments host does about the chat's agent (ADR 0x046): who else a comment can mention,
 * and what to do once a comment is posted (send it to the agent when it mentions it).
 */
export interface CommentAgentHooks {
  people(people: CommentPerson[]): CommentPerson[];
  /**
   * A comment was posted: one that mentions the agent waits for the save that stores it (see
   * mark/saved). `quote` is what the thread is on as the panel shows it (empty for the whole file).
   */
  posted(thread: CommentThread<unknown>, commentId: string, quote: string): void;
  /** Where a save takes the comments from: the mentions posted so far are in it. */
  mark(): number;
  /** The save that took the comments at `mark` landed: the agent is sent those mentions. */
  saved(mark: number): void;
  /** The comments not saved yet are gone (the file was reloaded): their mentions are not sent. */
  discard(): void;
}

/**
 * Comments that mention the agent, waiting for the save that stores them (ADR 0x046): the agent
 * is sent a comment only once it is in the file (or beside it), so it reads the thread it is asked
 * about, and its own change to the file does not race the user's save. A save that fails keeps
 * them for the next one; one that throws the comments away (a reload) drops them.
 */
export class MentionQueue {
  private sends: (() => void)[] = [];
  /** How many mentions have left the queue, so a mark taken before them still counts right. */
  private gone = 0;

  add(send: () => void): void {
    this.sends.push(send);
  }

  mark(): number {
    return this.gone + this.sends.length;
  }

  saved(mark: number): void {
    const n = Math.max(0, mark - this.gone);
    const due = this.sends.splice(0, n);
    this.gone += due.length;
    for (const send of due) send();
  }

  discard(): void {
    this.gone += this.sends.length;
    this.sends = [];
  }
}

/** A page's folder and the files it loaded (ADR 0x050 §5). */
export interface PageGrant {
  folder: string;
  files: string[];
}

/**
 * Comments that mention the agent (ADR 0x046). A comment on a file opened in a chat can mention
 * the chat's agent; posting it sends the agent a message whose text is the comment's, with what
 * the thread is on and the thread so far as context the chat does not show.
 */
@Injectable({ providedIn: 'root' })
export class CommentAgentService {
  private readonly workspace = inject(FileWorkspaceService);
  private readonly host = signal<CommentAgentHost | null>(null);

  /** The agent that can be mentioned on the file open now, or null outside a chat. */
  readonly agent = computed<CommentPerson | null>(() => {
    const host = this.host();
    const chatId = this.workspace.chatId();
    return host && chatId && host.chatId() === chatId ? host.agent() : null;
  });

  /** Counts the comments sent to the agent: each may have granted it the file it is on. */
  readonly sent = signal(0);

  /** The files the agent's last reply commented on, and a count that changes with every reply. */
  private readonly agentComments = signal<{ fileIds: ReadonlySet<string>; n: number }>({ fileIds: new Set(), n: 0 });

  /** The agent's reply commented on these files: an open one shows its comments again. */
  agentCommented(fileIds: readonly string[]): void {
    if (fileIds.length) this.agentComments.update(c => ({ fileIds: new Set(fileIds), n: c.n + 1 }));
  }

  /**
   * Calls reload whenever the agent comments on the file (call in an injection context). The
   * comments panel of a file open while the agent replies shows what it wrote once the reply lands.
   */
  watchAgentComments(file: () => { id: string } | null | undefined, reload: () => void): void {
    // `n` counts the replies that commented on any file, so the effect runs again for each one
    // (0 means none yet); `fileIds` is the files the latest of them touched.
    effect(() => {
      const { fileIds, n } = this.agentComments();
      const id = untracked(file)?.id;
      if (n && id && fileIds.has(id)) untracked(reload);
    });
  }

  /** Registers the chat shown now; the returned function unregisters it. */
  register(host: CommentAgentHost): () => void {
    this.host.set(host);
    return () => {
      if (this.host() === host) this.host.set(null);
    };
  }

  /**
   * The hooks for the comments of a file (read when a comment is posted). `page` is the page the
   * file's element threads are on, when it is shown as one (ADR 0x050 §5): its folder and the
   * files it loaded, which a mention on an element grants the agent.
   */
  hooks(file: () => { id: string; name: string }, page?: () => PageGrant | null): CommentAgentHooks {
    const queue = new MentionQueue();
    return {
      people: people => this.withAgent(people),
      posted: (thread, commentId, quote) => {
        // Who the agent is and which file, as they are now; sent once the save lands.
        const onPage = !!(thread as { element?: unknown }).element;
        const send = this.sender(file(), thread, commentId, quote, (onPage && page?.()) || undefined);
        if (send) queue.add(send);
      },
      mark: () => queue.mark(),
      saved: mark => queue.saved(mark),
      discard: () => queue.discard(),
    };
  }

  /** The people a comment can mention: those given, and the chat's agent after the first. */
  withAgent(people: CommentPerson[]): CommentPerson[] {
    const agent = this.agent();
    if (!agent || people.some(p => p.id === agent.id)) return people;
    return [...people.slice(0, 1), agent, ...people.slice(1)];
  }

  /**
   * Sends a posted comment to the agent when it mentions it, at once (hooks() waits for the save).
   * `quote` is what the thread is on as the panel shows it (empty for the whole file).
   */
  async posted(file: { id: string; name: string }, thread: CommentThread<unknown>, commentId: string, quote: string): Promise<boolean> {
    const send = this.sender(file, thread, commentId, quote);
    return send ? send() : false;
  }

  /** How to send a posted comment to the agent, or null when it does not mention the agent. */
  private sender(
    file: { id: string; name: string },
    thread: CommentThread<unknown>,
    commentId: string,
    quote: string,
    page?: PageGrant,
  ): (() => Promise<boolean>) | null {
    const agent = this.agent();
    const host = this.host();
    const at = thread.comments.findIndex(c => c.id === commentId);
    const comment = thread.comments[at];
    if (!agent || !host || !comment?.mentions?.some(m => m.id === agent.id)) return null;
    const message: CommentMessage = {
      file_id: file.id,
      thread_id: thread.id,
      comment_id: comment.id,
      quote,
      earlier: thread.comments.slice(0, at).map(c => ({ author_name: c.authorName, text: c.text })),
      ...(page ? { project_folder: page.folder, page_files: page.files } : {}),
    };
    const ref: CommentRef = { file_id: file.id, file_name: file.name, thread_id: thread.id, comment_id: comment.id, quote };
    // The chat it is posted in: the mention waits for a save, and the chat shown may change meanwhile.
    const chatId = host.chatId();
    if (!chatId) return null;
    return async () => {
      const sent = await host.sendComment(chatId, comment.text, message, ref);
      if (sent) this.sent.update(n => n + 1);
      return sent;
    };
  }
}
