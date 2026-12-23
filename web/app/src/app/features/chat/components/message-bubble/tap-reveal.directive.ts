import { DOCUMENT } from '@angular/common';
import { Directive, ElementRef, effect, inject, input, signal } from '@angular/core';

/** Anything a tap should reach on its own, rather than also revealing the message's actions. */
const INTERACTIVE = 'a, button, input, textarea, select, summary, label, [role="button"], app-message-actions';

/**
 * On a touch screen there is no hover to reveal a message's action row, so a tap on the message
 * shows it, and a tap anywhere else hides it again. With a mouse this does nothing: hover and focus
 * reveal the row there. Adds `is-revealed` to its element while the row should show.
 */
@Directive({
  selector: '[appTapReveal]',
  standalone: true,
  host: { '[class.is-revealed]': 'shown()', '(click)': 'onClick($event)' },
})
export class TapRevealDirective {
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef).nativeElement;
  private readonly view = inject(DOCUMENT).defaultView;

  /** Turn it off for a message with nothing to act on yet, such as a reply still being composed. */
  readonly appTapReveal = input<boolean | ''>(true);
  readonly shown = signal(false);

  constructor() {
    effect(onCleanup => {
      if (!this.shown()) return;
      const hideOnOutsidePress = (event: Event) => {
        if (!this.host.contains(event.target as Node)) this.shown.set(false);
      };
      const doc = this.host.ownerDocument;
      doc.addEventListener('pointerdown', hideOnOutsidePress);
      onCleanup(() => doc.removeEventListener('pointerdown', hideOnOutsidePress));
    });
  }

  onClick(event: MouseEvent): void {
    if (this.appTapReveal() === false || !this.view?.matchMedia('(hover: none)').matches) return;
    if ((event.target as Element | null)?.closest(INTERACTIVE)) return;
    // Selecting text to copy is not a tap on the message.
    if (this.view.getSelection()?.toString()) return;
    this.shown.update(shown => !shown);
  }
}
