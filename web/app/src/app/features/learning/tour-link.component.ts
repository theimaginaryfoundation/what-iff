import { ChangeDetectionStrategy, Component, Injector, inject, input } from '@angular/core';

import { LearningService } from './learning.service';
import { inSampleSpace } from './sample-space/visit';

/** A quiet link that starts the first tour, for the places a newcomer lands. */
@Component({
  selector: 'app-tour-link',
  standalone: true,
  template: `
    @if (!touring) {
      <button type="button" data-testid="tour-link" (click)="start()">{{ label() }}</button>
    }
  `,
  styles: `
    button {
      padding: 0.25rem 0;
      border: none;
      background: none;
      color: var(--accent);
      font-size: var(--text-sm);
      font-weight: 600;
      text-align: left;
      text-decoration: underline;
      text-underline-offset: 2px;
      cursor: pointer;
    }

    button:focus-visible {
      outline: 2px solid var(--focus-ring);
      outline-offset: 2px;
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class TourLinkComponent {
  readonly label = input('New here? Take the two-minute tour');
  protected readonly touring = inSampleSpace();
  private readonly injector = inject(Injector);

  start(): void {
    void this.injector.get(LearningService).startFirst();
  }
}
