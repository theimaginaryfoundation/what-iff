import { HttpClient } from '@angular/common/http';
import { Provider } from '@angular/core';
import { of } from 'rxjs';

import { ChatGroup } from '../models/chat-group.model';

const GROUP: Omit<ChatGroup, 'id' | 'name' | 'context_scope'> = {
  thread_count: 1,
  archived_count: 0,
  hidden: false,
  created_at: '',
  updated_at: '',
};

/** The shared sandbox `g-shared` ("Harbor") and the folder `g-folder` ("Work"). */
export const TEST_CHAT_GROUPS: readonly ChatGroup[] = [
  { ...GROUP, id: 'g-shared', name: 'Harbor', context_scope: 'sandbox' },
  { ...GROUP, id: 'g-folder', name: 'Work', context_scope: 'account' },
];

/** The real ChatGroupService over {@link TEST_CHAT_GROUPS}, for specs whose other services are stubs: only it sends requests. */
export function provideTestChatGroups(): Provider {
  return { provide: HttpClient, useValue: { get: () => of({ results: TEST_CHAT_GROUPS }) } };
}
