import { provideZonelessChangeDetection, signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { describe, expect, it } from 'vitest';

import { ChatMessage } from '../../../../core/models/message.model';
import { SpeechAutoplayService } from '../../../../core/services/speech-autoplay.service';
import { SpeechPlayerService } from '../../../../core/services/speech-player.service';
import { CHAT_PENDING_ASSISTANT_MESSAGE_ID } from '../../chat.constants';
import { SpeechStatusComponent } from './speech-status.component';

const reply = { id: 'm1', chat_id: 'c1', origin: 'Assistant', message: 'Hi', sent_at: '' } as unknown as ChatMessage;

function render(message: ChatMessage = reply, tracks: Record<string, string> = {}) {
  const player = {
    loading: signal<string | null>(null),
    playing: signal<string | null>(null),
    error: signal<{ messageId: string; text: string } | null>(null),
  };
  TestBed.configureTestingModule({
    imports: [SpeechStatusComponent],
    providers: [
      provideZonelessChangeDetection(),
      { provide: SpeechPlayerService, useValue: player },
      // A turn's track by the reply it is for ('' for the one still streaming).
      { provide: SpeechAutoplayService, useValue: { trackKeyFor: (_chat: string, id: string | null) => tracks[id ?? ''] ?? null } },
    ],
  });
  const fixture = TestBed.createComponent(SpeechStatusComponent);
  fixture.componentRef.setInput('message', message);
  fixture.detectChanges();
  const badge = () => {
    fixture.detectChanges();
    return (fixture.nativeElement as HTMLElement).querySelector('[data-testid="speech-status"]');
  };
  return { player, badge };
}

describe('SpeechStatusComponent', () => {
  it('says the reply’s audio is generating, then playing, then nothing once done', () => {
    const { player, badge } = render();
    expect(badge()).toBeNull();
    player.loading.set('m1');
    expect(badge()?.textContent).toContain('Generating audio');
    player.loading.set(null);
    player.playing.set('m1');
    expect(badge()?.getAttribute('data-state')).toBe('playing');
    expect(badge()?.textContent).toContain('Playing audio');
    player.playing.set(null);
    expect(badge()).toBeNull();
  });

  it('says why the audio failed', () => {
    const { player, badge } = render();
    player.error.set({ messageId: 'm1', text: "You're out of credits for voice." });
    expect(badge()?.textContent).toContain("Couldn't generate audio");
    expect(badge()?.getAttribute('aria-label')).toContain('out of credits for voice');
    expect(badge()?.getAttribute('role')).toBe('alert');
  });

  it('shows nothing for another reply’s audio, or on the person’s own message', () => {
    const { player, badge } = render();
    player.loading.set('m2');
    player.error.set({ messageId: 'm2', text: 'x' });
    expect(badge()).toBeNull();
    TestBed.resetTestingModule();
    const own = render({ ...reply, origin: 'User' } as ChatMessage);
    own.player.playing.set('m1');
    expect(own.badge()).toBeNull();
  });

  it('follows a turn’s track, on the reply still streaming and on the reply it saved', () => {
    const streaming = render({ ...reply, id: CHAT_PENDING_ASSISTANT_MESSAGE_ID } as ChatMessage, { '': 'track:t1' });
    streaming.player.loading.set('track:t1');
    expect(streaming.badge()?.textContent).toContain('Generating audio');
    TestBed.resetTestingModule();
    const saved = render(reply, { m1: 'track:t1' });
    saved.player.playing.set('track:t1');
    expect(saved.badge()?.textContent).toContain('Playing audio');
  });
});
