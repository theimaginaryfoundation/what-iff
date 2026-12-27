import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { HttpErrorResponse } from '@angular/common/http';
import { Subject, of, throwError } from 'rxjs';

import { ChatService } from '../../core/services/chat.service';
import { ConfirmationService } from '../../core/services/confirmation.service';
import { PersonalityService } from '../../core/services/personality.service';
import { provideTestChatGroups } from '../../core/services/chat-groups.test-fixtures';
import { DiscordTabComponent } from './discord-tab.component';
import { DiscordBinding, DiscordBot, DiscordService } from './discord.service';

const bot: DiscordBot = {
  id: 'bot1',
  personality_id: 'p1',
  application_id: 'app',
  bot_user_id: '111',
  bot_username: 'Vix',
  message_content: false,
  status: 'active',
  created_at: '2026-10-01T00:00:00Z',
  updated_at: '',
  invite_url: 'https://discord.com/oauth2/authorize?client_id=app',
};
const binding: DiscordBinding = {
  id: 'b1',
  bot_id: 'bot1',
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

async function settle(): Promise<void> {
  for (let i = 0; i < 3; i++) await new Promise(r => setTimeout(r, 0));
}

describe('DiscordTabComponent', () => {
  let discord: Record<string, ReturnType<typeof vi.fn>>;

  async function create(bindings: DiscordBinding[] = [binding], bots: DiscordBot[] = [bot]) {
    discord = {
      listBots: vi.fn(() => of(bots)),
      listBindings: vi.fn(() => of(bindings)),
      addBot: vi.fn(() => of({ ...bot, id: 'bot2', personality_id: 'p2', bot_username: 'Echo' })),
      listGuilds: vi.fn(() => of([{ id: 'g', name: 'Home' }])),
      listChannels: vi.fn(() => of([{ id: 'c', name: 'general' }])),
      addBinding: vi.fn(() => of({ ...binding, id: 'b-new' })),
      updateBinding: vi.fn((_id: string, body: Partial<DiscordBinding>) => of({ ...bindings[0], ...body })),
      updateBot: vi.fn(() => of({ ...bot, last_error: null })),
    };
    TestBed.configureTestingModule({
      imports: [DiscordTabComponent],
      providers: [
        provideRouter([]),
        provideTestChatGroups(),
        { provide: DiscordService, useValue: discord },
        { provide: ConfirmationService, useValue: { confirm: vi.fn(async () => true) } },
        {
          provide: ChatService,
          useValue: {
            listChatsPage: vi.fn(() =>
              of({
                results: [
                  { id: 'chat-open', name: 'My main thread', context_scope: 'account' },
                  { id: 'chat-unset', name: 'Old thread' },
                  { id: 'chat-safe', name: 'Sandbox', context_scope: 'sandbox' },
                  { id: 'chat-shared', name: 'Session 2', context_scope: 'sandbox', group_id: 'g-shared' },
                ],
                total_count: 4,
                page: 1,
              }),
            ),
          },
        },
        {
          provide: PersonalityService,
          useValue: {
            listAllPersonalities: () =>
              of([
                { id: 'p1', name: 'Vix' },
                { id: 'p2', name: 'Echo' },
              ]),
          },
        },
      ],
    });
    const fixture = TestBed.createComponent(DiscordTabComponent);
    fixture.detectChanges();
    await settle();
    fixture.detectChanges();
    return fixture;
  }

  it('lists bots with their invite link and connected channels', async () => {
    const fixture = await create();
    const el = fixture.nativeElement as HTMLElement;
    expect(el.querySelectorAll('[data-testid=discord-bot]').length).toBe(1);
    expect(el.textContent).toContain('as Vix');
    el.querySelector<HTMLButtonElement>('[data-testid=discord-invite]')!.click();
    fixture.detectChanges();
    expect(document.body.querySelector('[data-testid=discord-invite-open]')?.getAttribute('href')).toMatch(
      /^https:\/\/discord\.com\/oauth2\/authorize/,
    );
    expect(el.querySelector('[data-testid=discord-binding]')?.textContent).toContain('#general · Home');
  });

  it('shows the linked DMs in their own section, not among the channels', async () => {
    const dm: DiscordBinding = { ...binding, id: 'b-dm', chat_id: 'chat-dm', kind: 'dm', guild_id: '', guild_name: '', channel_id: 'dm' };
    const fixture = await create([binding, dm]);
    const el = fixture.nativeElement as HTMLElement;
    expect(el.querySelectorAll('[data-testid=discord-binding]').length).toBe(1);
    expect(el.querySelector('[data-testid=discord-dm-linked]')).toBeTruthy();
  });

  it('shows a bot Discord refused the Message Content intent for, and checks it again', async () => {
    const reason = 'Discord refused the Message Content intent.';
    const fixture = await create([binding], [{ ...bot, status: 'intent_disabled', last_error: reason }]);
    const el = fixture.nativeElement as HTMLElement;
    expect(el.textContent).toContain('Message Content off');
    expect(el.textContent).toContain(reason);

    (el.querySelector('[data-testid=discord-bot-check-again]') as HTMLButtonElement).click();
    await settle();
    fixture.detectChanges();

    expect(discord['updateBot']).toHaveBeenCalledWith('bot1', { refresh: true });
    expect(el.textContent).toContain('Active');
    expect(el.querySelector('[data-testid=discord-bot-check-again]')).toBeNull();
  });

  it('offers Check again only for a refused intent', async () => {
    const fixture = await create();
    expect((fixture.nativeElement as HTMLElement).querySelector('[data-testid=discord-bot-check-again]')).toBeNull();
  });

  it('only offers personas that have no bot yet, and adds a bot', async () => {
    const fixture = await create();
    const c = fixture.componentInstance;
    expect(c.availablePersonas().map(p => p.id)).toEqual(['p2']);

    c.newPersonaId.set('p2');
    c.newToken.set('  tok  ');
    await c.addBot();

    expect(discord['addBot']).toHaveBeenCalledWith('p2', 'tok');
    expect(c.bots().length).toBe(2);
    expect(c.newToken()).toBe('');
  });

  it('lists the channels of the server picked last, whichever answers first', async () => {
    const c = (await create()).componentInstance;
    await c.openConnect(c.bots()[0]);
    const first = new Subject<{ id: string; name: string }[]>();
    discord['listChannels'].mockReturnValueOnce(first).mockReturnValueOnce(of([{ id: 'c-b', name: 'in-b' }]));
    const slow = c.pickGuild(c.bots()[0], 'a');
    await c.pickGuild(c.bots()[0], 'b');
    first.next([{ id: 'c-a', name: 'in-a' }]);
    await slow;
    expect(c.connectFor('bot1')).toMatchObject({ guildId: 'b', channels: [{ id: 'c-b', name: 'in-b' }] });
  });

  describe('threads that are not sandboxed', () => {
    type Fixture = Awaited<ReturnType<typeof create>>;
    async function openConnect(fixture: Fixture) {
      const c = fixture.componentInstance;
      await c.openConnect(c.bots()[0]);
      await c.pickGuild(c.bots()[0], 'g');
      c.pickChannel(c.bots()[0], 'c');
      await settle();
      fixture.detectChanges();
      return c;
    }
    const q = (fixture: Fixture, id: string) =>
      (fixture.nativeElement as HTMLElement).querySelector(`[data-testid=${id}]`) as HTMLElement | null;

    it('offers a new relay thread by default and needs no warning for it', async () => {
      const fixture = await create();
      const c = await openConnect(fixture);
      const form = c.connectFor('bot1')!;
      expect(form.chatId).toBe('');
      expect(q(fixture, 'discord-unrestricted-warning')).toBeNull();
      expect(c.canConnect(form)).toBe(true);
      await c.connect(c.bots()[0]);
      const sent = discord['addBinding'].mock.calls[0][0];
      expect(sent.chat_id).toBeUndefined();
      expect(sent.allow_unrestricted).toBeUndefined();
    });

    it('labels existing threads sandboxed or not', async () => {
      const fixture = await create();
      await openConnect(fixture);
      const options = Array.from(q(fixture, 'discord-thread-select')!.querySelectorAll('option')).map(o => o.textContent?.trim());
      expect(options).toContain('My main thread (not sandboxed)');
      expect(options).toContain('Old thread (not sandboxed)');
      expect(options).toContain('Sandbox (sandboxed)');
      expect(options).toContain('Session 2 (shared sandbox)');
    });

    it('warns about a thread that is not sandboxed and will not connect it until the box is ticked', async () => {
      const fixture = await create();
      const c = await openConnect(fixture);
      c.pickThread(c.bots()[0], 'chat-open');
      fixture.detectChanges();

      const warning = q(fixture, 'discord-unrestricted-warning');
      expect(warning).toBeTruthy();
      expect(warning!.textContent).toContain('Anyone allowed to tag the bot can use what this thread reads');
      expect(c.canConnect(c.connectFor('bot1')!)).toBe(false);
      expect((q(fixture, 'discord-connect') as HTMLButtonElement).disabled).toBe(true);

      c.patchForm('bot1', { ackUnrestricted: true });
      fixture.detectChanges();
      expect((q(fixture, 'discord-connect') as HTMLButtonElement).disabled).toBe(false);

      await c.connect(c.bots()[0]);
      expect(discord['addBinding']).toHaveBeenCalledWith(expect.objectContaining({ chat_id: 'chat-open', allow_unrestricted: true }));
    });

    it('treats a thread with no flag as not sandboxed, and a sandboxed one as needing no box', async () => {
      const fixture = await create();
      const c = await openConnect(fixture);
      c.pickThread(c.bots()[0], 'chat-unset');
      expect(c.canConnect(c.connectFor('bot1')!)).toBe(false);

      c.pickThread(c.bots()[0], 'chat-safe');
      fixture.detectChanges();
      expect(q(fixture, 'discord-unrestricted-warning')).toBeNull();
      expect(c.canConnect(c.connectFor('bot1')!)).toBe(true);
      await c.connect(c.bots()[0]);
      const sent = discord['addBinding'].mock.calls[0][0];
      expect(sent.chat_id).toBe('chat-safe');
      expect(sent.allow_unrestricted).toBeUndefined();
    });

    it('needs the box for a thread in a shared sandbox, and says what the channel gets there', async () => {
      const fixture = await create();
      const c = await openConnect(fixture);
      c.pickThread(c.bots()[0], 'chat-shared');
      fixture.detectChanges();
      const warning = q(fixture, 'discord-unrestricted-warning')!.textContent!;
      expect(warning).toContain('This thread is in the shared sandbox “Harbor”.');
      expect(warning).toContain('People in the channel could read notes from its other threads');
      expect(warning).not.toContain('memories');
      expect(c.canConnect(c.connectFor('bot1')!)).toBe(false);

      q(fixture, 'discord-ack-unrestricted')!.click();
      fixture.detectChanges();
      await c.connect(c.bots()[0]);
      expect(discord['addBinding']).toHaveBeenCalledWith(expect.objectContaining({ chat_id: 'chat-shared', allow_unrestricted: true }));
    });

    it('names the shared sandbox of a channel’s thread, and what is left to do about it', async () => {
      const fixture = await create([{ ...binding, chat_id: 'chat-shared', chat_sandboxed: false }]);
      expect(q(fixture, 'discord-binding-unsandboxed')).toBeNull();
      expect(q(fixture, 'discord-binding-shared-sandbox')!.textContent?.trim()).toBe('Shared sandbox: paused');
      const row = q(fixture, 'discord-binding')!.textContent!.replace(/\s+/g, ' ');
      expect(row).toContain('This thread is in the shared sandbox “Harbor”.');
      expect(row).toContain('Until this is ticked, tags here are not answered. Or move the channel to a new sandboxed thread.');
    });

    it('resets the acknowledgement when another thread is chosen', async () => {
      const fixture = await create();
      const c = await openConnect(fixture);
      c.pickThread(c.bots()[0], 'chat-open');
      c.patchForm('bot1', { ackUnrestricted: true });
      c.pickThread(c.bots()[0], 'chat-unset');
      expect(c.connectFor('bot1')!.ackUnrestricted).toBe(false);
    });

    it('shows each binding as sandboxed or not and lets the owner acknowledge one', async () => {
      const paused: DiscordBinding = {
        ...binding,
        chat_sandboxed: false,
        allow_unrestricted: false,
        post_without_asking: false,
        last_error: 'Paused: this thread is not sandboxed',
      };
      const fixture = await create([paused]);
      expect(q(fixture, 'discord-binding-unsandboxed')!.textContent).toContain('paused');
      expect(q(fixture, 'discord-binding-sandboxed')).toBeNull();

      const box = q(fixture, 'discord-binding-ack') as HTMLInputElement;
      expect(box.checked).toBe(false);
      box.checked = true;
      box.dispatchEvent(new Event('change'));
      await settle();
      expect(discord['updateBinding']).toHaveBeenCalledWith('b1', { allow_unrestricted: true });
    });

    it.each([
      ['discord-binding-ack', { chat_sandboxed: false, allow_unrestricted: false }, false],
      ['discord-binding-inbound', { inbound_enabled: true }, true],
      ['discord-binding-agents', { answer_agents: true }, true],
      ['discord-binding-post-without-asking', { post_without_asking: true }, true],
    ] as const)('puts %s back and says why when the save fails', async (testId, fields, saved) => {
      const fixture = await create([{ ...binding, ...fields }]);
      discord['updateBinding'].mockReturnValue(
        throwError(() => new HttpErrorResponse({ status: 500, error: { message: 'Relay is down' } })),
      );
      const box = q(fixture, testId) as HTMLInputElement;
      box.checked = !saved;
      box.dispatchEvent(new Event('change'));
      await settle();
      fixture.detectChanges();
      expect(box.checked).toBe(saved);
      expect(fixture.nativeElement.textContent).toContain('Relay is down');
    });

    it('marks a sandboxed binding and offers no acknowledgement for it', async () => {
      const fixture = await create([{ ...binding, chat_sandboxed: true }]);
      expect(q(fixture, 'discord-binding-sandboxed')).toBeTruthy();
      expect(q(fixture, 'discord-binding-ack')).toBeNull();
    });
  });

  it('offers answering to its name only for a bot with Message Content, off until turned on', async () => {
    const without = await create();
    expect((without.nativeElement as HTMLElement).querySelector('[data-testid=discord-binding-name]')).toBeNull();
    TestBed.resetTestingModule();

    const fixture = await create([binding], [{ ...bot, message_content: true }]);
    const box = (fixture.nativeElement as HTMLElement).querySelector('[data-testid=discord-binding-name]') as HTMLInputElement;
    expect(box.checked).toBe(false);
    box.checked = true;
    box.dispatchEvent(new Event('change'));
    await settle();
    expect(discord['updateBinding']).toHaveBeenCalledWith('b1', { answer_name: true });
  });

  it('offers listening only for a bot with Message Content, off until turned on', async () => {
    const without = await create();
    expect((without.nativeElement as HTMLElement).querySelector('[data-testid=discord-binding-listen]')).toBeNull();
    TestBed.resetTestingModule();

    const fixture = await create([binding], [{ ...bot, message_content: true }]);
    const el = fixture.nativeElement as HTMLElement;
    const box = el.querySelector('[data-testid=discord-binding-listen]') as HTMLInputElement;
    expect(box.checked).toBe(false);
    expect(el.querySelector('[data-testid=discord-binding-listen-checks]')).toBeNull();
    box.checked = true;
    box.dispatchEvent(new Event('change'));
    await settle();
    expect(discord['updateBinding']).toHaveBeenCalledWith('b1', { listen: true });
  });

  it('saves the daily listening decisions, and puts the saved number back when it cannot', async () => {
    const fixture = await create([{ ...binding, listen: true }], [{ ...bot, message_content: true }]);
    const el = fixture.nativeElement as HTMLElement;
    const checks = () => el.querySelector('[data-testid=discord-binding-listen-checks]') as HTMLInputElement;
    expect(checks().value).toBe('20');

    checks().value = '0';
    checks().dispatchEvent(new Event('change'));
    await settle();
    expect(checks().value).toBe('20');
    expect(discord['updateBinding']).not.toHaveBeenCalled();

    checks().value = '5';
    checks().dispatchEvent(new Event('change'));
    await settle();
    fixture.detectChanges();
    expect(discord['updateBinding']).toHaveBeenCalledWith('b1', { listen_daily_checks: 5 });
    expect(checks().value).toBe('5');

    discord['updateBinding'].mockReturnValueOnce(throwError(() => new HttpErrorResponse({ status: 500 })));
    checks().value = '7';
    checks().dispatchEvent(new Event('change'));
    await settle();
    expect(checks().value).toBe('5');
  });

  it('re-reads Message Content for a bot that does not have it yet', async () => {
    const fixture = await create([binding], [{ ...bot, message_content: false }]);
    const button = (fixture.nativeElement as HTMLElement).querySelector(
      '[data-testid=discord-bot-check-message-content]',
    ) as HTMLButtonElement;
    button.click();
    await settle();
    expect(discord['updateBot']).toHaveBeenCalledWith('bot1', { refresh: true });
  });

  it('answers other bots only once the owner turns it on', async () => {
    const fixture = await create();
    const box = (fixture.nativeElement as HTMLElement).querySelector('[data-testid=discord-binding-agents]') as HTMLInputElement;
    expect(box.checked).toBe(false);
    box.checked = true;
    box.dispatchEvent(new Event('change'));
    await settle();
    expect(discord['updateBinding']).toHaveBeenCalledWith('b1', { answer_agents: true });
  });

  it('lets agents post without asking only once the owner turns it on', async () => {
    const fixture = await create();
    const box = (fixture.nativeElement as HTMLElement).querySelector(
      '[data-testid=discord-binding-post-without-asking]',
    ) as HTMLInputElement;
    expect(box.checked).toBe(false);
    box.checked = true;
    box.dispatchEvent(new Event('change'));
    await settle();
    expect(discord['updateBinding']).toHaveBeenCalledWith('b1', { post_without_asking: true });
  });

  describe('empty allow list', () => {
    it('says anyone in the channel can talk to the persona, on the connect form and on the binding', async () => {
      const fixture = await create();
      const el = fixture.nativeElement as HTMLElement;
      expect(el.querySelector('[data-testid=discord-binding-open-to-anyone]')).toBeTruthy();
      const details = el.querySelector('[data-testid=discord-binding] details')!;
      expect(details.textContent).toContain('Anyone in this channel can talk to this persona.');

      const c = fixture.componentInstance;
      await c.openConnect(c.bots()[0]);
      fixture.detectChanges();
      const notes = Array.from(el.querySelectorAll('[data-testid=discord-empty-allow-note]')).map(n => n.textContent ?? '');
      expect(notes.some(t => t.includes('No allow list') && t.includes('Anyone in this channel can talk to this persona.'))).toBe(true);

      c.patchForm('bot1', { allowIds: ['123456789012345678'] });
      fixture.detectChanges();
      const after = Array.from(el.querySelectorAll('[data-testid=discord-empty-allow-note]')).map(n => n.textContent ?? '');
      expect(after.some(t => t.includes('No allow list'))).toBe(false);
    });

    it('drops the note once an allow list is set', async () => {
      const fixture = await create([{ ...binding, allow_user_ids: ['123'] }]);
      const el = fixture.nativeElement as HTMLElement;
      expect(el.querySelector('[data-testid=discord-binding-open-to-anyone]')).toBeNull();
      expect(el.querySelector('[data-testid=discord-binding] details')!.textContent).not.toContain('Allow list is empty');
    });
  });
});
