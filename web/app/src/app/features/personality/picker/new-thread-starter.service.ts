import { HttpErrorResponse } from '@angular/common/http';
import { Injectable, inject } from '@angular/core';
import { Router } from '@angular/router';
import { firstValueFrom } from 'rxjs';

import { ChatGroup, chatGroupNoun, isSharedSandbox } from '../../../core/models/chat-group.model';
import { DEFAULT_THREAD_NAME } from '../../../core/models/chat.model';
import { Personality } from '../../../core/models/personality.model';
import { AnnouncerService } from '../../../core/services/announcer.service';
import { ChatGroupService } from '../../../core/services/chat-group.service';
import { ChatService } from '../../../core/services/chat.service';
import { ConfirmationService } from '../../../core/services/confirmation.service';
import { PersonalityService } from '../../../core/services/personality.service';
import { ThreadListService } from '../../../core/services/thread-list.service';
import { apiErrorMessage } from '../../../core/utils/api-error.helpers';
import { startChatFailureAlert } from '../helpers/start-chat-failure.helpers';
import { NewThreadFolder } from './new-thread-folder.helpers';

/** What the new-thread form was filled in with. */
export interface NewThreadForm {
  personality: Personality;
  /** Blank keeps the default name. */
  title: string;
  /** Sandboxed on its own; a thread in a shared sandbox is sandboxed whatever this says. */
  sandboxed: boolean;
  folder: NewThreadFolder;
}

/** Starts the thread the new-thread form asks for, in a folder made for it when it asks for that, and opens it. */
@Injectable({ providedIn: 'root' })
export class NewThreadStarterService {
  private readonly chats = inject(ChatService);
  private readonly groups = inject(ChatGroupService);
  private readonly threads = inject(ThreadListService);
  private readonly personalities = inject(PersonalityService);
  private readonly router = inject(Router);
  private readonly announcer = inject(AnnouncerService);
  private readonly confirmation = inject(ConfirmationService);

  /** @returns whether the thread was started; when it was not, an alert has said why. */
  async start(form: NewThreadForm): Promise<boolean> {
    let folder: ChatGroup | null;
    try {
      folder = await this.folderFor(form.folder);
    } catch (error) {
      console.error('Failed to create the folder for a new thread', error);
      const noun = form.folder.kind === 'new' && form.folder.scope === 'sandbox' ? 'shared sandbox' : 'folder';
      await this.confirmation.alert({
        title: `Could not create the ${noun}`,
        message: `${apiErrorMessage(error, 'Something went wrong.')}\n\nThe thread was not started either.`,
        type: 'danger',
      });
      return false;
    }

    const alone = form.sandboxed && !isSharedSandbox(folder);
    try {
      const chat = await firstValueFrom(
        this.chats.createChat({
          name: form.title.trim() || DEFAULT_THREAD_NAME,
          personality_id: form.personality.id,
          ...(folder ? { group_id: folder.id } : {}),
          ...(alone ? { context_scope: 'sandbox' as const } : {}),
        }),
      );
      this.threads.addThread(chat);
      this.chats.setLastChatId(chat.id);
      await this.router.navigate(['/chat', chat.id]);
      const created = alone || isSharedSandbox(folder) ? 'Sandboxed thread created' : 'Thread created';
      this.announcer.announce(folder ? `${created} in ${folder.name}` : created);
      return true;
    } catch (error) {
      // Never fail silently (#318): a stale picker entry for a deleted personality used to look like
      // a dead click. Refresh what may be out of date and say what happened.
      console.error('Failed to start chat with personality', error);
      const gone = await this.goneFolder(folder, error);
      if (!gone) this.personalities.invalidate();
      const made = form.folder.kind === 'new' ? folder : null;
      const alert = gone ? folderGoneAlert(gone) : failureAlert(form.personality, made, error);
      await this.confirmation.alert({ ...alert, type: 'danger' });
      return false;
    }
  }

  private async folderFor(folder: NewThreadFolder): Promise<ChatGroup | null> {
    if (folder.kind === 'new') return await this.groups.create(folder.name, folder.scope);
    return folder.kind === 'existing' ? folder.group : null;
  }

  /**
   * The folder, when the thread failed because it was deleted. A missing personality or model is
   * answered with the same status, so the list of folders has to say which it was.
   */
  private async goneFolder(folder: ChatGroup | null, error: unknown): Promise<ChatGroup | null> {
    const response = error instanceof Error ? error.cause : null;
    if (!folder || !(response instanceof HttpErrorResponse) || response.status !== 404) return null;
    await this.groups.load();
    return this.groups.get(folder.id) ? null : folder;
  }
}

/** `made` is the folder that was made for the thread, so that the person doesn't make it again. */
function failureAlert(personality: Personality, made: ChatGroup | null, error: unknown): { title: string; message: string } {
  const alert = startChatFailureAlert(personality.name, error);
  if (!made) return alert;
  return {
    ...alert,
    message: `${alert.message}\n\nThe ${chatGroupNoun(made)} “${made.name}” was created. It is under Folder when you try again.`,
  };
}

function folderGoneAlert(folder: ChatGroup): { title: string; message: string } {
  const noun = chatGroupNoun(folder);
  return {
    title: `The ${noun} no longer exists`,
    message: `“${folder.name}” was deleted, so the thread was not started. Choose another ${noun}, or none, and try again.`,
  };
}
