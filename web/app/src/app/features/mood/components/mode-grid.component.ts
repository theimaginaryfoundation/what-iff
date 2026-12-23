import { Component, input, output, ChangeDetectionStrategy } from '@angular/core';

import { ModeCardComponent } from './mode-card.component';
import { MarketplaceBrowseLinkComponent } from '../../../extensions/marketplace-browse-link.component';
import { ButtonComponent } from '../../../shared/ui/button/button.component';
import { ModeCardVm, ModePersonalityVm } from '../helpers/mode-vm.helpers';

@Component({
  selector: 'app-mode-grid',
  standalone: true,
  imports: [ButtonComponent, ModeCardComponent, MarketplaceBrowseLinkComponent],
  templateUrl: './mode-grid.component.html',
  changeDetection: ChangeDetectionStrategy.Eager,
  styleUrls: ['./mode-grid.component.scss'],
})
export class ModeGridComponent {
  cards = input.required<ModeCardVm[]>();
  isLoading = input.required<boolean>();
  emptyText = input.required<string>();
  /** Shown instead of the cards when the modes could not be loaded. */
  errorText = input<string | null>(null);

  associationPickerMoodId = input.required<string | null>();
  associationPickerQuery = input.required<string>();
  associationDropdownOpen = input.required<boolean>();
  associationOptionsByMoodId = input.required<Record<string, ModePersonalityVm[]>>();

  retry = output<void>();
  editMode = output<string>();
  deleteMode = output<{ moodId: string; event: Event }>();
  removeAssociation = output<{ moodId: string; personalityId: string; event: Event }>();
  openAssociationPicker = output<{ moodId: string; event: Event }>();
  associationQueryChange = output<string>();
  openAssociationDropdown = output<void>();
  closeAssociationDropdown = output<void>();
  addAssociation = output<{ moodId: string; personalityId: string }>();
  closeAssociationPicker = output<void>();
}
