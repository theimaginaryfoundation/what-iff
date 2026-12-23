import { inject } from '@angular/core';
import { CanActivateFn, Router } from '@angular/router';
import { catchError, map, of } from 'rxjs';

import { isSandboxed } from '../models/chat.model';
import { ChatService } from '../services/chat.service';

/** How many recent threads to look through for one that isn't sandboxed. */
const LOOK_BACK = 20;

/**
 * `/chat/latest`: a bookmarkable address for the thread with the newest message (#626). It never
 * renders; each visit goes on to that thread's own address, keeping the query. Archived threads
 * don't count, and a sandboxed one only when there is nothing else, since a busy relay channel would
 * otherwise always be the newest. With no threads, or if they can't be read, it goes to `/chat`.
 */
export const latestChatGuard: CanActivateFn = route => {
  const router = inject(Router);
  return inject(ChatService)
    .listChatsPage(1, LOOK_BACK, { archived: false })
    .pipe(
      map(page => {
        const chats = page.results ?? [];
        return chats.find(chat => !isSandboxed(chat)) ?? chats[0];
      }),
      catchError(() => of(undefined)),
      map(chat => router.createUrlTree(chat ? ['/chat', chat.id] : ['/chat'], { queryParams: route.queryParams })),
    );
};
