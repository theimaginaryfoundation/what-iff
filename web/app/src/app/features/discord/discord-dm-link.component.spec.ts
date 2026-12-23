import { provideZonelessChangeDetection } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { of } from 'rxjs';

import { ConfirmationService } from '../../core/services/confirmation.service';
import { DiscordDmLinkComponent } from './discord-dm-link.component';
import { DiscordBinding, DiscordBot, DiscordService, bindingLabel } from './discord.service';

const bot: DiscordBot = {
  id: 'bot1',
  personality_id: 'p1',
  application_id: 'app',
  bot_user_id: '111',
  bot_username: 'Vix',
  message_content: false,
  status: 'active',
  created_at: '',
  updated_at: '',
  invite_url: '',
};
const dm: DiscordBinding = {
  id: 'b-dm',
  bot_id: 'bot1',
  chat_id: 'chat-dm',
  kind: 'dm',
  guild_id: '',
  channel_id: 'dm',
  guild_name: '',
  channel_name: '',
  inbound_enabled: true,
  allow_user_ids: ['42'],
  deny_user_ids: [],
  answer_agents: false,
  answer_name: false,
  listen: false,
  listen_daily_checks: 100,
  allow_unrestricted: false,
  post_without_asking: false,
  status: 'active',
  created_at: '',
  updated_at: '',
};

async function settle(fixture: ComponentFixture<unknown>): Promise<void> {
  for (let i = 0; i < 3; i++) await new Promise(r => setTimeout(r, 0));
  fixture.detectChanges();
}

describe('DiscordDmLinkComponent', () => {
  let fixture: ComponentFixture<DiscordDmLinkComponent>;
  let discord: {
    startDmLink: ReturnType<typeof vi.fn>;
    removeBinding: ReturnType<typeof vi.fn>;
    updateBinding: ReturnType<typeof vi.fn>;
  };
  const q = (id: string) => fixture.nativeElement.querySelector(`[data-testid=${id}]`) as HTMLElement | null;

  async function create(binding: DiscordBinding | null, forBot: DiscordBot = bot, updated: DiscordBinding | null = binding) {
    discord = {
      startDmLink: vi.fn(() => of({ code: 'Code123', expires_at: '2026-12-16T12:10:00Z' })),
      removeBinding: vi.fn(() => of(undefined)),
      updateBinding: vi.fn(() => of(updated)),
    };
    await TestBed.configureTestingModule({
      imports: [DiscordDmLinkComponent],
      providers: [
        provideZonelessChangeDetection(),
        provideRouter([]),
        { provide: DiscordService, useValue: discord },
        { provide: ConfirmationService, useValue: { confirm: vi.fn(async () => true) } },
      ],
    }).compileComponents();
    fixture = TestBed.createComponent(DiscordDmLinkComponent);
    fixture.componentRef.setInput('bot', forBot);
    fixture.componentRef.setInput('binding', binding);
    await settle(fixture);
  }

  it('starts a link and shows the code to send', async () => {
    await create(null);
    const sent = vi.fn();
    fixture.componentInstance.sent.subscribe(sent);

    await fixture.componentInstance.start();
    await settle(fixture);

    expect(discord.startDmLink).toHaveBeenCalledWith('bot1');
    expect(q('discord-dm-code')?.textContent).toBe('Code123');
    q('discord-dm-sent')?.querySelector('button')?.click();
    expect(sent).toHaveBeenCalled();
  });

  it('shows linked DMs and unlinks them by removing the dm binding', async () => {
    await create(dm);
    const unlinked = vi.fn();
    fixture.componentInstance.unlinked.subscribe(unlinked);
    expect(q('discord-dm-linked')).toBeTruthy();
    expect(q('discord-dm-start')).toBeNull();

    await fixture.componentInstance.unlink(dm);

    expect(discord.removeBinding).toHaveBeenCalledWith('b-dm');
    expect(unlinked).toHaveBeenCalledWith('b-dm');
  });

  it('shows which Discord account is linked', async () => {
    await create(dm);
    expect(q('discord-dm-account')?.textContent).toContain('42');
  });

  it('shows a broken link and tries it again', async () => {
    const broken: DiscordBinding = { ...dm, status: 'broken', last_error: 'The relay thread was deleted.' };
    await create(broken, bot, { ...dm, status: 'active' });
    const changed = vi.fn();
    fixture.componentInstance.changed.subscribe(changed);
    expect(q('discord-dm-broken')?.textContent).toContain('The relay thread was deleted.');
    expect(q('discord-dm-linked')).toBeNull();

    await fixture.componentInstance.tryAgain(broken);

    expect(discord.updateBinding).toHaveBeenCalledWith('b-dm', { reactivate: true });
    expect(changed).toHaveBeenCalledWith(expect.objectContaining({ status: 'active' }));
  });

  it('shows DMs in a thread that is not sandboxed as linked, with nothing to acknowledge', async () => {
    await create({ ...dm, chat_sandboxed: false });
    expect(q('discord-dm-linked')).toBeTruthy();
    expect(fixture.nativeElement.querySelector('input[type=checkbox]')).toBeNull();
  });

  it('offers no link while the bot cannot connect', async () => {
    await create(null, { ...bot, status: 'disabled' });
    expect(q('discord-dm-unavailable')).toBeTruthy();
    expect(q('discord-dm-start')).toBeNull();
  });

  it('says a code is waiting after a reload, and offers a new one', async () => {
    await create(null, { ...bot, dm_link_expires_at: new Date(Date.now() + 5 * 60_000).toISOString() });
    expect(q('discord-dm-pending')).toBeTruthy();
    expect(q('discord-dm-start')?.textContent).toContain('New code');
  });

  it('labels the DMs as direct messages', () => {
    expect(bindingLabel(dm)).toBe('Direct messages');
  });
});
