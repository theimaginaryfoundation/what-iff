import { provideZonelessChangeDetection } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';

import { BrowserMessage } from './browser-live';
import { BrowserViewComponent } from './browser-view.component';

describe('BrowserViewComponent', () => {
  let fixture: ComponentFixture<BrowserViewComponent>;
  let box: HTMLElement;
  let keys: HTMLTextAreaElement;
  let sent: BrowserMessage[];
  let left: number;

  const pointer = (type: string, x: number, y: number, more: PointerEventInit = {}) =>
    box.dispatchEvent(
      Object.assign(new MouseEvent(type, { clientX: x, clientY: y, bubbles: true, cancelable: true, ...more }), {
        pointerId: 1,
        pointerType: 'mouse',
        isPrimary: true,
        ...(more.pointerType ? { pointerType: more.pointerType } : {}),
      }),
    );
  const press = (key: string, more: KeyboardEventInit = {}) => {
    const event = new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...more });
    keys.dispatchEvent(event);
    return event;
  };
  const edit = (inputType: string, data: string | null = null) =>
    keys.dispatchEvent(new InputEvent('beforeinput', { inputType, data, bubbles: true, cancelable: true }));

  beforeEach(async () => {
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(400);
    vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(300);
    vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue({ drawImage: vi.fn() } as never);
    vi.stubGlobal('createImageBitmap', async () => ({ width: 800, height: 600, close: vi.fn() }));
    TestBed.configureTestingModule({ imports: [BrowserViewComponent], providers: [provideZonelessChangeDetection()] });
    fixture = TestBed.createComponent(BrowserViewComponent);
    document.body.appendChild(fixture.nativeElement);
    sent = [];
    left = 0;
    fixture.componentInstance.message.subscribe(m => sent.push(m));
    fixture.componentInstance.leave.subscribe(() => left++);
    fixture.detectChanges();
    await fixture.whenStable();
    box = fixture.nativeElement.querySelector('.browser-view');
    keys = fixture.nativeElement.querySelector('textarea');
    await fixture.componentInstance.draw(new Blob());
    fixture.detectChanges();
  });

  afterEach(() => {
    fixture.nativeElement.remove();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it('sends clicks in the page’s own pixels, after the move that led there', () => {
    pointer('pointermove', 90, 50);
    pointer('pointerdown', 100, 50, { button: 0, buttons: 1 });
    pointer('pointerup', 100, 50, { button: 0 });
    expect(sent).toEqual([
      { type: 'mouse', event: 'move', x: 180, y: 100, buttons: 0, modifiers: 0 },
      { type: 'mouse', event: 'down', x: 200, y: 100, button: 'left', buttons: 1, click_count: 1, modifiers: 0 },
      { type: 'mouse', event: 'up', x: 200, y: 100, button: 'left', buttons: 0, click_count: 1, modifiers: 0 },
    ]);
    expect(document.activeElement).toBe(keys);
  });

  it('taps and scrolls with a finger, without calling up the keyboard', async () => {
    const touch = { pointerType: 'touch' };
    pointer('pointerdown', 10, 10, touch);
    pointer('pointerup', 12, 10, touch);
    expect(sent.map(m => (m as { event: string }).event)).toEqual(['move', 'down', 'up']);
    expect(document.activeElement).not.toBe(keys);

    sent.length = 0;
    pointer('pointerdown', 100, 200, touch);
    pointer('pointermove', 100, 150, touch);
    pointer('pointermove', 100, 140, touch);
    pointer('pointerup', 100, 140, touch);
    await vi.waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toMatchObject({ event: 'wheel', dx: 0, dy: 120 });
  });

  it('sends keys to the page and keeps them from the app’s shortcuts', () => {
    const outside = vi.fn();
    document.body.addEventListener('keydown', outside);
    const tab = press('Tab', { code: 'Tab', keyCode: 9 } as KeyboardEventInit);
    expect(tab.defaultPrevented).toBe(true);
    expect(press('v', { ctrlKey: true }).defaultPrevented).toBe(false);
    keys.dispatchEvent(new KeyboardEvent('keyup', { key: 'Tab', code: 'Tab', bubbles: true }));
    document.body.removeEventListener('keydown', outside);
    expect(outside).not.toHaveBeenCalled();
    expect(sent.map(m => (m as { event: string }).event)).toEqual(['down', 'up']);
    press('x', { ctrlKey: true });
    expect(sent.slice(2).map(m => m.type)).toEqual(['copy', 'key']);
  });

  it('offers to copy what was right-clicked, where it was', () => {
    const copied: string[] = [];
    fixture.componentInstance.copied.subscribe(text => copied.push(text));
    pointer('pointerdown', 100, 50, { button: 2, buttons: 2 });
    fixture.componentRef.setInput('menu', { text: 'bread', url: 'https://shop.test/x' });
    fixture.detectChanges();
    const menu: HTMLElement = fixture.nativeElement.querySelector('[role=menu]');
    expect([menu.style.left, menu.style.top]).toEqual(['100px', '50px']);
    const items = Array.from(menu.querySelectorAll('button'));
    expect(items.map(i => i.textContent)).toEqual(['Copy', 'Copy link address']);
    items.forEach(i => i.click());
    expect(copied).toEqual(['bread', 'https://shop.test/x']);
    expect(document.activeElement).toBe(keys);
  });

  it('leaves the page on Escape twice', () => {
    press('Escape');
    fixture.detectChanges();
    expect(fixture.nativeElement.textContent).toContain('Press Esc again');
    expect(sent).toHaveLength(1);
    press('Escape');
    expect(left).toBe(1);
    expect(sent).toHaveLength(1);
  });

  it('takes what an on-screen keyboard writes', () => {
    edit('insertText', 'h');
    edit('deleteContentBackward');
    edit('insertLineBreak');
    expect(sent.map(m => (m.type === 'text' ? m.text : (m as { key: string }).key))).toEqual([
      'h',
      'Backspace',
      'Backspace',
      'Enter',
      'Enter',
    ]);
    sent.length = 0;
    vi.spyOn(window, 'matchMedia').mockReturnValue({ matches: true } as MediaQueryList);
    keys.dispatchEvent(new CompositionEvent('compositionstart'));
    keys.dispatchEvent(new CompositionEvent('compositionupdate', { data: 'br' }));
    keys.dispatchEvent(new CompositionEvent('compositionupdate', { data: 'bread' }));
    keys.dispatchEvent(new CompositionEvent('compositionend', { data: 'bread' }));
    expect(sent).toEqual([
      { type: 'text', text: 'br' },
      { type: 'text', text: 'ead' },
    ]);
  });

  it('offers a drop-down’s choices and shows where the agent acts', async () => {
    const chosen = vi.fn();
    fixture.componentInstance.chosen.subscribe(chosen);
    fixture.componentRef.setInput('list', { options: ['Small', '', 'Large'], rect: [100, 100, 200, 40] });
    fixture.detectChanges();
    await fixture.whenStable();
    const options = Array.from(fixture.nativeElement.querySelectorAll('[role=option]')) as HTMLButtonElement[];
    expect(options.map(o => o.disabled)).toEqual([false, true, false]);
    expect(document.activeElement).toBe(options[0]);
    options[0].dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }));
    expect(document.activeElement).toBe(options[2]);
    options[2].click();
    expect(chosen).toHaveBeenCalledWith(2);

    fixture.componentRef.setInput('activity', { label: 'Opening', at: '1' });
    fixture.detectChanges();
    fixture.componentRef.setInput('activity', { label: 'Clicking', point: true, x: 100, y: 60, at: '2' });
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('.browser-view__pointer').style.transform).toBe('translate(50px,30px)');
  });
});
