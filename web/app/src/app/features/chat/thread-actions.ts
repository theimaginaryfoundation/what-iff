import { InjectionToken } from '@angular/core';

import { ChatMessage } from '../../core/models/message.model';

/**
 * Carries out Fork and Re-run on a message. The web app cannot do either yet, so nothing provides
 * this outside the dev-only UI preview, and the menu items stay hidden.
 */
export interface ThreadActions {
  fork(message: ChatMessage): void;
  rerun(message: ChatMessage): void;
  /** The thread this one was forked from, shaped like `parent` in `GET /chat/{id}/lineage`. */
  lineage?(chatId: string): ThreadLineage;
}

export interface ThreadLineage {
  /** Null for a thread that is not a fork. A deleted parent is still a parent. */
  parent: { id: string; name: string; deleted: boolean } | null;
}

export const THREAD_ACTIONS = new InjectionToken<ThreadActions>('THREAD_ACTIONS');
