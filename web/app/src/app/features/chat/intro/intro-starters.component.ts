import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';

import { ButtonComponent } from '../../../shared/ui/button/button.component';
import { TourLinkComponent } from '../../learning/tour-link.component';
import { StarterPrompt } from './intro-starters';

/**
 * A welcome line and one-tap starter prompts for an empty thread. Choosing one emits its prompt;
 * the page decides whether to send it or put it in the composer.
 */
@Component({
  selector: 'app-intro-starters',
  standalone: true,
  imports: [ButtonComponent, TourLinkComponent],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <section class="intro" aria-labelledby="intro-starters-heading">
      <h2 id="intro-starters-heading" class="intro__heading">{{ heading() }}</h2>
      <p class="intro__line">{{ welcomeLine() }}</p>
      <div class="intro__chips" role="group" aria-label="Ways to start">
        @for (starter of starters(); track starter.label) {
          <ui-button variant="secondary" size="sm" [disabled]="disabled()" (activate)="choose.emit(starter)">
            {{ starter.label }}
          </ui-button>
        }
      </div>
      @if (disabled() && disabledHint()) {
        <p class="intro__hint" role="note">{{ disabledHint() }}</p>
      }
      <app-tour-link />
    </section>
  `,
  styles: [
    `
      :host {
        display: block;
      }

      .intro {
        display: grid;
        gap: 0.75rem;
        justify-items: center;
        margin: 0 auto;
        max-width: 36rem;
        padding: 1.5rem 1rem;
        text-align: center;
      }

      .intro__heading {
        color: var(--text-primary);
        font-size: var(--text-lg);
        font-weight: 600;
        margin: 0;
      }

      .intro__line {
        color: var(--text-secondary);
        font-size: var(--text-sm);
        margin: 0;
      }

      .intro__chips {
        display: flex;
        flex-wrap: wrap;
        gap: 0.5rem;
        justify-content: center;
      }

      .intro__hint {
        color: var(--text-muted);
        font-size: var(--text-xs);
        margin: 0;
      }
    `,
  ],
})
export class IntroStartersComponent {
  readonly heading = input('Welcome!');
  readonly welcomeLine = input.required<string>();
  readonly starters = input.required<readonly StarterPrompt[]>();
  /** True while the account cannot send yet (e.g. it still needs a provider key). */
  readonly disabled = input(false);
  readonly disabledHint = input<string | null>(null);
  readonly choose = output<StarterPrompt>();
}
