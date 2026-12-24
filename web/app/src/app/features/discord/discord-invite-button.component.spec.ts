import { provideZonelessChangeDetection } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';

import { DiscordInviteButtonComponent } from './discord-invite-button.component';
import { replaceForTest } from '../../core/utils/replace-property.test-fixtures';

const url = 'https://discord.com/oauth2/authorize?client_id=app&scope=bot&permissions=274878024768';

describe('DiscordInviteButtonComponent', () => {
  let fixture: ComponentFixture<DiscordInviteButtonComponent>;
  const find = <T extends HTMLElement>(id: string) => document.body.querySelector(`[data-testid=${id}]`) as T | null;

  beforeEach(() => {
    TestBed.configureTestingModule({ imports: [DiscordInviteButtonComponent], providers: [provideZonelessChangeDetection()] });
    fixture = TestBed.createComponent(DiscordInviteButtonComponent);
    fixture.componentRef.setInput('botId', 'bot');
    fixture.componentRef.setInput('botName', 'Vix');
    fixture.componentRef.setInput('inviteUrl', url);
    fixture.detectChanges();
    expect(find('discord-invite-dialog')).toBeNull();
    find('discord-invite')!.click();
    fixture.detectChanges();
  });

  afterEach(() => vi.restoreAllMocks());

  it('asks before leaving for Discord, and opens the full link', () => {
    expect(document.body.querySelector('[role=dialog]')?.textContent).toContain('Invite Vix to a server');
    expect(find<HTMLAnchorElement>('discord-invite-open')!.getAttribute('href')).toBe(url);
  });

  it('copies the full link, or says when it could not', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    replaceForTest(navigator, 'clipboard', { value: { writeText } });
    await fixture.componentInstance.copy();
    fixture.detectChanges();
    expect(writeText).toHaveBeenCalledWith(url);
    expect(find('discord-invite-dialog')!.textContent).toContain('Link copied.');

    writeText.mockRejectedValue(new Error('blocked'));
    replaceForTest(document, 'execCommand', { value: vi.fn(() => false) });
    await fixture.componentInstance.copy();
    expect(fixture.componentInstance.copyNote()).toContain('Could not copy');
  });
});
