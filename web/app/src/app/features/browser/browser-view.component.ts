import { DOCUMENT } from '@angular/common';
import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  ElementRef,
  afterNextRender,
  computed,
  effect,
  inject,
  input,
  output,
  signal,
  untracked,
  viewChild,
} from '@angular/core';

import {
  ClickCounter,
  PictureFit,
  compositionChange,
  fitPicture,
  keyMessage,
  modifierBits,
  placeList,
  pressKey,
  toPagePoint,
  wheelPixels,
} from './browser-input';
import type { BrowserActivity, BrowserList, BrowserMenu, BrowserMessage } from './browser-live';

const BUTTONS = ['left', 'middle', 'right'] as const;
/** How long the agent's pointer stays after it did something. */
const POINTER_MS = 5000;
/** A finger that moves less than this taps. */
const TAP_PX = 8;
const ESCAPE_MS = 1500;
/** Longest paste sent, well inside the server's message limit. */
const PASTE_MAX_CHARS = 50_000;
/** Something for an on-screen keyboard's backspace to delete: an empty field reports nothing. */
const SENTINEL = '\u00a0';

/**
 * The page in the shared browser: draws its pictures and sends back what the person does with a
 * mouse, a finger or a keyboard. Keys are taken by an invisible text field, so phones show their
 * keyboard and input methods work. Tab goes to the page; pressing Escape twice leaves it.
 */
@Component({
  selector: 'app-browser-view',
  standalone: true,
  template: `
    <div
      #box
      class="browser-view"
      [class.browser-view--focused]="focused()"
      (pointerdown)="onPointerDown($event)"
      (pointermove)="onPointerMove($event)"
      (pointerup)="onPointerUp($event)"
      (pointercancel)="onPointerCancel($event)"
      (wheel)="onWheel($event)"
      (mousedown)="$event.preventDefault()"
      (contextmenu)="$event.preventDefault()"
    >
      <canvas
        #canvas
        class="browser-view__picture"
        aria-hidden="true"
        [style.left.px]="fit().left"
        [style.top.px]="fit().top"
        [style.width.px]="fit().width"
        [style.height.px]="fit().height"
      ></canvas>
      <textarea
        #keys
        class="browser-view__keys"
        rows="1"
        autocomplete="off"
        autocapitalize="off"
        autocorrect="off"
        spellcheck="false"
        aria-describedby="browser-view-hint"
        [attr.aria-label]="'Page in the shared browser' + (pageTitle() ? ': ' + pageTitle() : '')"
        [style.left.px]="keysAt().x"
        [style.top.px]="keysAt().y"
        (focus)="onFocus()"
        (blur)="onBlur()"
        (keydown)="onKeydown($event)"
        (keyup)="onKeyup($event)"
        (beforeinput)="onBeforeInput($event)"
        (compositionstart)="composed = ''"
        (compositionupdate)="onComposition($event.data)"
        (compositionend)="onCompositionEnd($event.data)"
        (paste)="onPaste($event)"
      ></textarea>
      @if (pointer(); as at) {
        <span class="browser-view__pointer" aria-hidden="true" [style.transform]="'translate(' + at.x + 'px,' + at.y + 'px)'">
          <span class="browser-view__pulse"></span>
          <svg width="26" height="26" viewBox="0 0 20 20" focusable="false">
            <path d="M3 2l5.2 14 2-5.8L16 8z" fill="var(--accent)" stroke="#fff" stroke-width="1.5" stroke-linejoin="round" />
          </svg>
        </span>
      }
      @if (list(); as choices) {
        <ul
          #choices
          class="browser-view__list"
          role="listbox"
          aria-label="Choices"
          [style.left.px]="listPlace()?.left"
          [style.width.px]="listPlace()?.width"
          [style.max-height.px]="listPlace()?.maxHeight"
          [style.top.px]="listPlace()?.top"
          [style.bottom.px]="listPlace()?.bottom"
          (pointerdown)="$event.stopPropagation()"
          (wheel)="$event.stopPropagation()"
          (keydown)="onListKey($event)"
        >
          @for (option of choices.options; track $index) {
            <li role="none">
              <button type="button" role="option" aria-selected="false" [disabled]="option === ''" (click)="pick($index)">
                {{ option || 'Not available' }}
              </button>
            </li>
          }
        </ul>
      }
      @if (menu(); as clicked) {
        <ul
          #choices
          class="browser-view__list"
          role="menu"
          aria-label="Copy from the page"
          [style.left.px]="menuPlace().left"
          [style.top.px]="menuPlace().top"
          (pointerdown)="$event.stopPropagation()"
          (keydown)="onListKey($event)"
        >
          @if (clicked.text) {
            <li role="none"><button type="button" role="menuitem" (click)="copy(clicked.text)">Copy</button></li>
          }
          @if (clicked.url) {
            <li role="none"><button type="button" role="menuitem" (click)="copy(clicked.url)">Copy link address</button></li>
          }
        </ul>
      }
    </div>
    <p id="browser-view-hint" class="sr-only">Keys go to the page. Press Escape twice to leave it.</p>
    @if (leaving()) {
      <p class="browser-view__leave" role="status">Press Esc again to leave the page</p>
    }
  `,
  styles: [
    `
      :host {
        display: block;
        height: 100%;
        position: relative;
      }
      .browser-view {
        cursor: default;
        height: 100%;
        overflow: hidden;
        position: relative;
        // Fingers scroll the page in the picture, not the app around it.
        touch-action: none;
        user-select: none;
      }
      .browser-view--focused::after {
        border: 2px solid var(--focus-ring);
        content: '';
        inset: 0;
        pointer-events: none;
        position: absolute;
      }
      .browser-view__picture {
        display: block;
        position: absolute;
      }
      // Invisible but not hidden, where the last tap was: a phone scrolls the focused field above its
      // keyboard. 16px keeps iOS from zooming in on it.
      .browser-view__keys {
        border: 0;
        font-size: 16px;
        height: 1px;
        opacity: 0;
        outline: none;
        padding: 0;
        pointer-events: none;
        position: absolute;
        resize: none;
        width: 1px;
      }
      .browser-view__pointer {
        // The arrow's tip, not its box, is on the spot.
        left: -4px;
        pointer-events: none;
        position: absolute;
        top: -3px;
        transition: transform 0.35s ease-out;
      }
      .browser-view__pointer svg {
        display: block;
        filter: drop-shadow(0 1px 2px rgb(0 0 0 / 0.45));
      }
      .browser-view__pulse {
        animation: browser-view-pulse 0.9s ease-out;
        border: 2px solid var(--accent);
        border-radius: 50%;
        height: 32px;
        left: -14px;
        opacity: 0;
        position: absolute;
        top: -14px;
        width: 32px;
      }
      @keyframes browser-view-pulse {
        from {
          opacity: 0.9;
          transform: scale(0.2);
        }
        to {
          opacity: 0;
          transform: scale(1.3);
        }
      }
      .browser-view__list {
        background: var(--bg-elevated);
        border: 1px solid var(--border);
        border-radius: 0.375rem;
        box-shadow: 0 8px 24px rgb(0 0 0 / 0.3);
        color: var(--text-primary);
        list-style: none;
        margin: 0;
        overflow-y: auto;
        padding: 0.25rem;
        position: absolute;
        touch-action: pan-y;
        z-index: 1;
      }
      .browser-view__list button {
        border-radius: 0.25rem;
        display: block;
        font-size: 0.8125rem;
        padding: 0.375rem 0.5rem;
        text-align: left;
        width: 100%;
      }
      .browser-view__list button:hover,
      .browser-view__list button:focus-visible {
        background: var(--accent-bg);
        outline: none;
      }
      .browser-view__list button:focus-visible {
        box-shadow: inset 0 0 0 2px var(--focus-ring);
      }
      .browser-view__list button:disabled {
        color: var(--text-secondary);
        opacity: 0.6;
      }
      .browser-view__leave {
        background: var(--bg-elevated);
        border: 1px solid var(--border);
        border-radius: 999px;
        bottom: 0.75rem;
        color: var(--text-primary);
        font-size: 0.75rem;
        left: 50%;
        padding: 0.25rem 0.75rem;
        pointer-events: none;
        position: absolute;
        transform: translateX(-50%);
      }
      @media (pointer: coarse) {
        .browser-view__list button {
          padding-block: 0.625rem;
        }
      }
      @media (prefers-reduced-motion: reduce) {
        .browser-view__pointer {
          transition: none;
        }
        .browser-view__pulse {
          animation: none;
        }
      }
    `,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class BrowserViewComponent {
  readonly pageTitle = input('');
  readonly activity = input<BrowserActivity | null>(null);
  readonly list = input<BrowserList | null>(null);
  readonly menu = input<BrowserMenu | null>(null);

  /** Input for the page. */
  readonly message = output<BrowserMessage>();
  /** The room there is for the page. */
  readonly resized = output<{ width: number; height: number }>();
  readonly chosen = output<number>();
  readonly listClosed = output<void>();
  /** Text for the person's own clipboard. */
  readonly copied = output<string>();
  /** The person asked to get out of the page with the keyboard. */
  readonly leave = output<void>();
  readonly notice = output<string>();

  private readonly document = inject(DOCUMENT);
  private readonly mac = /Mac|iPhone|iPad/.test(this.document.defaultView?.navigator.platform ?? '');
  private readonly boxRef = viewChild.required<ElementRef<HTMLElement>>('box');
  private readonly canvasRef = viewChild.required<ElementRef<HTMLCanvasElement>>('canvas');
  private readonly keysRef = viewChild.required<ElementRef<HTMLTextAreaElement>>('keys');
  private readonly choicesRef = viewChild<ElementRef<HTMLElement>>('choices');

  private readonly box = signal({ width: 0, height: 0 });
  private readonly page = signal({ width: 0, height: 0 });
  readonly fit = computed<PictureFit>(() => fitPicture(this.box(), this.page()));
  readonly focused = signal(false);
  readonly leaving = signal(false);
  readonly keysAt = signal({ x: 0, y: 0 });
  private readonly pointerShown = signal(false);
  readonly pointer = computed(() => {
    const activity = this.activity();
    const fit = this.fit();
    if (!this.pointerShown() || !activity?.point || !fit.width) return null;
    return { x: fit.left + (activity.x ?? 0) * fit.scale, y: fit.top + (activity.y ?? 0) * fit.scale };
  });
  readonly listPlace = computed(() => {
    const list = this.list();
    return list ? placeList(list.rect, this.fit(), this.box()) : null;
  });

  /** At the last press, which is what opened the menu, and inside the view. */
  readonly menuPlace = computed(() => {
    const at = this.keysAt();
    const box = this.box();
    return { left: Math.max(0, Math.min(at.x, box.width - 170)), top: Math.max(0, Math.min(at.y, box.height - 80)) };
  });

  private readonly clicks = new ClickCounter();
  /** The finger on the page: a tap until it moves, then a scroll. */
  private finger: { id: number; x: number; y: number; scrolling: boolean } | null = null;
  private readonly keysDown = new Map<string, Extract<BrowserMessage, { type: 'key' }>>();
  /** Moves and wheel turns gathered until the next frame, so a fast mouse doesn't flood the connection. */
  private pendingMove: BrowserMessage | null = null;
  private pendingWheel: { x: number; y: number; dx: number; dy: number; modifiers: number } | null = null;
  private frame = 0;
  private escapeTimer: ReturnType<typeof setTimeout> | null = null;
  /** What the input method has written so far that the page already has. */
  composed = '';

  constructor() {
    let seen: string | undefined;
    effect(onCleanup => {
      const at = this.activity()?.at;
      if (!at || at === seen) return;
      // What was already done when the view opened isn't news.
      const first = seen === undefined;
      seen = at;
      if (first) return;
      untracked(() => this.pointerShown.set(true));
      const timer = setTimeout(() => this.pointerShown.set(false), POINTER_MS);
      onCleanup(() => clearTimeout(timer));
    });
    effect(() => {
      const list = this.choicesRef()?.nativeElement;
      list?.querySelector<HTMLElement>('button:not([disabled])')?.focus({ preventScroll: true });
    });
    const destroy = inject(DestroyRef);
    afterNextRender(() => {
      const element = this.boxRef().nativeElement;
      const measure = () => {
        const size = { width: element.clientWidth, height: element.clientHeight };
        if (!size.width || !size.height) return;
        this.box.set(size);
        this.resized.emit(size);
      };
      measure();
      this.keysRef().nativeElement.value = SENTINEL;
      if (typeof ResizeObserver === 'undefined') return;
      let timer: ReturnType<typeof setTimeout> | undefined;
      const observer = new ResizeObserver(() => {
        clearTimeout(timer);
        timer = setTimeout(measure, 120);
      });
      observer.observe(element);
      destroy.onDestroy(() => {
        clearTimeout(timer);
        observer.disconnect();
      });
    });
    destroy.onDestroy(() => {
      if (this.frame) this.document.defaultView?.cancelAnimationFrame(this.frame);
      if (this.escapeTimer) clearTimeout(this.escapeTimer);
    });
  }

  async draw(picture: Blob): Promise<void> {
    const bitmap = await createImageBitmap(picture);
    const canvas = this.canvasRef().nativeElement;
    if (canvas.width !== bitmap.width || canvas.height !== bitmap.height) {
      canvas.width = bitmap.width;
      canvas.height = bitmap.height;
      this.page.set({ width: bitmap.width, height: bitmap.height });
    }
    canvas.getContext('2d')?.drawImage(bitmap, 0, 0);
    bitmap.close();
  }

  /** Sends keys to the page from now on, which on a phone shows the keyboard. */
  focusPage(): void {
    this.keysRef().nativeElement.focus({ preventScroll: true });
  }

  toggleKeyboard(): void {
    if (this.focused()) this.keysRef().nativeElement.blur();
    else this.focusPage();
  }

  // Pointer.

  onPointerDown(event: PointerEvent): void {
    if (this.list() || this.menu()) this.listClosed.emit();
    const at = this.pointOf(event);
    if (!at) return;
    this.keysAt.set(this.inBox(event));
    if (event.pointerType === 'touch') {
      if (event.isPrimary) this.finger = { id: event.pointerId, x: event.clientX, y: event.clientY, scrolling: false };
      return;
    }
    this.focusPage();
    this.capture(event);
    const count = this.clicks.press(event.clientX, event.clientY, event.timeStamp);
    this.flush();
    this.mouse('down', at, event, count);
  }

  onPointerMove(event: PointerEvent): void {
    if (event.pointerType === 'touch') {
      this.dragFinger(event);
      return;
    }
    const at = this.pointOf(event, event.buttons !== 0);
    if (!at) return;
    this.pendingMove = { type: 'mouse', event: 'move', ...at, buttons: event.buttons, modifiers: modifierBits(event, this.mac) };
    this.schedule();
  }

  onPointerUp(event: PointerEvent): void {
    if (event.pointerType === 'touch') {
      const finger = this.finger;
      if (finger?.id !== event.pointerId) return;
      this.finger = null;
      const at = this.pointOf(event);
      if (finger.scrolling || !at) return;
      const count = this.clicks.press(event.clientX, event.clientY, event.timeStamp);
      this.message.emit({ type: 'mouse', event: 'move', ...at, buttons: 0, modifiers: 0 });
      this.message.emit({ type: 'mouse', event: 'down', ...at, button: 'left', buttons: 1, click_count: count, modifiers: 0 });
      this.message.emit({ type: 'mouse', event: 'up', ...at, button: 'left', buttons: 0, click_count: count, modifiers: 0 });
      return;
    }
    const at = this.pointOf(event, true);
    if (!at) return;
    this.flush();
    this.mouse('up', at, event, this.clicks.count);
  }

  onPointerCancel(event: PointerEvent): void {
    if (this.finger?.id === event.pointerId) this.finger = null;
  }

  onWheel(event: WheelEvent): void {
    if (event.ctrlKey) return; // Zooms the app, as everywhere else in it.
    const at = this.pointOf(event);
    if (!at) return;
    event.preventDefault();
    const { dx, dy } = wheelPixels(event, this.page().height);
    this.scroll(at, dx, dy, modifierBits(event, this.mac));
  }

  private dragFinger(event: PointerEvent): void {
    const finger = this.finger;
    if (finger?.id !== event.pointerId) return;
    const dx = finger.x - event.clientX;
    const dy = finger.y - event.clientY;
    if (!finger.scrolling && Math.hypot(dx, dy) < TAP_PX) return;
    finger.scrolling = true;
    finger.x = event.clientX;
    finger.y = event.clientY;
    const at = this.pointOf(event, true);
    const scale = this.fit().scale;
    if (at) this.scroll(at, dx / scale, dy / scale, 0);
  }

  private scroll(at: { x: number; y: number }, dx: number, dy: number, modifiers: number): void {
    const sum = this.pendingWheel;
    this.pendingWheel = { ...at, dx: (sum?.dx ?? 0) + dx, dy: (sum?.dy ?? 0) + dy, modifiers };
    this.schedule();
  }

  private mouse(kind: 'down' | 'up', at: { x: number; y: number }, event: PointerEvent, count: number): void {
    const button = BUTTONS[event.button];
    if (!button) return;
    const modifiers = modifierBits(event, this.mac);
    this.message.emit({ type: 'mouse', event: kind, ...at, button, buttons: event.buttons, click_count: count, modifiers });
  }

  private schedule(): void {
    if (this.frame) return;
    this.frame = this.document.defaultView?.requestAnimationFrame(() => this.flush()) ?? 0;
  }

  /** Sends what was gathered, so a press never overtakes the move before it. */
  private flush(): void {
    if (this.frame) this.document.defaultView?.cancelAnimationFrame(this.frame);
    this.frame = 0;
    const move = this.pendingMove;
    const wheel = this.pendingWheel;
    this.pendingMove = this.pendingWheel = null;
    if (move) this.message.emit(move);
    if (wheel) this.message.emit({ type: 'mouse', event: 'wheel', ...wheel });
  }

  private capture(event: PointerEvent): void {
    try {
      this.boxRef().nativeElement.setPointerCapture(event.pointerId);
    } catch {
      // The pointer is already gone; there is nothing to hold on to.
    }
  }

  private inBox(event: MouseEvent): { x: number; y: number } {
    const rect = this.boxRef().nativeElement.getBoundingClientRect();
    return { x: event.clientX - rect.left, y: event.clientY - rect.top };
  }

  private pointOf(event: MouseEvent, clamp = false): { x: number; y: number } | null {
    const { x, y } = this.inBox(event);
    return toPagePoint(this.fit(), x, y, { clamp });
  }

  // Keyboard.

  onFocus(): void {
    this.focused.set(true);
  }

  onBlur(): void {
    this.focused.set(false);
    this.stopLeaving();
    for (const key of this.keysDown.values()) this.message.emit({ ...key, event: 'up', text: undefined });
    this.keysDown.clear();
  }

  onKeydown(event: KeyboardEvent): void {
    if (event.key === 'Escape' && !event.isComposing) {
      event.preventDefault();
      event.stopPropagation();
      if (this.leaving()) {
        this.stopLeaving();
        this.leave.emit();
        return;
      }
      this.leaving.set(true);
      this.escapeTimer = setTimeout(() => this.leaving.set(false), ESCAPE_MS);
    } else {
      this.stopLeaving();
    }
    if (event.altKey && !event.ctrlKey && !this.mac && (event.key === 'ArrowLeft' || event.key === 'ArrowRight')) {
      this.take(event);
      this.message.emit({ type: event.key === 'ArrowLeft' ? 'back' : 'forward' });
      return;
    }
    const message = keyMessage(event, this.mac);
    if (!message) {
      // Paste must still reach this field, but none of its keys are the app's shortcuts.
      if (!event.altKey) event.stopPropagation();
      return;
    }
    this.take(event);
    if (message === 'copy') {
      this.message.emit({ type: 'copy' });
      return;
    }
    // Copied first: the page then deletes it.
    if (message.key === 'x' && !message.text) this.message.emit({ type: 'copy' });
    this.keysDown.set(event.code || event.key, message);
    this.message.emit(message);
  }

  onKeyup(event: KeyboardEvent): void {
    const id = event.code || event.key;
    const down = this.keysDown.get(id);
    if (!down) return;
    this.keysDown.delete(id);
    this.take(event);
    this.message.emit({ ...down, event: 'up', text: undefined });
  }

  /** What an on-screen keyboard does arrives as edits, not keys. */
  onBeforeInput(event: Event): void {
    const edit = event as InputEvent;
    if (edit.isComposing || edit.inputType === 'insertCompositionText') return;
    edit.preventDefault();
    switch (edit.inputType) {
      case 'insertText':
        if (edit.data) this.message.emit({ type: 'text', text: edit.data });
        break;
      case 'insertLineBreak':
      case 'insertParagraph':
        for (const key of pressKey('Enter')) this.message.emit(key);
        break;
      case 'deleteContentBackward':
      case 'deleteWordBackward':
        for (const key of pressKey('Backspace')) this.message.emit(key);
        break;
    }
  }

  onComposition(text: string): void {
    // On a phone every word is composed, so the page follows letter by letter. Elsewhere it is an
    // input method picking characters, and only the result matters.
    if (!this.touchScreen()) return;
    this.followComposition(text);
  }

  onCompositionEnd(text: string): void {
    this.followComposition(text);
    this.composed = '';
    this.keysRef().nativeElement.value = SENTINEL;
  }

  private followComposition(text: string): void {
    const { remove, add } = compositionChange(this.composed, text);
    this.composed = text;
    for (let i = 0; i < remove; i++) for (const key of pressKey('Backspace')) this.message.emit(key);
    if (add) this.message.emit({ type: 'text', text: add });
  }

  onPaste(event: ClipboardEvent): void {
    event.preventDefault();
    const text = event.clipboardData?.getData('text/plain') ?? '';
    if (!text) return;
    if (text.length > PASTE_MAX_CHARS) {
      this.notice.emit('That’s too much text to paste at once.');
      return;
    }
    this.message.emit({ type: 'text', text });
  }

  private take(event: Event): void {
    event.preventDefault();
    event.stopPropagation();
  }

  private stopLeaving(): void {
    if (this.escapeTimer) clearTimeout(this.escapeTimer);
    this.escapeTimer = null;
    this.leaving.set(false);
  }

  private touchScreen(): boolean {
    return !!this.document.defaultView?.matchMedia?.('(pointer: coarse)').matches;
  }

  // A drop-down's choices.

  pick(index: number): void {
    this.chosen.emit(index);
    if (!this.touchScreen()) this.focusPage(); // On a phone it would bring up the keyboard.
  }

  copy(text: string): void {
    this.copied.emit(text);
    this.listClosed.emit();
    this.focusPage();
  }

  onListKey(event: KeyboardEvent): void {
    const step = { ArrowDown: 1, ArrowUp: -1 }[event.key];
    if (step) {
      const buttons = Array.from(this.choicesRef()?.nativeElement.querySelectorAll<HTMLElement>('button:not([disabled])') ?? []);
      const at = buttons.indexOf(this.document.activeElement as HTMLElement);
      buttons[Math.min(buttons.length - 1, Math.max(0, at + step))]?.focus();
      this.take(event);
    } else if (event.key === 'Escape' || event.key === 'Tab') {
      this.take(event);
      this.listClosed.emit();
      this.focusPage();
    }
  }
}
