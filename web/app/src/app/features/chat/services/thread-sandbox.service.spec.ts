import { TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { of, throwError } from 'rxjs';

import { Chat } from '../../../core/models/chat.model';
import { AnnouncerService } from '../../../core/services/announcer.service';
import { ChatService } from '../../../core/services/chat.service';
import { ConfirmationService } from '../../../core/services/confirmation.service';
import { ThreadListService } from '../../../core/services/thread-list.service';
import { ContextPanelService } from './context-panel.service';
import { ThreadSandboxService } from './thread-sandbox.service';

function chat(partial: Partial<Chat> = {}): Chat {
  return { id: 'c1', user_id: 'u', name: 'Trip', created_at: '', updated_at: '', context_scope: 'sandbox', ...partial };
}

describe('ThreadSandboxService', () => {
  let service: ThreadSandboxService;
  const patchChat = vi.fn();
  const confirm = vi.fn();
  const publishThreadUpdate = vi.fn();
  const applyChatUpdate = vi.fn();
  const announce = vi.fn();

  beforeEach(() => {
    vi.clearAllMocks();
    TestBed.configureTestingModule({
      providers: [
        provideZonelessChangeDetection(),
        { provide: ChatService, useValue: { patchChat } },
        { provide: ConfirmationService, useValue: { confirm } },
        { provide: ContextPanelService, useValue: { publishThreadUpdate } },
        { provide: ThreadListService, useValue: { applyChatUpdate } },
        { provide: AnnouncerService, useValue: { announce } },
      ],
    });
    service = TestBed.inject(ThreadSandboxService);
  });

  it('does nothing for a missing or ordinary thread', async () => {
    expect(await service.leave(null)).toEqual({ status: 'cancelled' });
    expect(await service.leave(chat({ context_scope: 'account' }))).toEqual({ status: 'cancelled' });
    expect(confirm).not.toHaveBeenCalled();
  });

  it('saves nothing when the owner cancels', async () => {
    confirm.mockResolvedValue(false);

    expect(await service.leave(chat())).toEqual({ status: 'cancelled' });
    expect(patchChat).not.toHaveBeenCalled();
  });

  it('leaves the sandbox after confirmation and publishes the saved chat to the panel and the sidebar', async () => {
    confirm.mockResolvedValue(true);
    const saved = chat({ context_scope: 'account' });
    patchChat.mockReturnValue(of(saved));

    expect(await service.leave(chat())).toEqual({ status: 'left' });
    expect(patchChat).toHaveBeenCalledWith('c1', { context_scope: 'account' });
    expect(publishThreadUpdate).toHaveBeenCalledWith(saved);
    expect(applyChatUpdate).toHaveBeenCalledWith(saved);
    expect(announce).toHaveBeenCalled();
  });

  it('reports a failed save with a message and publishes nothing', async () => {
    confirm.mockResolvedValue(true);
    patchChat.mockReturnValue(throwError(() => new Error('boom')));

    const result = await service.leave(chat());

    expect(result.status).toBe('failed');
    expect(result.status === 'failed' && result.message).toBeTruthy();
    expect(publishThreadUpdate).not.toHaveBeenCalled();
    expect(applyChatUpdate).not.toHaveBeenCalled();
  });
});
