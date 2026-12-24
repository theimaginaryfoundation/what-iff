import { provideZonelessChangeDetection } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';

import { HotkeyInputComponent } from './hotkey-input.component';

describe('HotkeyInputComponent', () => {
  let fixture: ComponentFixture<HotkeyInputComponent>;
  let component: HotkeyInputComponent;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [HotkeyInputComponent],
      providers: [provideZonelessChangeDetection()],
    }).compileComponents();

    fixture = TestBed.createComponent(HotkeyInputComponent);
    component = fixture.componentInstance;
  });

  it('creates', () => {
    expect(component).toBeTruthy();
  });

  it('renders the empty, focused, and help branches', () => {
    fixture.detectChanges();
    const host = fixture.nativeElement as HTMLElement;

    expect(host.textContent).toContain('Click to set hotkey combination');
    expect(host.textContent).toContain('Must include Ctrl, Alt, or Cmd/Win');
    expect(host.querySelectorAll('span.inline-flex').length).toBe(0);

    component.onFocus();
    fixture.detectChanges();

    expect(host.textContent).toContain('Press keys to set hotkey combination...');
  });

  it('renders every parsed key and the enabled clear action', () => {
    component.writeValue('Ctrl+Shift+KeyG');
    fixture.detectChanges();
    const host = fixture.nativeElement as HTMLElement;

    expect(Array.from(host.querySelectorAll('span.inline-flex')).map(chip => chip.textContent?.trim())).toEqual(['Ctrl', 'Shift', 'G']);
    expect(host.querySelector('button')).not.toBeNull();

    component.clearHotkeys();
    fixture.detectChanges();
    expect(host.textContent).toContain('Click to set hotkey combination');
    expect(host.textContent).toContain('Hotkeys cleared');
  });

  it('hides help and clear controls when disabled', () => {
    component.writeValue('Alt+KeyR');
    component.setDisabledState(true);
    fixture.detectChanges();
    const host = fixture.nativeElement as HTMLElement;

    expect(host.querySelectorAll('span.inline-flex').length).toBe(2);
    expect(host.querySelector('button')).toBeNull();
    expect(host.textContent).not.toContain('Valid examples');
  });

  it('renders error, success, and recording indicators', () => {
    const state = component as any;
    state.errorMessage.set('Invalid shortcut');
    state.successMessage.set('Shortcut saved');
    state.isRecording.set(true);
    fixture.detectChanges();

    expect(fixture.nativeElement.textContent).toContain('Invalid shortcut');
    expect(fixture.nativeElement.textContent).toContain('Shortcut saved');
    expect(fixture.nativeElement.textContent).toContain('Recording key combination...');
  });

  describe('with the keyboard', () => {
    const field = () => (fixture.nativeElement as HTMLElement).querySelector<HTMLElement>('[tabindex="0"]')!;
    const clearButton = () => (fixture.nativeElement as HTMLElement).querySelector('button')!;
    /** Presses a key and says whether the browser still acts on it. */
    const press = (target: HTMLElement, key: string, init: KeyboardEventInit = {}) =>
      target.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...init }));

    beforeEach(() => vi.useFakeTimers());
    afterEach(() => vi.useRealTimers());

    it('records a combination and says so, even without the help text', () => {
      fixture.componentRef.setInput('showHelp', false);
      const emitted: string[] = [];
      component.hotkeyChange.subscribe(value => emitted.push(value));
      fixture.detectChanges();

      expect(press(field(), 'K', { code: 'KeyK', ctrlKey: true, shiftKey: true })).toBe(false);
      vi.advanceTimersByTime(100);
      fixture.detectChanges();
      expect(emitted).toEqual(['Ctrl+Shift+K']);
      expect(fixture.nativeElement.querySelector('[role="status"]')?.textContent).toContain('Hotkey set successfully');

      press(field(), 'k', { code: 'KeyK' });
      vi.advanceTimersByTime(100);
      fixture.detectChanges();
      expect(emitted.length).toBe(1);
      expect(fixture.nativeElement.querySelector('[role="alert"]')?.textContent).toContain('Must press at least 2 keys');
      vi.advanceTimersByTime(2500);
      fixture.detectChanges();
      expect(fixture.nativeElement.querySelector('[role="alert"]')).not.toBeNull();
    });

    it('leaves Tab, Shift+Tab and Escape to the page, but records them with a modifier', () => {
      fixture.detectChanges();
      expect(press(field(), 'Tab', { code: 'Tab' })).toBe(true);
      expect(press(field(), 'Tab', { code: 'Tab', shiftKey: true })).toBe(true);
      expect(press(field(), 'Escape', { code: 'Escape' })).toBe(true);
      expect(press(field(), 'Escape', { code: 'Escape', altKey: true })).toBe(false);
    });

    it('lets the clear button be pressed', () => {
      component.writeValue('Ctrl+KeyG');
      fixture.detectChanges();
      expect(clearButton().getAttribute('aria-label')).toBe('Clear hotkey');
      expect(press(clearButton(), 'Enter', { code: 'Enter' })).toBe(true);
      expect(press(clearButton(), ' ', { code: 'Space' })).toBe(true);
      expect(component.parsedHotkeys()).toEqual(['ctrl', 'keyg']);

      clearButton().focus();
      clearButton().click();
      fixture.detectChanges();
      expect(component.parsedHotkeys()).toEqual([]);
      expect(document.activeElement).toBe(field());
      expect(fixture.nativeElement.querySelector('[role="status"]')?.textContent).toContain('Hotkeys cleared');
    });
  });
});
