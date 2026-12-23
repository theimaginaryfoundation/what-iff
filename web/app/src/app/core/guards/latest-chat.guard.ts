import { inject } from '@angular/core';
import { CanActivateFn, Router } from '@angular/router';
import { catchError, map, of } from 'rxjs';

import { ChatService } from '../services/chat.service';

/**
 * `/chat/latest`: a bookmarkable address for the thread with the newest message (#626). It never
 * renders; each visit goes on to that thread's own address, keeping the query. Archived
 * threads and ones with no messages yet don't count; sandboxed ones do. `GET /chat`
 * always lists the newest message first and takes no sort, so one result is enough. With no threads, or if they can't be read, it goes to `/chat`.
 */
export const latestChatGuard: CanActivateFn = route => {
  const router = inject(Router);
  return inject(ChatService)
    .listChatsPage(1, 1, { archived: false, has_messages: true })
    .pipe(
      map(page => page.results?.[0]),
      catchError(() => of(undefined)),
      map(chat => router.createUrlTree(chat ? ['/chat', chat.id] : ['/chat'], { queryParams: route.queryParams })),
    );
};
