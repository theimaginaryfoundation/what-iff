import { DatePipe } from '@angular/common';
import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';
import { RouterLink } from '@angular/router';

import { MemoryMergeEvent } from '../../../core/models/memory.model';
import {
  associationLabel,
  levelDescription,
  MOVE_ACTION_HINT,
  MemoryCardVm,
  mergeTypeDescription,
  mergeTypeLabel,
  VERIFIED_HINT,
} from '../helpers/memory-vm.helpers';
import { MemoryPersonalityOption } from './memory-form.component';
import { MemoryProvenanceBadgeComponent } from './memory-provenance-badge.component';
import { ButtonComponent } from '../../../shared/ui/button/button.component';
import { StarIconComponent } from '../../../shared/ui/icons/icons';
import { TooltipDirective } from '../../../shared/ui/tooltip/tooltip.directive';
import { EntityLinkTextComponent } from '../../../shared/ui/entity-link-text/entity-link-text.component';
import { HelpHintComponent } from '../../../shared/ui/help-hint/help-hint.component';
import { PersonaAccentScopeComponent } from '../../personality/picker/persona-accent-scope.component';
import { PersonaCoverComponent } from '../../personality/picker/persona-cover.component';

@Component({
  selector: 'app-memory-focus-panel',
  standalone: true,
  imports: [
    DatePipe,
    EntityLinkTextComponent,
    RouterLink,
    MemoryProvenanceBadgeComponent,
    StarIconComponent,
    TooltipDirective,
    ButtonComponent,
    HelpHintComponent,
    PersonaAccentScopeComponent,
    PersonaCoverComponent,
  ],
  templateUrl: './memory-focus-panel.component.html',
  styleUrl: './memory-focus-panel.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class MemoryFocusPanelComponent {
  readonly memory = input.required<MemoryCardVm>();
  readonly personalities = input<MemoryPersonalityOption[]>([]);
  readonly mergeEvents = input<MemoryMergeEvent[]>([]);
  readonly mergeEventsLoading = input(false);
  readonly mergeEventsError = input(false);
  readonly isArchivedView = input(false);
  readonly readOnly = input(false);
  /** When false, hide the panel's own close control (e.g. modal chrome provides one). */
  readonly showCloseButton = input(true);

  readonly retryMergeEvents = output<void>();
  readonly close = output<void>();
  readonly edit = output<string>();
  readonly move = output<string>();
  readonly archive = output<string>();
  readonly delete = output<string>();
  readonly starChange = output<{ id: string; starred: boolean }>();

  readonly association = computed(() => associationLabel(this.memory()));
  readonly pinnedPersonality = computed(() => {
    const id = this.memory().pinnedPersonalityId;
    if (!id) return null;
    return this.personalities().find(p => p.id === id) ?? null;
  });
  readonly relatedMergeEvents = computed(() => {
    const id = this.memory().id;
    return this.mergeEvents().filter(event => event.survivor_memory_id === id && !event.reverted_at);
  });
  readonly mergedFromIds = computed(() => this.memory().mergedFromIds);

  readonly mergeTypeLabel = mergeTypeLabel;
  readonly mergeTypeDescription = mergeTypeDescription;
  readonly verifiedHint = VERIFIED_HINT;
  readonly levelHint = computed(() => levelDescription(this.memory().level));
  readonly moveHint = MOVE_ACTION_HINT;
  /** The thread a global/personality memory came from (its provenance); a thread memory's is its scope chip. */
  readonly sourceThreadName = computed(() => (this.memory().level === 'thread' ? null : this.memory().chatName));

  sourceCount(event: MemoryMergeEvent): number {
    const fromMembers = event.source_members?.length ?? 0;
    if (fromMembers > 0) return fromMembers;
    return Math.max(event.duplicates_folded + 1, 0);
  }
}
