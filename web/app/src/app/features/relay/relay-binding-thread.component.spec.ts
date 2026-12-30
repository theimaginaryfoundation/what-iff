import { provideZonelessChangeDetection } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { of, throwError } from 'rxjs';

import { ChatService } from '../../core/services/chat.service';
import { DiscordBinding } from '../discord/discord.service';
import { provideTestChatGroups } from '../../core/services/chat-groups.test-fixtures';
import { RelayBindingThreadComponent, RelayThreadMove } from './relay-binding-thread.component';

const binding: DiscordBinding = {
  id: 'b1',
  bot_id: 'bot',
  chat_id: 'chat-current',
  kind: 'channel',
  guild_id: 'g',
  channel_id: 'c',
  guild_name: 'Home',
  channel_name: 'general',
  inbound_enabled: true,
  allow_user_ids: [],
  deny_user_ids: [],
  answer_agents: false,
  answer_name: false,
  listen: false,
  listen_daily_checks: 20,
  allow_unrestricted: false,
  post_without_asking: false,
  chat_sandboxed: false,
  status: 'active',
  created_at: '',
  updated_at: '',
};

async function settle(fixture: ComponentFixture<unknown>): Promise<void> {
  for (let i = 0; i < 3; i++) await new Promise(r => setTimeout(r, 0));
  fixture.detectChanges();
}

describe('RelayBindingThreadComponent', () => {
  let fixture: ComponentFixture<RelayBindingThreadComponent<DiscordBinding>>;
  let save: ReturnType<typeof vi.fn>;
  let chatService: { listChatsPage: ReturnType<typeof vi.fn>; createChat: ReturnType<typeof vi.fn> };
  const q = (id: string) => fixture.nativeElement.querySelector(`[data-testid=${id}]`) as HTMLElement | null;

  beforeEach(async () => {
    save = vi.fn((_id: string, body: RelayThreadMove) => of({ ...binding, ...body, chat_sandboxed: true }));
    chatService = {
      listChatsPage: vi.fn(() =>
        of({
          results: [
            { id: 'chat-current', name: 'Current relay thread', context_scope: 'sandbox' },
            { id: 'chat-open', name: 'My main thread', context_scope: 'account' },
            { id: 'chat-safe', name: 'Spare sandbox', context_scope: 'sandbox' },
            { id: 'chat-shared', name: 'Session 2', context_scope: 'sandbox', group_id: 'g-shared' },
            { id: 'chat-filed', name: 'Filed sandbox', context_scope: 'sandbox', group_id: 'g-folder' },
          ],
          total_count: 3,
          page: 1,
        }),
      ),
      createChat: vi.fn(() => of({ id: 'chat-new', name: 'Discord · #general', context_scope: 'sandbox' })),
    };
    await TestBed.configureTestingModule({
      imports: [RelayBindingThreadComponent],
      providers: [provideZonelessChangeDetection(), provideTestChatGroups(), { provide: ChatService, useValue: chatService }],
    }).compileComponents();
    fixture = TestBed.createComponent(RelayBindingThreadComponent<DiscordBinding>);
    fixture.componentRef.setInput('bindingId', binding.id);
    fixture.componentRef.setInput('currentChatId', binding.chat_id);
    fixture.componentRef.setInput('personalityId', 'p1');
    fixture.componentRef.setInput('newThreadName', 'Discord · #general');
    fixture.componentRef.setInput('warning', 'Anyone can use what this thread reads.');
    fixture.componentRef.setInput('testIdPrefix', 'discord-binding');
    fixture.componentRef.setInput('save', save);
    fixture.detectChanges();
  });

  async function openForm(): Promise<void> {
    q('discord-binding-move')!.click();
    await settle(fixture);
  }

  it('offers the persona’s other threads, with a new sandboxed thread as the default', async () => {
    await openForm();
    expect(chatService.listChatsPage).toHaveBeenCalledWith(1, 50, { personality_id: 'p1' });
    const options = Array.from(q('discord-binding-move-select')!.querySelectorAll('option')).map(o => o.textContent?.trim());
    expect(options[0]).toBe('A new sandboxed thread (recommended)');
    expect(options).toContain('My main thread (not sandboxed)');
    expect(options).toContain('Spare sandbox (sandboxed)');
    expect(options).toContain('Session 2 (shared sandbox)');
    expect(options).toContain('Filed sandbox (sandboxed)');
    expect(options).not.toContain('Current relay thread (sandboxed)');
    expect(q('discord-binding-move-warning')).toBeNull();
  });

  it('moves to a new sandboxed thread named after the channel', async () => {
    await openForm();
    const emitted: DiscordBinding[] = [];
    fixture.componentInstance.moved.subscribe(b => emitted.push(b));

    q('discord-binding-move-confirm')!.click();
    await settle(fixture);

    expect(chatService.createChat).toHaveBeenCalledWith({ name: 'Discord · #general', personality_id: 'p1', context_scope: 'sandbox' });
    expect(save).toHaveBeenCalledWith('b1', { chat_id: 'chat-new' });
    expect(emitted.map(b => b.chat_id)).toEqual(['chat-new']);
    expect(q('discord-binding-move-form')).toBeNull();
  });

  it('requires the acknowledgement for a thread that is not sandboxed, and sends it', async () => {
    await openForm();
    fixture.componentInstance.pick('chat-open');
    fixture.detectChanges();

    expect(q('discord-binding-move-warning')).not.toBeNull();
    expect((q('discord-binding-move-confirm') as HTMLButtonElement).disabled).toBe(true);

    fixture.componentInstance.ack.set(true);
    fixture.detectChanges();
    expect((q('discord-binding-move-confirm') as HTMLButtonElement).disabled).toBe(false);
    q('discord-binding-move-confirm')!.click();
    await settle(fixture);

    expect(chatService.createChat).not.toHaveBeenCalled();
    expect(save).toHaveBeenCalledWith('b1', { chat_id: 'chat-open', allow_unrestricted: true });
  });

  it('requires the acknowledgement for a thread in a shared sandbox, and says what the channel gets', async () => {
    await openForm();
    fixture.componentInstance.pick('chat-shared');
    fixture.detectChanges();

    const warning = q('discord-binding-move-warning')!.textContent!;
    expect(warning).toContain('That thread is in the shared sandbox “Harbor”.');
    expect(warning).toContain('People in the channel could read notes from its other threads and leave notes those threads go by.');
    expect(warning).not.toContain('not sandboxed');
    expect(warning).not.toContain('Anyone can use what this thread reads.');
    expect((q('discord-binding-move-confirm') as HTMLButtonElement).disabled).toBe(true);

    q('discord-binding-move-ack')!.click();
    fixture.detectChanges();
    q('discord-binding-move-confirm')!.click();
    await settle(fixture);
    expect(save).toHaveBeenCalledWith('b1', { chat_id: 'chat-shared', allow_unrestricted: true });
  });

  it.each(['chat-safe', 'chat-filed'])('moves to a thread sandboxed on its own (%s) without an acknowledgement', async chatId => {
    await openForm();
    fixture.componentInstance.pick(chatId);
    fixture.detectChanges();

    expect(q('discord-binding-move-warning')).toBeNull();
    q('discord-binding-move-confirm')!.click();
    await settle(fixture);
    expect(save).toHaveBeenCalledWith('b1', { chat_id: chatId });
  });

  it('names its test ids after the relay it serves', async () => {
    fixture.componentRef.setInput('testIdPrefix', 'slack-binding');
    fixture.detectChanges();
    expect(q('slack-binding-move')).not.toBeNull();
    expect(q('discord-binding-move')).toBeNull();
  });

  it('shows why the move failed and keeps the form open', async () => {
    save.mockReturnValue(throwError(() => new Error('boom')));
    await openForm();
    q('discord-binding-move-confirm')!.click();
    await settle(fixture);
    expect(q('discord-binding-move-form')).not.toBeNull();
    expect(fixture.componentInstance.error()).toBeTruthy();
  });

  it('resets the acknowledgement when another thread is picked', async () => {
    await openForm();
    fixture.componentInstance.pick('chat-open');
    fixture.componentInstance.ack.set(true);
    fixture.componentInstance.pick('chat-safe');
    expect(fixture.componentInstance.ack()).toBe(false);
  });
});
