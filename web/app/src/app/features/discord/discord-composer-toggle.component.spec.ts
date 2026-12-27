import { signal } from '@angular/core';
import { provideRouter } from '@angular/router';
import { TestBed } from '@angular/core/testing';
import { of, throwError } from 'rxjs';

import { ContextPanelService } from '../chat/services/context-panel.service';
import { provideTestChatGroups } from '../../core/services/chat-groups.test-fixtures';
import { DiscordComposerToggleComponent } from './discord-composer-toggle.component';
import { DiscordBinding, DiscordChatState, DiscordService } from './discord.service';

const binding: DiscordBinding = {
  id: 'b1',
  bot_id: 'bot',
  chat_id: 'chat-1',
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
  status: 'active',
  created_at: '',
  updated_at: '',
};

/** The toggle loads with plain promises, which zoneless whenStable does not track. */
async function settle(): Promise<void> {
  for (let i = 0; i < 3; i++) await new Promise(r => setTimeout(r, 0));
}

describe('DiscordComposerToggleComponent', () => {
  const activeChatId = signal<string | null>('chat-1');
  const latestBreakdown = signal<unknown>(null);
  const activeChat = signal<{ id: string; context_scope?: 'account' | 'sandbox'; group_id?: string } | null>({
    id: 'chat-1',
    context_scope: 'sandbox',
  });
  let state: DiscordChatState;
  let setPostNextReply: ReturnType<typeof vi.fn>;

  async function create(enabled = true) {
    setPostNextReply = vi.fn(() => of(undefined));
    TestBed.configureTestingModule({
      imports: [DiscordComposerToggleComponent],
      providers: [
        provideRouter([]),
        provideTestChatGroups(),
        { provide: ContextPanelService, useValue: { activeChatId, latestBreakdown, activeChat } },
        { provide: DiscordService, useValue: { available: () => of(enabled), chatState: () => of(state), setPostNextReply } },
      ],
    });
    const fixture = TestBed.createComponent(DiscordComposerToggleComponent);
    fixture.detectChanges();
    await settle();
    fixture.detectChanges();
    return fixture;
  }

  beforeEach(() => {
    state = { bindings: [binding], pending_binding_ids: [], links: [] };
    activeChat.set({ id: 'chat-1', context_scope: 'sandbox' });
  });

  it('shows a toggle per connected channel and arms the next reply', async () => {
    const fixture = await create();
    const box = fixture.nativeElement.querySelector('input[type=checkbox]') as HTMLInputElement;
    expect(fixture.nativeElement.textContent).toContain('Post the next reply to #general · Home');
    expect(box.checked).toBe(false);

    box.checked = true;
    box.dispatchEvent(new Event('change'));
    await settle();

    expect(setPostNextReply).toHaveBeenCalledWith('chat-1', 'b1', true);
    fixture.detectChanges();
    expect((fixture.nativeElement.querySelector('input[type=checkbox]') as HTMLInputElement).checked).toBe(true);
  });

  it('says tags are paused, with a way to Integrations, once the thread leaves the sandbox unacknowledged', async () => {
    activeChat.set({ id: 'chat-1', context_scope: 'account' });
    const fixture = await create();
    const note = fixture.nativeElement.querySelector('[data-testid=discord-paused-note]') as HTMLElement;
    expect(note.textContent).toContain('no longer sandboxed');
    expect(note.textContent).toContain('#general · Home');
    expect(note.querySelector('a')?.getAttribute('href')).toContain('/integrations');

    activeChat.set({ id: 'chat-1', context_scope: 'sandbox' });
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('[data-testid=discord-paused-note]')).toBeNull();
  });

  it('says tags are paused in a shared sandbox too, by its name, but not for a sandboxed thread in a folder', async () => {
    activeChat.set({ id: 'chat-1', context_scope: 'sandbox', group_id: 'g-shared' });
    const fixture = await create();
    const note = () => fixture.nativeElement.querySelector('[data-testid=discord-paused-note]') as HTMLElement | null;
    expect(note()!.textContent!.replace(/\s+/g, ' ')).toContain(
      'This thread is in the shared sandbox “Harbor”, so Discord tags in #general · Home are paused until you acknowledge it',
    );

    activeChat.set({ id: 'chat-1', context_scope: 'sandbox', group_id: 'g-folder' });
    fixture.detectChanges();
    expect(note()).toBeNull();
  });

  it.each([
    { id: 'chat-1', context_scope: 'account' as const },
    { id: 'chat-1', context_scope: 'sandbox' as const, group_id: 'g-shared' },
  ])('says nothing once the binding is acknowledged ($context_scope)', async chat => {
    activeChat.set(chat);
    state = { bindings: [{ ...binding, allow_unrestricted: true }], pending_binding_ids: [], links: [] };
    const fixture = await create();
    expect(fixture.nativeElement.querySelector('[data-testid=discord-paused-note]')).toBeNull();
  });

  it('reflects a pending post from the server', async () => {
    state.pending_binding_ids = ['b1'];
    const fixture = await create();
    expect((fixture.nativeElement.querySelector('input') as HTMLInputElement).checked).toBe(true);
  });

  it('folds many channels behind one line that names every destination', async () => {
    const names = ['general', 'ask', 'bugs', 'art'];
    state.bindings = names.map((channel_name, i) => ({ ...binding, id: `b${i}`, channel_name }));
    const fixture = await create();
    const summary = fixture.nativeElement.querySelector('[data-testid=discord-composer-toggle-summary]') as HTMLButtonElement;
    expect(summary.textContent).toContain('4 channels');
    expect(fixture.nativeElement.querySelector('input')).toBeNull();

    summary.click();
    fixture.detectChanges();
    expect(summary.getAttribute('aria-expanded')).toBe('true');
    const boxes = fixture.nativeElement.querySelectorAll('input[type=checkbox]') as NodeListOf<HTMLInputElement>;
    expect(boxes.length).toBe(4);
    for (const i of [1, 3]) {
      boxes[i].checked = true;
      boxes[i].dispatchEvent(new Event('change'));
      await settle();
    }

    summary.click();
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('input')).toBeNull();
    expect(summary.textContent).toContain('Next reply posts to');
    expect(summary.textContent).toContain('#ask · Home');
    expect(summary.textContent).toContain('#art · Home');
    expect(summary.textContent).not.toContain('#bugs');
  });

  it('puts the box back and says so when the server does not save it', async () => {
    state.pending_binding_ids = ['b1'];
    const fixture = await create();
    setPostNextReply.mockReturnValueOnce(throwError(() => new Error('offline')));
    const box = fixture.nativeElement.querySelector('input[type=checkbox]') as HTMLInputElement;

    box.checked = false;
    box.dispatchEvent(new Event('change'));
    await settle();
    fixture.detectChanges();

    expect(setPostNextReply).toHaveBeenCalledWith('chat-1', 'b1', false);
    // Still armed on the server, so the box shows it, and the owner is told the untick failed.
    expect(box.checked).toBe(true);
    expect(fixture.nativeElement.querySelector('.toggle__option--on')).toBeTruthy();
    expect(fixture.nativeElement.querySelector('[data-testid=discord-composer-toggle-error]')?.textContent).toContain('offline');

    box.checked = false;
    box.dispatchEvent(new Event('change'));
    await settle();
    fixture.detectChanges();
    expect(box.checked).toBe(false);
    expect(fixture.nativeElement.querySelector('[data-testid=discord-composer-toggle-error]')).toBeNull();
  });

  it('renders nothing outside a relay thread or when the server does not run the relay', async () => {
    state.bindings = [];
    let fixture = await create();
    expect(fixture.nativeElement.querySelector('[data-testid=discord-composer-toggle]')).toBeNull();

    TestBed.resetTestingModule();
    state.bindings = [binding];
    fixture = await create(false);
    expect(fixture.nativeElement.querySelector('[data-testid=discord-composer-toggle]')).toBeNull();
  });
});
