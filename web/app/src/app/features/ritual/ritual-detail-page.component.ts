import { CommonModule, DatePipe } from '@angular/common';
import { ChangeDetectionStrategy, Component, inject, OnInit, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, Router } from '@angular/router';
import { forkJoin, of } from 'rxjs';
import { catchError, map } from 'rxjs/operators';

import { Ritual } from '../../core/models/ritual.model';
import { apiErrorMessage } from '../../core/utils/api-error.helpers';
import { loadAllPages } from '../../core/utils/load-all-pages';
import { ChatService } from '../../core/services/chat.service';
import { PersonalityService } from '../../core/services/personality.service';
import { listAllPersonalities } from '../../core/utils/list-all-personalities';
import { MCPServerService } from '../../core/services/mcp-server.service';
import { RitualService } from '../../core/services/ritual.service';
import { ConfirmationService } from '../../core/services/confirmation.service';
import { RitualFormComponent, RitualFormSave } from './components/ritual-form.component';
import { RitualSelectOption } from './components/ritual-filter-bar.component';
import { RitualAvailablePreviewComponent } from './components/ritual-available-preview.component';
import { EntityMarketplaceOutletComponent } from '../../extensions/entity-marketplace-outlet.component';

@Component({
  selector: 'app-ritual-detail-page',
  standalone: true,
  imports: [CommonModule, DatePipe, FormsModule, RitualFormComponent, RitualAvailablePreviewComponent, EntityMarketplaceOutletComponent],
  templateUrl: './ritual-detail-page.component.html',
  styleUrl: './ritual-detail-page.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class RitualDetailPageComponent implements OnInit {
  private readonly ritualService = inject(RitualService);
  private readonly personalityService = inject(PersonalityService);
  private readonly mcpServerService = inject(MCPServerService);
  private readonly chatService = inject(ChatService);
  private readonly confirmation = inject(ConfirmationService);
  private readonly route = inject(ActivatedRoute);
  private readonly router = inject(Router);

  readonly ritual = signal<Ritual | null>(null);
  readonly loading = signal(true);
  readonly saving = signal(false);
  readonly deleting = signal(false);
  readonly error = signal<string | null>(null);
  readonly personalities = signal<RitualSelectOption[]>([]);
  readonly mcpServers = signal<RitualSelectOption[]>([]);
  readonly chats = signal<RitualSelectOption[]>([]);
  readonly selectedChatId = signal('');

  ngOnInit(): void {
    this.loadSelectOptions();
    this.loadRitual(this.route.snapshot.paramMap.get('id') ?? '');
  }

  private loadSelectOptions(): void {
    forkJoin({
      personalities: listAllPersonalities(this.personalityService).pipe(catchError(() => of([]))),
      mcpServers: loadAllPages((page, limit) => this.mcpServerService.listMCPServers(page, limit)).pipe(catchError(() => of([]))),
      chats: this.chatService.listAllChats(200).pipe(
        map(result => result.chats),
        catchError(() => of([])),
      ),
    }).subscribe(result => {
      this.personalities.set(result.personalities.map(personality => ({ id: personality.id, label: personality.name })));
      this.mcpServers.set(result.mcpServers.map(server => ({ id: server.id, label: server.name })));
      this.chats.set(result.chats.map(chat => ({ id: chat.id, label: chat.name || 'Untitled chat' })));
      if (!this.selectedChatId() && this.chats().length > 0) {
        this.selectedChatId.set(this.chats()[0].id);
      }
    });
  }

  private loadRitual(id: string): void {
    this.loading.set(true);
    this.error.set(null);
    this.ritualService
      .getRitual(id)
      .pipe(catchError(() => of(null)))
      .subscribe({
        next: found => {
          if (!found) {
            this.error.set('Skill not found.');
            this.loading.set(false);
            return;
          }
          this.ritual.set(found);
          this.loading.set(false);
        },
        error: error => {
          this.loading.set(false);
          this.error.set(error instanceof Error ? error.message : 'Failed to load skill');
        },
      });
  }

  goBack(): void {
    void this.router.navigate(['/skills'], { queryParamsHandling: 'merge' });
  }

  save(payload: RitualFormSave): void {
    const ritual = this.ritual();
    if (!ritual) return;
    this.saving.set(true);
    this.error.set(null);
    this.ritualService.updateRitual(ritual.id, payload).subscribe({
      next: updated => {
        this.ritual.set(updated);
        this.saving.set(false);
      },
      error: error => {
        this.saving.set(false);
        this.error.set(apiErrorMessage(error, 'Failed to save skill'));
      },
    });
  }

  async remove(): Promise<void> {
    const ritual = this.ritual();
    if (!ritual) return;
    const confirmed = await this.confirmation.confirm({
      title: 'Delete skill',
      message: `Delete "${ritual.name}"?`,
      type: 'danger',
      confirmText: 'Delete',
      cancelText: 'Cancel',
    });
    if (!confirmed) return;

    this.deleting.set(true);
    this.ritualService.deleteRitual(ritual.id).subscribe({
      next: () => {
        this.deleting.set(false);
        void this.router.navigate(['/skills']);
      },
      error: error => {
        this.deleting.set(false);
        this.error.set(error instanceof Error ? error.message : 'Failed to delete skill');
      },
    });
  }
}
