import { ChangeDetectionStrategy, Component, computed, input, output, viewChildren } from '@angular/core';

import { MemoryCardVm } from '../helpers/memory-vm.helpers';
import { MemoryCardComponent } from './memory-card.component';
import { MemoryPersonalityOption } from './memory-form.component';

@Component({
  selector: 'app-memory-card-grid',
  standalone: true,
  imports: [MemoryCardComponent],
  templateUrl: './memory-card-grid.component.html',
  styleUrl: './memory-card-grid.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class MemoryCardGridComponent {
  readonly memories = input<MemoryCardVm[]>([]);
  readonly personalities = input<MemoryPersonalityOption[]>([]);
  readonly selectedIds = input<string[]>([]);
  readonly focusedId = input<string | null>(null);
  readonly isArchivedView = input(false);
  readonly readOnly = input(false);
  readonly pinUpdatingId = input<string | null>(null);
  readonly savingId = input<string | null>(null);
  readonly loading = input(false);
  readonly error = input<string | null>(null);
  readonly totalPages = input(1);
  readonly page = input(1);

  readonly toggleSelect = output<string>();
  readonly focus = output<string>();
  readonly save = output<{ id: string; content: string }>();
  readonly pinChange = output<{ id: string; pinnedPersonalityId: string | null }>();
  readonly starChange = output<{ id: string; starred: boolean }>();
  readonly move = output<string>();
  readonly archive = output<string>();
  readonly delete = output<string>();
  readonly pageChange = output<number>();

  private readonly cards = viewChildren(MemoryCardComponent);
  /** While a card is being edited, a reload keeps the cards on screen: replacing them would drop the typed text. */
  readonly showLoading = computed(() => this.loading() && !this.cards().some(card => card.editing()));

  /** Closes a memory's inline editor, once its text is stored. */
  closeEditor(id: string): void {
    this.cards()
      .find(card => card.memory().id === id)
      ?.cancelEdit();
  }

  isSelected(id: string): boolean {
    return this.selectedIds().includes(id);
  }
}
