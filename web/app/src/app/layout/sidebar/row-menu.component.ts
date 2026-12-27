import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  ElementRef,
  Injector,
  TemplateRef,
  afterNextRender,
  contentChild,
  inject,
  input,
  output,
  signal,
  viewChild,
} from '@angular/core';
import { NgTemplateOutlet } from '@angular/common';

import { MoreVerticalIconComponent } from '../../shared/ui/icons/icons';

/** Space between the button and its menu, and between the menu and the edge of the window, in px. */
const GAP = 4;
const EDGE = 8;
const MIN_HEIGHT = 120;

/** One entry of an {@link RowMenuComponent}. Choosing it closes the menu. */
@Component({
  selector: 'button[appRowMenuItem]',
  standalone: true,
  template: '<ng-content />',
  styles: `
    :host {
      align-items: center;
      background: transparent;
      border: 0;
      border-radius: 5px;
      color: var(--text-secondary);
      cursor: pointer;
      display: flex;
      font-size: var(--text-xs);
      gap: 8px;
      padding: 6px 8px;
      text-align: left;
    }
    :host(:hover) {
      background: var(--accent-bg);
    }
    :host(:focus-visible) {
      outline: 2px solid var(--accent);
      outline-offset: 1px;
    }
  `,
  host: { type: 'button', role: 'menuitem', tabindex: '-1' },
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class RowMenuItemComponent {}

/**
 * The "⋮" button on a sidebar row and the small menu it opens: placing, listeners, keyboard and focus.
 * The entries are the caller's, in an `<ng-template>` so that a closed menu costs nothing:
 *
 *     <app-row-menu label="Actions for Trip" triggerTestId="trip-menu">
 *       <ng-template><button appRowMenuItem (click)="archive()">Archive</button></ng-template>
 *     </app-row-menu>
 *
 * The parent supplies the positioned row and decides when the button shows.
 */
@Component({
  selector: 'app-row-menu',
  standalone: true,
  imports: [MoreVerticalIconComponent, NgTemplateOutlet],
  template: `
    <button
      #trigger
      type="button"
      class="menu__trigger"
      [class.menu__trigger--open]="open()"
      aria-haspopup="menu"
      [attr.aria-expanded]="open()"
      [attr.aria-label]="label()"
      [attr.data-testid]="triggerTestId()"
      (click)="toggle($event)"
      (keydown.escape)="closeAndRefocus($event)"
      (keydown.arrowDown)="openFromKey($event)"
    >
      <ui-more-vertical-icon [size]="14" />
    </button>
    @if (open()) {
      <div
        #panel
        class="menu__panel"
        [style.top.px]="pos().top"
        [style.right.px]="pos().right"
        [style.max-height.px]="pos().maxHeight"
        role="menu"
        [attr.aria-label]="label()"
        (keydown)="onMenuKey($event)"
        (click)="onPanelClick($event)"
      >
        <ng-container [ngTemplateOutlet]="items()" />
      </div>
    }
  `,
  styles: `
    :host {
      position: relative;
      display: inline-flex;
    }
    /* A 24x24 hit area (WCAG 2.5.8) whose box is invisible except while focused or open: the
       row shows only the dots (hover just brightens them), and the target stays comfortably clickable. */
    .menu__trigger {
      align-items: center;
      background: transparent;
      border: 1px solid transparent;
      border-radius: 6px;
      color: var(--text-secondary);
      cursor: pointer;
      display: inline-flex;
      height: 24px;
      justify-content: center;
      width: 24px;
    }
    .menu__trigger:hover {
      color: var(--text-primary, currentColor);
    }
    .menu__trigger:focus-visible,
    .menu__trigger--open {
      background: var(--bg-base);
      color: var(--text-primary, currentColor);
      border-color: var(--accent);
    }
    .menu__trigger:focus-visible {
      outline: 2px solid var(--accent);
      outline-offset: 1px;
    }
    .menu__panel {
      background: var(--bg-base);
      border: 1px solid var(--border);
      border-radius: 8px;
      box-shadow: 0 6px 18px rgba(0, 0, 0, 0.35);
      display: grid;
      min-width: 150px;
      padding: 4px;
      /* Fixed and above every other layer, so no row, panel or scroll area can cover or clip it.
         Placed from the button's position when it opens (see settle()). */
      overflow-y: auto;
      position: fixed;
      z-index: 1300;
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class RowMenuComponent {
  /** Accessible name of the button and of its menu, e.g. "Actions for Trip". */
  readonly label = input.required<string>();
  readonly triggerTestId = input.required<string>();
  /** Lets the row keep the button visible while the menu is open. */
  readonly openChange = output<boolean>();

  protected readonly items = contentChild.required(TemplateRef);
  readonly open = signal(false);
  /** Where the open menu sits, in viewport pixels: under the button, or above it when there is no room below. */
  protected readonly pos = signal<{ top: number; right: number; maxHeight: number }>({ top: 0, right: 0, maxHeight: 400 });

  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
  private readonly injector = inject(Injector);
  private readonly trigger = viewChild.required<ElementRef<HTMLElement>>('trigger');
  private readonly panel = viewChild<ElementRef<HTMLElement>>('panel');

  /** Removes the window and document listeners; set only while the menu is open. */
  private unlisten: (() => void) | null = null;

  constructor() {
    inject(DestroyRef).onDestroy(() => this.stopListening());
  }

  /**
   * While open: a click outside closes the menu, and so does a scroll or resize, because the menu is
   * fixed to the viewport and would be left behind. Every sidebar row has a menu, so nothing is
   * registered while closed.
   */
  private startListening(): void {
    if (this.unlisten) return;
    const doc = this.host.nativeElement.ownerDocument;
    const win = doc.defaultView;
    const outside = (event: Event) => {
      if (!(event.target instanceof Node) || !this.host.nativeElement.contains(event.target)) this.close();
    };
    doc.addEventListener('click', outside, true);
    win?.addEventListener('resize', outside);
    win?.addEventListener('scroll', outside, true);
    this.unlisten = () => {
      doc.removeEventListener('click', outside, true);
      win?.removeEventListener('resize', outside);
      win?.removeEventListener('scroll', outside, true);
    };
  }

  private stopListening(): void {
    this.unlisten?.();
    this.unlisten = null;
  }

  protected toggle(event: Event): void {
    event.stopPropagation();
    const next = !this.open();
    this.set(next);
    if (next) this.focusFirstItem();
  }

  /** ArrowDown on the closed button opens the menu, as in the menu-button pattern. */
  protected openFromKey(event: Event): void {
    event.preventDefault();
    if (!this.open()) {
      this.set(true);
      this.focusFirstItem();
    }
  }

  close(): void {
    if (this.open()) this.set(false);
  }

  /** For an entry that leaves its row in place, or opens a dialog that gives focus back when it closes. */
  closeAndRefocus(event?: Event): void {
    event?.stopPropagation();
    if (!this.open()) return;
    this.set(false);
    this.trigger().nativeElement.focus();
  }

  /** Runs after the entry's own handler, which may have closed the menu already. */
  protected onPanelClick(event: Event): void {
    event.stopPropagation();
    if (event.target instanceof Element && event.target.closest('[role="menuitem"]')) this.close();
  }

  /**
   * Menu-button pattern (WAI-ARIA APG): items are out of the tab order (roving focus, `tabindex="-1"`);
   * arrow keys, Home/End move between them; Escape closes and returns to the button. Tab closes and
   * also returns to the button, without preventing the default, so the browser moves on from there.
   */
  protected onMenuKey(event: KeyboardEvent): void {
    const items = this.itemElements();
    if (!items.length) return;
    const at = items.indexOf(this.host.nativeElement.ownerDocument.activeElement as HTMLElement);
    switch (event.key) {
      case 'ArrowDown':
        items[(at + 1) % items.length]?.focus();
        break;
      case 'ArrowUp':
        items[(at - 1 + items.length) % items.length]?.focus();
        break;
      case 'Home':
        items[0]?.focus();
        break;
      case 'End':
        items[items.length - 1]?.focus();
        break;
      case 'Escape':
        this.closeAndRefocus(event);
        break;
      case 'Tab':
        this.set(false);
        this.trigger().nativeElement.focus();
        return;
      default:
        return;
    }
    event.preventDefault();
  }

  private itemElements(): HTMLElement[] {
    return Array.from(this.host.nativeElement.querySelectorAll<HTMLElement>('[role="menuitem"]'));
  }

  private focusFirstItem(): void {
    // The menu may not be in its final place yet; scrolling to it would also close it.
    afterNextRender(() => this.itemElements()[0]?.focus({ preventScroll: true }), { injector: this.injector });
  }

  /** Where the button is in the window, and how much room there is for a menu under and over it. */
  private measureTrigger(): { rect: DOMRect; below: number; above: number; width: number } | null {
    const win = this.host.nativeElement.ownerDocument.defaultView;
    if (!win) return null;
    const rect = this.trigger().nativeElement.getBoundingClientRect();
    return { rect, below: win.innerHeight - rect.bottom - GAP - EDGE, above: rect.top - GAP - EDGE, width: win.innerWidth };
  }

  /** A first position, with all the height there is, so that settle() can measure what the entries need. */
  private place(): void {
    const at = this.measureTrigger();
    if (!at) return;
    this.pos.set({
      top: at.rect.bottom + GAP,
      right: Math.max(EDGE, at.width - at.rect.right),
      maxHeight: Math.max(MIN_HEIGHT, at.below, at.above),
    });
  }

  /**
   * Once drawn, puts the menu below the button, or above it when it doesn't fit below and there is more
   * room above. The offsets are corrected by where the menu really is: an ancestor with a transform (the
   * mobile sidebar drawer slides in with one) is the containing block of `position: fixed`, so they
   * count from the drawer and not from the window.
   */
  private settle(): void {
    const at = this.measureTrigger();
    const box = this.panel()?.nativeElement.getBoundingClientRect();
    if (!at || !box) return;
    const openUp = at.below < box.height && at.above > at.below;
    const maxHeight = Math.max(MIN_HEIGHT, openUp ? at.above : at.below);
    const top = openUp ? Math.max(EDGE, at.rect.top - GAP - Math.min(box.height, maxHeight)) : at.rect.bottom + GAP;
    const right = at.width - Math.max(EDGE, at.width - at.rect.right);
    this.pos.update(pos => ({ top: pos.top + top - box.top, right: pos.right + box.right - right, maxHeight }));
  }

  private set(value: boolean): void {
    if (value) {
      this.place();
      this.startListening();
    } else {
      this.stopListening();
    }
    this.open.set(value);
    if (value) afterNextRender(() => this.settle(), { injector: this.injector });
    this.openChange.emit(value);
  }
}
