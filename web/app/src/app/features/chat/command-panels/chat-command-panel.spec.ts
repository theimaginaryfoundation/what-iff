import { ChangeDetectionStrategy, Component, inject, provideZonelessChangeDetection, signal } from '@angular/core';
import { provideHttpClient, withXhr } from '@angular/common/http';
import { TestBed } from '@angular/core/testing';
import { of } from 'rxjs';

import { ImageGalleryService } from '../../../core/services/image-gallery.service';
import { MoodService } from '../../../core/services/mood.service';
import { RitualService } from '../../../core/services/ritual.service';
import { SpeechService } from '../../../core/services/speech.service';
import { ChatComposerComponent } from '../components/chat-composer/chat-composer.component';
import { ChatCommandPanelHostComponent } from './chat-command-panel-host.component';
import {
  CHAT_COMMAND_PANEL_CONTEXT,
  CHAT_PANEL_COMMAND_LIST,
  ChatCommandPanelService,
  ChatPanelCommand,
  isChatPanelCommand,
} from './chat-command-panel';

@Component({
  selector: 'app-test-panel',
  standalone: true,
  template: `<p class="test-panel">chat={{ ctx.chatId() }} persona={{ ctx.personalityId() }} args={{ ctx.args.join(',') }}</p>
    <button type="button" class="test-panel__done" (click)="ctx.close()">Done</button>`,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
class TestPanelComponent {
  readonly ctx = inject(CHAT_COMMAND_PANEL_CONTEXT);
}

const STATS: ChatPanelCommand = {
  id: 'stats',
  label: 'Stats',
  description: 'Show stats',
  keywords: ['numbers'],
  panel: TestPanelComponent,
};

describe('ChatCommandPanelService', () => {
  it('opens one panel at a time, with a fresh revision each time, and closes', () => {
    const service = new ChatCommandPanelService();
    expect(service.active()).toBeNull();

    service.open(STATS, ['7d']);
    const first = service.active();
    expect(first?.command.id).toBe('stats');
    expect(first?.args).toEqual(['7d']);

    service.open(STATS);
    expect(service.active()?.revision).toBeGreaterThan(first!.revision);
    expect(service.active()?.args).toEqual([]);

    expect(service.openById('missing', [STATS])).toBe(false);
    expect(service.openById('stats', [STATS], ['today'])).toBe(true);
    expect(service.active()?.args).toEqual(['today']);

    service.close();
    expect(service.active()).toBeNull();
  });

  it('tells panel commands from plain slash commands', () => {
    expect(isChatPanelCommand(STATS)).toBe(true);
    expect(isChatPanelCommand({ id: 'emoji', label: 'Emoji' })).toBe(false);
  });
});

describe('ChatCommandPanelHostComponent', () => {
  beforeEach(() => {
    TestBed.configureTestingModule({ providers: [provideZonelessChangeDetection()] });
  });

  it('renders the open panel with its context and closes from inside or on a thread switch', async () => {
    const fixture = TestBed.createComponent(ChatCommandPanelHostComponent);
    const service = TestBed.inject(ChatCommandPanelService);
    fixture.componentRef.setInput('chatId', 'chat-1');
    fixture.componentRef.setInput('personalityId', 'p-1');
    await fixture.whenStable();
    const host = fixture.nativeElement as HTMLElement;
    expect(host.querySelector('[data-testid="chat-command-panel"]')).toBeNull();

    service.open(STATS, ['7d']);
    await fixture.whenStable();
    expect(host.querySelector('.command-panel__title')?.textContent).toContain('/stats');
    expect(host.querySelector('.test-panel')?.textContent).toContain('chat=chat-1 persona=p-1 args=7d');

    (host.querySelector('.test-panel__done') as HTMLButtonElement).click();
    await fixture.whenStable();
    expect(service.active()).toBeNull();
    expect(host.querySelector('[data-testid="chat-command-panel"]')).toBeNull();

    service.open(STATS);
    await fixture.whenStable();
    (host.querySelector('.command-panel__close') as HTMLButtonElement).click();
    expect(service.active()).toBeNull();

    service.open(STATS);
    await fixture.whenStable();
    fixture.componentRef.setInput('chatId', 'chat-2');
    await fixture.whenStable();
    expect(service.active()).toBeNull();

    // Leaving the chat page closes it too: the root service must not carry it to the next thread.
    service.open(STATS);
    await fixture.whenStable();
    fixture.destroy();
    expect(service.active()).toBeNull();
  });
});

describe('ChatComposerComponent panel commands', () => {
  async function setup() {
    await TestBed.configureTestingModule({
      imports: [ChatComposerComponent],
      providers: [
        provideZonelessChangeDetection(),
        provideHttpClient(withXhr()),
        { provide: CHAT_PANEL_COMMAND_LIST, useValue: [STATS] },
        { provide: RitualService, useValue: { getAvailableRituals: () => of({ results: [], total_count: 0, page: 1 }) } },
        {
          provide: ImageGalleryService,
          useValue: { listImages: () => of({ results: [], total_count: 0, page: 1, page_size: 30 }), getImageUrl: () => '' },
        },
        { provide: MoodService, useValue: { listMoods: () => of({ results: [], total_count: 0, page: 1 }) } },
        { provide: SpeechService, useValue: { dictation: signal(null), loadDictation: () => Promise.resolve({ available: false }) } },
      ],
    }).compileComponents();
    const fixture = TestBed.createComponent(ChatComposerComponent);
    fixture.componentRef.setInput('draft', '');
    fixture.componentRef.setInput('chatId', 'chat-1');
    fixture.componentInstance.draftChange.subscribe(value => {
      fixture.componentRef.setInput('draft', value);
      fixture.detectChanges();
    });
    fixture.detectChanges();
    return { fixture, panels: TestBed.inject(ChatCommandPanelService) };
  }

  it('lists panel commands in the slash menu after the built-in ones', async () => {
    const { fixture } = await setup();
    const ids = fixture.componentInstance.filteredCommands().map(c => c.id);
    expect(ids[ids.length - 1]).toBe('stats');
    expect(ids).toContain('emoji');

    fixture.componentInstance.onInput({ target: { value: '/numbers' } } as unknown as Event);
    expect(fixture.componentInstance.filteredCommands()[0].id).toBe('stats');
  });

  it('opens the panel for a typed command with its arguments instead of sending', async () => {
    const { fixture, panels } = await setup();
    const sent = vi.fn();
    fixture.componentInstance.send.subscribe(sent);
    fixture.componentRef.setInput('draft', '/stats 30d');
    fixture.detectChanges();

    fixture.componentInstance.onKeydown(new KeyboardEvent('keydown', { key: 'Enter' }));

    expect(sent).not.toHaveBeenCalled();
    expect(panels.active()?.command.id).toBe('stats');
    expect(panels.active()?.args).toEqual(['30d']);
    expect(fixture.componentInstance.draft()).toBe('');
  });

  it('still sends a built-in command with words after it as text', async () => {
    const { fixture, panels } = await setup();
    const sent = vi.fn();
    fixture.componentInstance.send.subscribe(sent);
    fixture.componentRef.setInput('draft', '/emoji party');
    fixture.detectChanges();

    fixture.componentInstance.onKeydown(new KeyboardEvent('keydown', { key: 'Enter' }));

    expect(sent).toHaveBeenCalledWith('/emoji party');
    expect(panels.active()).toBeNull();
  });

  it('keeps the typed arguments when Enter picks the command from the open menu', async () => {
    const { fixture, panels } = await setup();
    const sent = vi.fn();
    fixture.componentInstance.send.subscribe(sent);
    const textarea = fixture.nativeElement.querySelector('textarea') as HTMLTextAreaElement;
    textarea.value = '/stats 30d';
    textarea.dispatchEvent(new Event('input'));
    fixture.detectChanges();
    expect(fixture.componentInstance.slashOpen()).toBe(true);

    textarea.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', cancelable: true }));
    fixture.detectChanges();

    expect(sent).not.toHaveBeenCalled();
    expect(panels.active()?.command.id).toBe('stats');
    expect(panels.active()?.args).toEqual(['30d']);
    expect(fixture.componentInstance.draft()).toBe('');
  });

  it('gives a menu-picked panel command no arguments when the draft names another command', async () => {
    const { fixture, panels } = await setup();
    fixture.componentRef.setInput('draft', '/emoji party');
    fixture.detectChanges();

    fixture.componentInstance.runMenuCommand(STATS);

    expect(panels.active()?.command).toBe(STATS);
    expect(panels.active()?.args).toEqual([]);
  });

  it('opens the panel when the command is picked from the menu', async () => {
    const { fixture, panels } = await setup();
    fixture.componentInstance.runCommand(STATS);
    expect(panels.active()?.command).toBe(STATS);
    expect(panels.active()?.args).toEqual([]);
  });
});
