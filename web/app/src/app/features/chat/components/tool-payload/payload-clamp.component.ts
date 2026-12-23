import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  ElementRef,
  afterNextRender,
  afterRenderEffect,
  inject,
  input,
  signal,
  viewChild,
} from '@angular/core';

/**
 * Caps the height of long content, with a fade and "Show all". It never scrolls inside itself, so
 * it cannot trap a swipe through the chat; opened, the content is simply its full height.
 */
@Component({
  selector: 'app-payload-clamp',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <div
      #box
      class="clamp"
      [class.clamp--capped]="capped() && !opened()"
      [class.clamp--fade]="overflows() && capped() && !opened()"
      (scroll)="opened.set(true)"
    >
      <div #content><ng-content /></div>
    </div>
    @if (capped() && overflows()) {
      <button type="button" class="clamp__toggle" [attr.aria-expanded]="opened()" (click)="opened.set(!opened())">
        {{ opened() ? 'Show less' : 'Show all' }}<span class="sr-only"> of the {{ label() }}</span>
      </button>
    }
  `,
  styles: [
    `
      :host {
        display: block;
        min-width: 0;
      }

      .clamp--capped {
        max-height: var(--payload-clamp-height, 20rem);
        overflow: hidden;
      }

      .clamp--fade {
        mask-image: linear-gradient(to bottom, #000 calc(100% - 3.5rem), transparent);
      }

      .clamp__toggle {
        color: var(--text-primary);
        font-size: var(--text-xs);
        font-weight: 500;
        min-height: 1.75rem;
      }

      .clamp__toggle:hover {
        text-decoration: underline;
        text-underline-offset: 2px;
      }

      @media (pointer: coarse) {
        .clamp__toggle {
          min-height: 2.25rem;
        }
      }
    `,
  ],
})
export class PayloadClampComponent {
  readonly capped = input(true);
  /** What is cut short, for the toggle's accessible name: "Show all of the result". */
  readonly label = input('text');
  /** Also set when the browser scrolls the hidden part into view, for a focused link or a page search. */
  readonly opened = signal(false);
  readonly overflows = signal(false);

  private readonly box = viewChild.required<ElementRef<HTMLElement>>('box');
  private readonly content = viewChild.required<ElementRef<HTMLElement>>('content');

  constructor() {
    const destroyRef = inject(DestroyRef);
    afterNextRender(() => {
      if (typeof ResizeObserver === 'undefined') return;
      const observer = new ResizeObserver(() => this.measure());
      observer.observe(this.content().nativeElement);
      destroyRef.onDestroy(() => observer.disconnect());
    });
    // A live result can shrink while it is open, which measure() ignores: look again on closing.
    afterRenderEffect(() => {
      if (!this.opened()) this.measure();
    });
  }

  private measure(): void {
    // Opened, the box is as tall as the content and says nothing about the cap: keep the last answer.
    if (this.opened()) return;
    this.overflows.set(this.content().nativeElement.offsetHeight > this.box().nativeElement.clientHeight + 1);
  }
}
