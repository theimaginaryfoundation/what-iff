import { HttpErrorResponse } from '@angular/common/http';
import { provideZonelessChangeDetection, signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { of, throwError } from 'rxjs';

import { DictationClip, DictationModel } from '../../../../core/models/speech.model';
import { SpeechService } from '../../../../core/services/speech.service';
import { ChatSendGate } from '../../services/chat-send-gate';
import { RecorderDeps } from './clip-recorder';
import { DictationButtonComponent } from './dictation-button.component';
import { TalkKeyService, defaultTalkKey } from './talk-key';
import { VoiceCommandCallbacks, withoutVoiceStop } from './voice-command-control';

/** A browser whose microphone and Web Audio are stand-ins. */
function fakeBrowser(opts: { deny?: boolean } = {}) {
  let now = 0;
  const track = { stop: vi.fn() };
  const node = { connect: vi.fn(), disconnect: vi.fn() };
  let grant: (() => void) | null = null;
  const stream = { getTracks: () => [track] } as unknown as MediaStream;
  const deps: RecorderDeps = {
    getUserMedia: vi.fn(() => {
      if (opts.deny) return Promise.reject(new DOMException('no', 'NotAllowedError'));
      return new Promise<MediaStream>(resolve => (grant = () => resolve(stream)));
    }),
    createAudioContext: vi.fn(
      () =>
        ({
          sampleRate: 16000,
          destination: {},
          createMediaStreamSource: () => node,
          createAnalyser: () => ({ ...node, fftSize: 0, getFloatTimeDomainData: () => undefined }),
          createScriptProcessor: () => ({ ...node, onaudioprocess: null }),
          close: () => Promise.resolve(),
        }) as unknown as AudioContext,
    ),
    now: () => now,
  };
  return {
    deps,
    track,
    advance: (ms: number) => (now += ms),
    /** Answers the permission prompt; until then the recorder is starting. */
    grant: () => grant?.(),
  };
}

describe('DictationButtonComponent', () => {
  let fixture: ComponentFixture<DictationButtonComponent>;
  let component: DictationButtonComponent;
  let speech: {
    dictation: ReturnType<typeof signal<DictationModel | null>>;
    loadDictation: ReturnType<typeof vi.fn>;
    transcribe: ReturnType<typeof vi.fn>;
  };
  let gateBlocked: ReturnType<typeof signal<boolean>>;
  let gate: { blocked: ReturnType<typeof vi.fn>; handleSendError: ReturnType<typeof vi.fn> };

  async function render(model: DictationModel | null, browser = fakeBrowser(), blocked = false) {
    speech = {
      dictation: signal(model),
      loadDictation: vi.fn(() => Promise.resolve(model)),
      transcribe: vi.fn(() => of('Pick up milk')),
    };
    gateBlocked = signal(blocked);
    gate = { blocked: vi.fn(() => gateBlocked()), handleSendError: vi.fn() };
    await TestBed.configureTestingModule({
      imports: [DictationButtonComponent],
      providers: [
        provideZonelessChangeDetection(),
        { provide: SpeechService, useValue: speech },
        { provide: ChatSendGate, useValue: gate },
      ],
    }).compileComponents();
    fixture = TestBed.createComponent(DictationButtonComponent);
    component = fixture.componentInstance;
    component.deps = browser.deps;
    component.browserCanDictate = () => true;
    fixture.componentRef.setInput('chatId', 'chat-1');
    fixture.detectChanges();
    await fixture.whenStable();
    return browser;
  }

  const button = () => fixture.nativeElement.querySelector('[data-testid="dictation-button"]') as HTMLButtonElement | null;
  const MODEL: DictationModel = { available: true, model: 'gpt-transcribe', formats: ['wav'], max_seconds: 300 };

  /** Starts recording, granting the microphone. */
  async function record(browser: ReturnType<typeof fakeBrowser>) {
    const started = component.begin();
    await Promise.resolve();
    browser.grant();
    await started;
  }

  it('shows no microphone without a dictation model', async () => {
    await render({ available: false, code: 'utility_model_not_set' });
    expect(button()).toBeNull();
    expect(speech.loadDictation).toHaveBeenCalled();
  });

  it('records, transcribes, and hands the text to the composer without sending', async () => {
    const browser = await render(MODEL);
    const texts: string[] = [];
    component.transcribed.subscribe(t => texts.push(t));
    let started = 0;
    component.recordingStarted.subscribe(() => started++);

    await record(browser);
    expect(component.state()).toBe('recording');
    expect(started).toBe(1);
    expect(browser.deps.createAudioContext).toHaveBeenCalledWith({ sampleRate: 16000 });
    browser.advance(4200);
    await component.finish();

    expect(component.state()).toBe('idle');
    expect(texts).toEqual(['Pick up milk']);
    const [clip, chatId] = speech.transcribe.mock.calls[0] as [DictationClip, string];
    expect(clip.format).toBe('wav');
    expect(clip.audio.type).toBe('audio/wav');
    expect(clip.seconds).toBeCloseTo(4.2);
    expect(chatId).toBe('chat-1');
    expect(browser.track.stop).toHaveBeenCalled();
  });

  describe('voice commands', () => {
    const visible = () => vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');

    function arm() {
      let callbacks!: VoiceCommandCallbacks;
      component.voiceControl = {
        arm: vi.fn(c => { callbacks = c; }),
        disarm: vi.fn(),
      };
      component.toggleVoice();
      callbacks.ready();
      return callbacks;
    }

    it('keeps the default build off and removes only a trailing spoken stop command', async () => {
      await render(MODEL);
      expect(component.voiceControl).toBeNull();
      expect(withoutVoiceStop('Pick up milk. Hey WhatIff, stop dictation.')).toBe('Pick up milk.');
      expect(withoutVoiceStop('Hey WhatIff, stop dictation, is a phrase.')).toBe('Hey WhatIff, stop dictation, is a phrase.');
    });

    it('routes the wake to the same recorder and the stop to the existing draft, without another microphone request', async () => {
      const browser = await render(MODEL);
      const visibility = visible();
      try {
        const texts: string[] = [];
        component.transcribed.subscribe(t => texts.push(t));
        const callbacks = arm();
        const stream = { clone: () => ({ getTracks: () => [browser.track] }) } as unknown as MediaStream;
        callbacks.command('start', stream);
        await Promise.resolve();
        expect(component.state()).toBe('recording');
        expect(browser.deps.getUserMedia).not.toHaveBeenCalled();
        browser.advance(2000);
        speech.transcribe.mockReturnValue(of('Pick up milk. Hey WhatIff, stop dictation.'));
        callbacks.command('stop', stream);
        await new Promise(resolve => setTimeout(resolve));
        expect(texts).toEqual(['Pick up milk.']);
        expect(speech.transcribe).toHaveBeenCalledOnce();
        expect(component.voiceState()).toBe('armed');
        component.disarmVoice();
      } finally { visibility.mockRestore(); }
    });

    it('disarms and discards a voice clip on hiding the tab, ignoring stale events', async () => {
      const browser = await render(MODEL);
      const visibility = visible();
      try {
        const callbacks = arm();
        const stream = { clone: () => ({ getTracks: () => [browser.track] }) } as unknown as MediaStream;
        callbacks.command('start', stream);
        await Promise.resolve();
        visibility.mockReturnValue('hidden');
        component.onVisibilityChange();
        expect(component.state()).toBe('idle');
        expect(component.voiceState()).toBe('off');
        expect(browser.track.stop).toHaveBeenCalled();
        expect(speech.transcribe).not.toHaveBeenCalled();
        callbacks.command('start', stream);
        expect(component.state()).toBe('idle');
      } finally { visibility.mockRestore(); }
    });

    it('does not arm for a blocked account', async () => {
      await render(MODEL, fakeBrowser(), true);
      const fake = { arm: vi.fn(), disarm: vi.fn() };
      component.voiceControl = fake;
      component.toggleVoice();
      expect(fake.arm).not.toHaveBeenCalled();
    });
  });

  describe('the talk key', () => {
    let clock = 0;
    const flush = () => new Promise(r => setTimeout(r));
    const key = (type: 'keydown' | 'keyup', init: KeyboardEventInit = {}) => {
      const k = TestBed.inject(TalkKeyService).key();
      const event = new KeyboardEvent(type, {
        code: k.code,
        key: k.code === 'Space' ? ' ' : k.code,
        ctrlKey: type === 'keydown' && k.ctrl,
        altKey: type === 'keydown' && k.alt,
        shiftKey: type === 'keydown' && k.shift,
        metaKey: type === 'keydown' && k.meta,
        cancelable: true,
        ...init,
      });
      document.dispatchEvent(event);
      return event;
    };
    async function setup() {
      localStorage.removeItem('whatiff.talk-key');
      const browser = await render(MODEL);
      TestBed.inject(TalkKeyService).reset();
      clock = 0;
      component.now = () => clock;
      return browser;
    }

    it('records while held and transcribes when let go, typing nothing', async () => {
      const browser = await setup();
      const texts: string[] = [];
      component.transcribed.subscribe(t => texts.push(t));
      const down = key('keydown');
      expect(down.defaultPrevented).toBe(true);
      expect(component.state()).toBe('starting');
      browser.grant();
      await flush();
      expect(component.state()).toBe('recording');
      expect(key('keydown', { repeat: true }).defaultPrevented).toBe(true);
      browser.advance(2000);
      clock = 2000;
      key('keyup');
      await flush();
      expect(texts).toEqual(['Pick up milk']);
      expect(component.state()).toBe('idle');
    });

    it('keeps recording after a tap, until the next press', async () => {
      const browser = await setup();
      key('keydown');
      browser.grant();
      await flush();
      clock = 120;
      key('keyup');
      await flush();
      expect(component.state()).toBe('recording');
      browser.advance(5000);
      clock = 5000;
      key('keydown');
      await flush();
      key('keyup');
      expect(speech.transcribe).toHaveBeenCalledTimes(1);
      expect(component.state()).toBe('idle');
    });

    it('gives the microphone back when let go while the browser is still asking', async () => {
      const browser = await setup();
      key('keydown');
      clock = 900;
      key('keyup');
      browser.grant();
      await flush();
      expect(component.state()).toBe('idle');
      expect(browser.track.stop).toHaveBeenCalled();
      expect(speech.transcribe).not.toHaveBeenCalled();
    });

    it('lets go when the window loses the keyboard mid-hold, as the release will not come', async () => {
      const browser = await setup();
      key('keydown');
      browser.grant();
      await flush();
      browser.advance(1500);
      window.dispatchEvent(new Event('blur'));
      await flush();
      expect(speech.transcribe).toHaveBeenCalledTimes(1);
    });

    it('takes only its own key, with exactly its modifiers, and the one chosen in Settings', async () => {
      await setup();
      const plain = new KeyboardEvent('keydown', { code: 'Space', key: ' ', cancelable: true });
      document.dispatchEvent(plain);
      expect(plain.defaultPrevented).toBe(false);
      expect(component.state()).toBe('idle');

      TestBed.inject(TalkKeyService).set({ ...defaultTalkKey(false), code: 'KeyD', shift: true });
      expect(key('keydown').defaultPrevented).toBe(true);
      expect(component.state()).toBe('starting');
      component.discard();
    });

    it('names the key in the button’s label', async () => {
      await setup();
      expect(button()!.getAttribute('aria-label')).toContain(`hold ${TestBed.inject(TalkKeyService).label()} to talk`);
    });
  });

  it('discards on Escape, sending nothing', async () => {
    const browser = await render(MODEL);
    await record(browser);
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
    expect(component.state()).toBe('idle');
    expect(speech.transcribe).not.toHaveBeenCalled();
    expect(browser.track.stop).toHaveBeenCalled();
  });

  it('leaves an Escape something else already took', async () => {
    const browser = await render(MODEL);
    await record(browser);
    const event = new KeyboardEvent('keydown', { key: 'Escape', cancelable: true });
    event.preventDefault();
    document.dispatchEvent(event);
    expect(component.state()).toBe('recording');
    component.discard();
  });

  it('gives the microphone back when discarded while the browser is still asking', async () => {
    const browser = await render(MODEL);
    const started = component.begin();
    expect(component.state()).toBe('starting');
    fixture.destroy(); // the composer went away
    browser.grant();
    await started;
    expect(browser.track.stop).toHaveBeenCalled();
    expect(browser.deps.createAudioContext).not.toHaveBeenCalled();
    expect(component.state()).toBe('idle');
  });

  it('drops a transcript that comes back after the chat changed', async () => {
    const browser = await render(MODEL);
    const texts: string[] = [];
    component.transcribed.subscribe(t => texts.push(t));
    await record(browser);
    browser.advance(2000);
    fixture.componentRef.setInput('chatId', 'chat-2');
    await component.finish();
    expect(speech.transcribe.mock.calls[0][1]).toBe('chat-1');
    expect(texts).toEqual([]);
  });

  it('says to allow the microphone when permission is refused', async () => {
    await render(MODEL, fakeBrowser({ deny: true }));
    await component.begin();
    expect(component.state()).toBe('idle');
    expect(component.error()).toContain('Allow the microphone');
  });

  it('hands an out-of-credits refusal to the send gate', async () => {
    const browser = await render(MODEL);
    speech.transcribe.mockReturnValue(throwError(() => new HttpErrorResponse({ status: 429, error: { code: 'quota_exceeded' } })));
    await record(browser);
    browser.advance(2000);
    await component.finish();
    expect(gate.handleSendError).toHaveBeenCalled();
    expect(component.error()).toContain('out of credits');
  });

  it('is disabled while the send gate blocks, but a recording can always be stopped', async () => {
    const browser = await render(MODEL, fakeBrowser(), true);
    expect(component.blocked()).toBe(true);
    expect(button()!.disabled).toBe(true);
    await component.begin();
    expect(browser.deps.getUserMedia).not.toHaveBeenCalled();

    gateBlocked.set(false);
    await record(browser);
    gateBlocked.set(true);
    fixture.detectChanges();
    expect(button()!.disabled).toBe(false);
    component.discard();
  });

  it('stops at the longest clip the model takes', async () => {
    const browser = await render({ ...MODEL, max_seconds: 30 });
    await record(browser);
    browser.advance(30_500);
    (component as unknown as { tick(): void }).tick();
    await fixture.whenStable();
    await vi.waitFor(() => expect(speech.transcribe).toHaveBeenCalled());
  });
});
