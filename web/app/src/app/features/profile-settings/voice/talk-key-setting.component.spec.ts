import { provideZonelessChangeDetection, signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { of } from 'rxjs';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { DictationModel } from '../../../core/models/speech.model';
import { RitualService } from '../../../core/services/ritual.service';
import { SpeechService } from '../../../core/services/speech.service';
import { TalkKeyService } from '../../chat/components/dictation-button/talk-key';
import { TalkKeySettingComponent } from './talk-key-setting.component';

const MODEL: DictationModel = { available: true, model: 'gpt-transcribe', formats: ['wav'], max_seconds: 300 };

async function render(model: DictationModel | null = MODEL, keyboard = true, skills: { name: string; hotkeys: string }[] = []) {
  localStorage.removeItem('whatiff.talk-key');
  TestBed.configureTestingModule({
    imports: [TalkKeySettingComponent],
    providers: [
      provideZonelessChangeDetection(),
      { provide: SpeechService, useValue: { dictation: signal(model) } },
      { provide: RitualService, useValue: { listRituals: vi.fn(() => of({ results: skills })) } },
    ],
  });
  TestBed.inject(TalkKeyService).reset();
  const fixture = TestBed.createComponent(TalkKeySettingComponent);
  fixture.componentInstance.keyboard = () => keyboard;
  fixture.detectChanges();
  const el = fixture.nativeElement as HTMLElement;
  const keyButton = () => el.querySelector('[data-testid="talk-key-change"]') as HTMLButtonElement;
  const press = async (init: KeyboardEventInit) => {
    keyButton().click();
    fixture.detectChanges();
    keyButton().dispatchEvent(new KeyboardEvent('keydown', { cancelable: true, bubbles: true, ...init }));
    await new Promise(r => setTimeout(r));
    fixture.detectChanges();
  };
  return { fixture, el, keyButton, press, keys: TestBed.inject(TalkKeyService) };
}

describe('TalkKeySettingComponent', () => {
  afterEach(() => TestBed.resetTestingModule());

  it('shows only with a microphone and a keyboard', async () => {
    expect((await render()).el.querySelector('[data-testid="talk-key-setting"]')).not.toBeNull();
    TestBed.resetTestingModule();
    expect((await render({ available: false })).el.querySelector('[data-testid="talk-key-setting"]')).toBeNull();
    TestBed.resetTestingModule();
    expect((await render(MODEL, false)).el.querySelector('[data-testid="talk-key-setting"]')).toBeNull();
  });

  it('takes the next key pressed, and goes back to the default', async () => {
    const { el, keyButton, press, keys, fixture } = await render();
    await press({ code: 'KeyD', key: 'd', ctrlKey: true, shiftKey: true });
    expect(keys.key()).toEqual({ code: 'KeyD', ctrl: true, alt: false, shift: true, meta: false });
    expect(keyButton().textContent).toContain(keys.label());
    (el.querySelector('[data-testid="talk-key-reset"]') as HTMLButtonElement).click();
    fixture.detectChanges();
    expect(keys.isDefault()).toBe(true);
  });

  it('refuses a key that would type, and a skill’s hotkey', async () => {
    const { el, press, keys } = await render(MODEL, true, [{ name: 'Summarise', hotkeys: 'Ctrl+J' }]);
    await press({ code: 'KeyD', key: 'd' });
    expect(el.querySelector('[data-testid="talk-key-note"]')?.textContent).toContain('alone it would type');
    await press({ code: 'KeyJ', key: 'j', ctrlKey: true });
    expect(el.querySelector('[data-testid="talk-key-note"]')?.textContent).toContain('the skill “Summarise”');
    expect(keys.isDefault()).toBe(true);
  });
});
