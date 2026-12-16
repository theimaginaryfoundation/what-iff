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
  allow_unrestricted: false,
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
  let discord: { startDmLink: ReturnType<typeof vi.fn>; removeBinding: ReturnType<typeof vi.fn> };
  const q = (id: string) => fixture.nativeElement.querySelector(`[data-testid=${id}]`) as HTMLElement | null;

  async function create(binding: DiscordBinding | null) {
    discord = {
      startDmLink: vi.fn(() => of({ code: 'Code123', expires_at: '2026-12-16T12:10:00Z' })),
      removeBinding: vi.fn(() => of(undefined)),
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
    fixture.componentRef.setInput('bot', bot);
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

  it('labels the DMs as direct messages', () => {
    expect(bindingLabel(dm)).toBe('Direct messages');
  });
});
