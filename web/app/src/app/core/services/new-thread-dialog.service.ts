import { Injectable, signal } from '@angular/core';

import { ChatGroup } from '../models/chat-group.model';

/**
 * Opens the "Start a New Thread" dialog, which the app layout hosts, from any screen: a folder or a
 * shared sandbox opens it with itself already chosen.
 */
@Injectable({ providedIn: 'root' })
export class NewThreadDialogService {
  readonly open = signal(false);
  /** The folder or shared sandbox the dialog starts with; null for none. */
  readonly group = signal<ChatGroup | null>(null);

  show(group: ChatGroup | null = null): void {
    this.group.set(group);
    this.open.set(true);
  }

  hide(): void {
    this.open.set(false);
  }
}
