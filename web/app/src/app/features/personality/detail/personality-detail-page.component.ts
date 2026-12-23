import { PersonalityBackgroundModelComponent } from '../components/personality-background-model.component';
import { PersonalityVoiceComponent } from '../components/personality-voice.component';
import { ChangeDetectionStrategy, Component, computed, effect, inject, OnInit, signal } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { ActivatedRoute, Router } from '@angular/router';
import { firstValueFrom } from 'rxjs';

import { ChatService } from '../../../core/services/chat.service';
import {
  Personality,
  PersonalityExpression,
  UpdatePersonalityRequest,
  buildPersonalityUpdateRequest,
} from '../../../core/models/personality.model';
import { ConfirmationService } from '../../../core/services/confirmation.service';
import { PersonalityService } from '../../../core/services/personality.service';
import { PersonalityCardService } from '../../../core/services/personality-card.service';
import { apiErrorMessage } from '../../../core/utils/api-error.helpers';
import { PersonalityViewService } from '../../../core/services/personality-view.service';
import { ImageGalleryService } from '../../../core/services/image-gallery.service';
import { UserPreferencesService } from '../../../core/services/user-preferences.service';
import { DEFAULT_THREAD_NAME } from '../../../core/models/chat.model';
import { UserPreferences } from '../../../core/models/user.model';
import { NULL_PERSONALITY_ID } from '../../../core/constants/app.constants';
import { PersonaAccentScopeComponent } from '../picker/persona-accent-scope.component';
import { PersonaCoverComponent } from '../picker/persona-cover.component';
import { toPersonalityDetailVm } from '../helpers/personality-vm.helpers';
import { personalityCoverUrl } from '../helpers/cover-image.helpers';
import { PersonalitySystemPromptEditorComponent, SystemPromptValue } from './personality-system-prompt-editor.component';
import { PersonalityAttachmentsListComponent } from './personality-attachments-list.component';
import { PersonalityExpressionsManagerComponent } from './personality-expressions-manager.component';
import { PersonalityMediaJobBannerComponent } from '../components/personality-media-job-banner.component';
import { PersonalityTurnSettingsFieldsComponent } from '../components/personality-turn-settings-fields.component';
import { TurnSettingValues } from '../../../core/models/turn-settings.model';
import { ContextDepth } from '../../../core/models/context-depth.model';

/** The personality's thread-level settings: turn settings (ADR 0x026) plus context depth (ADR 0x056). */
type PersonalityThreadSettings = TurnSettingValues & { context_depth?: ContextDepth | null };
import { BellIconComponent, ContractIconComponent } from '../../../shared/ui/icons/icons';
import { PersonalityEditDraft, PersonalityEditorSessionService } from '../services/personality-editor-session.service';
import { HelpHintComponent } from '../../../shared/ui/help-hint/help-hint.component';
import { TooltipDirective } from '../../../shared/ui/tooltip/tooltip.directive';
import { EntityMarketplaceOutletComponent } from '../../../extensions/entity-marketplace-outlet.component';

@Component({
  selector: 'app-personality-detail-page',
  standalone: true,
  imports: [
    PersonalityBackgroundModelComponent,
    PersonalityVoiceComponent,
    PersonaAccentScopeComponent,
    PersonaCoverComponent,
    PersonalitySystemPromptEditorComponent,
    PersonalityAttachmentsListComponent,
    PersonalityExpressionsManagerComponent,
    PersonalityMediaJobBannerComponent,
    PersonalityTurnSettingsFieldsComponent,
    BellIconComponent,
    ContractIconComponent,
    HelpHintComponent,
    TooltipDirective,
    EntityMarketplaceOutletComponent,
  ],
  providers: [PersonalityViewService],
  templateUrl: './personality-detail-page.component.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class PersonalityDetailPageComponent implements OnInit {
  private readonly view = inject(PersonalityViewService);
  private readonly chatService = inject(ChatService);
  private readonly imageGallery = inject(ImageGalleryService);
  private readonly personalityService = inject(PersonalityService);
  private readonly cardService = inject(PersonalityCardService);
  private readonly userPreferencesService = inject(UserPreferencesService);
  private readonly confirmation = inject(ConfirmationService);
  private readonly route = inject(ActivatedRoute);
  private readonly router = inject(Router);
  private readonly editorSession = inject(PersonalityEditorSessionService);

  readonly personality = this.view.personality;
  readonly expressions = this.view.expressions;
  readonly isLoading = this.view.loading;
  readonly isExportingCard = signal(false);
  readonly errorMessage = this.view.error;

  readonly preferences = toSignal<UserPreferences | null>(this.userPreferencesService.preferences$, {
    initialValue: null,
  });

  readonly defaultPersonalityId = computed<string | null>(() => {
    const id = this.preferences()?.default_personality_id;
    if (!id || id === NULL_PERSONALITY_ID) return null;
    return id;
  });

  readonly isDefault = computed(() => {
    const personality = this.personality();
    if (!personality) return false;
    return this.defaultPersonalityId() === personality.id;
  });

  readonly vm = computed(() => {
    const personality = this.personality();
    if (!personality) return null;
    return toPersonalityDetailVm(personality, {
      defaultPersonalityId: this.defaultPersonalityId(),
      coverImageUrl: personalityCoverUrl(personality, this.expressions(), this.imageGallery.getImageUrl.bind(this.imageGallery)),
    });
  });

  readonly autoPinUpdating = signal(false);
  readonly turnSettingsUpdating = signal(false);
  /** The turn settings as shown: the draft's when one is tracked (it may hold an unsaved modal edit), else the saved ones. */
  readonly turnSettings = computed<PersonalityThreadSettings>(() => {
    const personality = this.personality();
    const draft = this.editorSession.personalityId() === personality?.id ? this.editorSession.draft() : null;
    const source = draft ?? personality;
    return {
      reasoning_effort: source?.reasoning_effort ?? null,
      agent_loop: source?.agent_loop ?? null,
      context_depth: source?.context_depth ?? null,
    };
  });
  readonly expressionsEnabledUpdating = signal(false);
  readonly editorSaving = signal(false);
  readonly scratchpadAdvancedOpen = signal(false);

  readonly systemPromptValue = computed<SystemPromptValue>(() => {
    const personality = this.personality();
    const draft = this.editorSession.personalityId() === personality?.id ? this.editorSession.draft() : null;
    return {
      systemPrompt: draft?.system_prompt ?? personality?.system_prompt ?? '',
    };
  });

  constructor() {
    effect(() => {
      const personality = this.personality();
      if (personality) {
        this.editorSession.begin(personality);
      }
    });
  }

  ngOnInit(): void {
    this.userPreferencesService.getUserPreferences().subscribe();
    const id = this.route.snapshot.paramMap.get('id');
    if (!id) {
      this.router.navigate(['/personality']);
      return;
    }
    this.view.setActive(id);
  }

  onExpressionsChanged(next: readonly PersonalityExpression[]): void {
    this.view.setExpressions(next);
  }

  goBack(): void {
    const personalityId = this.personality()?.id;
    this.router.navigate(['/personality'], {
      queryParams: personalityId ? { edit: personalityId } : undefined,
    });
  }

  editorDraft(): PersonalityEditDraft | null {
    const personality = this.personality();
    if (!personality || this.editorSession.personalityId() !== personality.id) {
      return null;
    }
    return this.editorSession.draft();
  }

  setDraftField<K extends keyof PersonalityEditDraft>(key: K, value: PersonalityEditDraft[K]): void {
    this.editorSession.update(key, value);
  }

  saveEditor(): void {
    const personality = this.personality();
    if (!personality || this.editorSaving()) return;
    // Null only when no draft is tracked for the loaded personality (same
    // not-ready guard as the other actions here); nothing to save.
    const draft = this.editorDraft();
    if (!draft) return;
    this.editorSaving.set(true);
    // The explicit "Save changes" action is the one place the in-progress
    // draft is persisted — its fields become the overrides on top of the
    // preserved personality. The prompt and scratchpad go along only if edited
    // here, so newer text saved by an agent or a job is not overwritten.
    const changes: Partial<UpdatePersonalityRequest> = { ...draft };
    if (!this.editorSession.isTextEdited('system_prompt')) delete changes.system_prompt;
    if (!this.editorSession.isTextEdited('scratchpad')) delete changes.scratchpad;
    const request = this.buildUpdateRequest(personality, changes);
    this.personalityService.updatePersonality(personality.id, request).subscribe({
      next: updated => {
        this.view.setPersonality(updated);
        this.editorSession.commit(updated);
        this.editorSaving.set(false);
      },
      error: async err => {
        console.error('Failed to save personality editor', err);
        this.editorSaving.set(false);
        await this.confirmation.alert({
          message: 'Failed to save personality. Please try again.',
          type: 'danger',
        });
      },
    });
  }

  /** The voice was saved or removed on its own route; the rest of the personality is as it was. */
  onVoiceChanged(updated: Personality): void {
    const personality = this.personality();
    if (personality) this.view.setPersonality({ ...personality, voice: updated.voice ?? null });
  }

  /** The background model was saved or given back on its own route, like the voice. */
  onBackgroundModelChanged(updated: Personality): void {
    const personality = this.personality();
    if (personality) this.view.setPersonality({ ...personality, background_model_id: updated.background_model_id ?? null });
  }

  onExpressionsEnabledChanged(enabled: boolean): void {
    const personality = this.personality();
    if (!personality || personality.expressions_enabled === enabled) return;
    this.expressionsEnabledUpdating.set(true);
    // Optimistic update so zoneless CD reflects the toggle immediately.
    this.view.setPersonality({ ...personality, expressions_enabled: enabled });
    const request = this.buildUpdateRequest(personality, {
      expressions_enabled: enabled,
    });
    this.personalityService.updatePersonality(personality.id, request).subscribe({
      next: updated => {
        this.view.setPersonality(updated);
        this.expressionsEnabledUpdating.set(false);
      },
      error: async err => {
        console.error('Failed to update expressions setting', err);
        this.view.setPersonality(personality);
        this.expressionsEnabledUpdating.set(false);
        await this.confirmation.alert({
          message: 'Failed to update expressions setting. Please try again.',
          type: 'danger',
        });
      },
    });
  }

  onAutoPinMemoriesChange(enabled: boolean): void {
    const personality = this.personality();
    if (!personality || personality.auto_pin_memories === enabled) return;
    this.editorSession.update('auto_pin_memories', enabled);
    this.autoPinUpdating.set(true);
    const request = this.buildUpdateRequest(personality, {
      auto_pin_memories: enabled,
    });
    this.personalityService.updatePersonality(personality.id, request).subscribe({
      next: updated => {
        this.view.setPersonality(updated);
        this.autoPinUpdating.set(false);
      },
      error: async err => {
        console.error('Failed to update auto-pin setting', err);
        this.editorSession.update('auto_pin_memories', personality.auto_pin_memories);
        this.autoPinUpdating.set(false);
        await this.confirmation.alert({
          message: 'Failed to update auto-pin setting. Please try again.',
          type: 'danger',
        });
      },
    });
  }

  /** Saves one turn setting immediately, like the auto-pin switch (other draft edits stay unsaved). */
  onTurnSettingChange(change: PersonalityThreadSettings): void {
    const personality = this.personality();
    if (!personality) return;
    const previous = this.turnSettings();
    if ('reasoning_effort' in change) this.editorSession.update('reasoning_effort', change.reasoning_effort ?? null);
    if ('agent_loop' in change) this.editorSession.update('agent_loop', change.agent_loop ?? null);
    if ('context_depth' in change) this.editorSession.update('context_depth', change.context_depth ?? null);
    this.turnSettingsUpdating.set(true);
    const request = this.buildUpdateRequest(personality, change);
    this.personalityService.updatePersonality(personality.id, request).subscribe({
      next: updated => {
        this.view.setPersonality(updated);
        this.turnSettingsUpdating.set(false);
      },
      error: async err => {
        console.error('Failed to update thread settings', err);
        this.editorSession.update('reasoning_effort', previous.reasoning_effort ?? null);
        this.editorSession.update('agent_loop', previous.agent_loop ?? null);
        this.editorSession.update('context_depth', previous.context_depth ?? null);
        this.turnSettingsUpdating.set(false);
        await this.confirmation.alert({
          message: 'Failed to update thread settings. Please try again.',
          type: 'danger',
        });
      },
    });
  }

  async onSavePrompt(value: SystemPromptValue): Promise<void> {
    const personality = this.personality();
    if (!personality) return;
    this.editorSession.update('system_prompt', value.systemPrompt);
    const request = this.buildUpdateRequest(personality, {
      system_prompt: value.systemPrompt,
    });
    this.personalityService.updatePersonality(personality.id, request).subscribe({
      next: updated => this.view.setPersonality(updated),
      error: async err => {
        console.error('Failed to save personality', err);
        await this.confirmation.alert({
          message: 'Failed to save personality. Please try again.',
          type: 'danger',
        });
      },
    });
  }

  async onDelete(): Promise<void> {
    const personality = this.personality();
    if (!personality) return;
    const confirmed = await this.confirmation.confirm({
      title: 'Delete Personality',
      message: `Are you sure you want to delete "${personality.name}"? This action cannot be undone.`,
      type: 'danger',
      confirmText: 'Delete',
      cancelText: 'Cancel',
    });
    if (!confirmed) return;
    this.personalityService.deletePersonality(personality.id).subscribe({
      next: () => {
        this.editorSession.clear(personality.id);
        this.router.navigate(['/personality']);
      },
      error: async err => {
        console.error('Failed to delete personality', err);
        await this.confirmation.alert({
          message: 'Failed to delete personality. Please try again.',
          type: 'danger',
        });
      },
    });
  }

  async onMakeDefault(): Promise<void> {
    const personality = this.personality();
    const prefs = this.preferences();
    if (!personality || !prefs) return;
    if (this.isDefault()) return;
    try {
      // PUT replaces the whole record; merge onto a fresh read so a change made elsewhere since the
      // cached copy loaded (another tab, a failed refresh) is not written back over.
      const current = await firstValueFrom(this.userPreferencesService.getUserPreferences());
      const updated: UserPreferences = { ...current, default_personality_id: personality.id };
      await firstValueFrom(this.userPreferencesService.updateUserPreferences(updated));
    } catch (err) {
      console.error('Failed to make default', err);
      await this.confirmation.alert({
        message: 'Failed to update default personality. Please try again.',
        type: 'danger',
      });
    }
  }

  /**
   * Downloads the saved personality as a SillyTavern character card: JSON, or the cover image with
   * the card embedded (unsaved editor changes are not included).
   */
  onExportCard(format: 'json' | 'png' = 'json'): void {
    const personality = this.personality();
    if (!personality || this.isExportingCard()) return;
    this.isExportingCard.set(true);
    this.cardService.exportCard(personality, format).subscribe({
      next: () => this.isExportingCard.set(false),
      error: async err => {
        this.isExportingCard.set(false);
        console.error('Failed to export character card', err);
        await this.confirmation.alert({
          message: apiErrorMessage(err, 'Failed to export this personality. Please try again.'),
          type: 'danger',
        });
      },
    });
  }

  async onUseInNewChat(): Promise<void> {
    const personality = this.personality();
    if (!personality) return;
    try {
      const chat = await firstValueFrom(
        this.chatService.createChat({
          name: DEFAULT_THREAD_NAME,
          personality_id: personality.id,
        }),
      );
      this.chatService.setLastChatId(chat.id);
      this.router.navigate(['/chat', chat.id]);
    } catch (err) {
      console.error('Failed to start chat', err);
      await this.confirmation.alert({
        message: 'Failed to start a new chat with this personality.',
        type: 'danger',
      });
    }
  }

  /**
   * Builds a full PUT payload from the *persisted* personality plus explicit
   * `overrides`. It never reads the editor draft, so a partial edit preserves
   * every untouched setting and callers must pass whatever they are changing.
   * `saveEditor` is the only caller that applies the in-progress draft (by
   * spreading it as overrides); immediate controls pass just their own field,
   * which is what keeps them from flushing an unsaved draft on save.
   */
  private buildUpdateRequest(personality: Personality, overrides: Partial<UpdatePersonalityRequest>): UpdatePersonalityRequest {
    return buildPersonalityUpdateRequest(personality, overrides);
  }
}
