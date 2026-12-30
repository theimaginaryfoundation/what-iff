import { booleanAttribute, ChangeDetectionStrategy, Component, computed, input, output, signal } from '@angular/core';

import { TooltipDirective } from '../../../shared/ui/tooltip/tooltip.directive';
import { CompactionMemoryRow } from '../helpers/compaction-event.helpers';

/** The memories one checkpoint saved or changed: the compaction log's list, and the chat's checkpoint marker's. */
@Component({
  selector: 'app-compaction-memory-list',
  standalone: true,
  imports: [TooltipDirective],
  template: `
    <ul class="merge-list" [class.merge-list--compact]="compact()" role="list">
      @for (row of shown(); track row.key) {
        <li class="merge-item">
          <div class="merge-item__head">
            <span class="merge-item__type merge-item__type--{{ row.type ?? 'created' }}" [uiTooltip]="row.badgeHint ?? ''">{{
              row.badge
            }}</span>
            @if (row.folded) {
              <span class="merge-item__count" [uiTooltip]="row.folded + ' memories folded into one'">{{ row.folded }}×</span>
            }
            @if (row.undone) {
              <span class="merge-item__reverted" uiTooltip="This event was undone and no longer applies">Undone</span>
            }
            @if (row.memoryId; as id) {
              <button type="button" class="merge-item__link" (click)="openMemory.emit(id)">View memory</button>
            }
          </div>
          <p class="merge-item__content">{{ row.content }}</p>
        </li>
      }
    </ul>
    @if (hiddenCount(); as count) {
      <button type="button" class="merge-list__more" (click)="showAll.set(true)">Show {{ count }} more</button>
    }
  `,
  styleUrl: './compaction-memory-list.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CompactionMemoryListComponent {
  readonly rows = input.required<readonly CompactionMemoryRow[]>();
  /** Rows shown before "Show more"; 0 shows them all. */
  readonly limit = input(0);
  /** Plain rows with dividers instead of cards, for a list inside a card. */
  readonly compact = input(false, { transform: booleanAttribute });
  readonly openMemory = output<string>();

  readonly showAll = signal(false);
  readonly shown = computed(() => (this.limit() && !this.showAll() ? this.rows().slice(0, this.limit()) : this.rows()));
  readonly hiddenCount = computed(() => this.rows().length - this.shown().length);
}
