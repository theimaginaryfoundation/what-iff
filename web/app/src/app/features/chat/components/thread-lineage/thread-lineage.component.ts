import { ChangeDetectionStrategy, Component, input } from '@angular/core';
import { RouterLink } from '@angular/router';

import { ForkIconComponent } from '../../../../shared/ui/icons/icons';
import { ThreadLineage } from '../../thread-actions';

/** One line under the title, on a branch: the thread it branched from. */
@Component({
  selector: 'app-thread-lineage',
  standalone: true,
  imports: [ForkIconComponent, RouterLink],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    @if (lineage().parent; as parent) {
      <nav class="lineage" aria-label="Branched thread">
        <ui-fork-icon [size]="13" />
        <span>
          Branched from
          @if (parent.deleted) {
            a deleted thread
          } @else {
            <a [routerLink]="['/chat', parent.id]">{{ parent.name }}</a>
          }
        </span>
      </nav>
    }
  `,
  styles: `
    .lineage {
      align-items: center;
      border-bottom: 1px solid var(--color-border-base);
      color: var(--color-text-secondary);
      display: flex;
      font-size: 0.75rem;
      gap: 0.5rem;
      padding: 0.375rem 1rem;
    }
    a {
      color: var(--color-accent);
      overflow-wrap: anywhere;
      text-decoration: underline;
    }
  `,
})
export class ThreadLineageComponent {
  readonly lineage = input.required<ThreadLineage>();
}
