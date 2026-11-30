import { provideZonelessChangeDetection, signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { describe, expect, it } from 'vitest';

import { ChatMessage } from '../../../../core/models/message.model';
import { SpeechPlayerService } from '../../../../core/services/speech-player.service';
import { SpeechStatusComponent } from './speech-status.component';

const reply = { id: 'm1', chat_id: 'c1', origin: 'Assistant', message: 'Hi', sent_at: '' } as unknown as ChatMessage;

function render(message: ChatMessage = reply) {
  const player = {
    loading: signal<string | null>(null),
    playing: signal<string | null>(null),
    error: signal<{ messageId: string; text: string } | null>(null),
  };
  TestBed.configureTestingModule({
    imports: [SpeechStatusComponent],
    providers: [provideZonelessChangeDetection(), { provide: SpeechPlayerService, useValue: player }],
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
});
