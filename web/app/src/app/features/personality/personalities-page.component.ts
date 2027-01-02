import { ChangeDetectionStrategy, Component, computed, DestroyRef, inject, OnInit, signal } from '@angular/core';
import { takeUntilDestroyed, toObservable, toSignal } from '@angular/core/rxjs-interop';
import { ActivatedRoute, Router } from '@angular/router';
import { Subscription, catchError, firstValueFrom, of, switchMap } from 'rxjs';
import { filter, map } from 'rxjs/operators';
import { FormsModule } from '@angular/forms';

import { CreatePersonalityRequest, Personality, PersonalityFilters } from '../../core/models/personality.model';
import { PersonalityService } from '../../core/services/personality.service';
import { StarterOnboardingService } from '../../core/services/starter-onboarding.service';
import { PersonalityCardImportOutcome, PersonalityCardService } from '../../core/services/personality-card.service';
import { apiErrorMessage, hasErrorCode } from '../../core/utils/api-error.helpers';
import { loadAllPages } from '../../core/utils/load-all-pages';
import { ConfirmationService } from '../../core/services/confirmation.service';
import { UserPreferencesService } from '../../core/services/user-preferences.service';
import { GeneratePersonalityModalService } from '../../core/services/generate-personality-modal.service';
import { UserPreferences } from '../../core/models/user.model';
import { NULL_PERSONALITY_ID } from '../../core/constants/app.constants';
import { PersonalityCardActionEvent, PersonalityCardGridComponent } from './components/personality-card-grid.component';
import { PersonalityFilterValue, PersonalitySortMode } from './components/personality-filter-bar.component';
import { ModalComponent } from '../../shared/ui/modal/modal.component';
import { SparkleIconComponent } from '../../shared/ui/icons/icons';
import { HelpHintComponent } from '../../shared/ui/help-hint/help-hint.component';
import { RemoteSyncWaiting, PersonalityWelcomeComponent } from './personality-welcome/personality-welcome.component';
import { RemoteSyncService } from '../remote-sync/remote-sync.service';
import { YearCardComponent } from '../year/year-card.component';
import { PersonalityEditModalComponent } from './detail/personality-edit-modal.component';
import { PersonalityEditorSessionService } from './services/personality-editor-session.service';
import { TEXT_LIMIT_HARD_MAX, TEXT_LIMIT_WARNING_THRESHOLD } from '../../core/constants/text-limits.constants';

/** The server's warnings plus anything that failed to attach, or null when there is nothing to tell the user. */
function cardImportNotes(outcome: PersonalityCardImportOutcome): string | null {
  const notes = [...outcome.warnings];
  if (outcome.coverFailed) {
    notes.push("The card's picture could not be set as the cover image. You can add it from the personality's edit screen.");
  }
  if (outcome.failedLoreFiles.length > 0) {
    notes.push(`These character-book entries could not be attached as files: ${outcome.failedLoreFiles.join(', ')}.`);
  }
  return notes.length > 0 ? notes.join('\n\n') : null;
}

import { MarketplaceBrowseLinkComponent } from '../../extensions/marketplace-browse-link.component';

@Component({
  selector: 'app-personalities-page',
  standalone: true,
  imports: [
    FormsModule,
    MarketplaceBrowseLinkComponent,
    PersonalityCardGridComponent,
    ModalComponent,
    SparkleIconComponent,
    PersonalityEditModalComponent,
    HelpHintComponent,
    PersonalityWelcomeComponent,
    YearCardComponent,
  ],
  templateUrl: './personalities-page.component.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class PersonalitiesPageComponent implements OnInit {
  private readonly personalityService = inject(PersonalityService);
  private readonly cardService = inject(PersonalityCardService);
  private readonly userPreferencesService = inject(UserPreferencesService);
  private readonly confirmationService = inject(ConfirmationService);
  private readonly router = inject(Router);
  private readonly route = inject(ActivatedRoute);
  private readonly generatePersonalityModal = inject(GeneratePersonalityModalService);
  private readonly destroyRef = inject(DestroyRef);
  private readonly editorSession = inject(PersonalityEditorSessionService);
  /** Whether this server runs remote sync, so the first-run welcome can offer it. */
  private readonly onboarding = inject(StarterOnboardingService);
  private readonly remoteSync = inject(RemoteSyncService);
  readonly remoteSyncAvailable = toSignal(this.remoteSync.available(), { initialValue: false });
  /** Threads remote sync already copied here, for the first-run welcome (null when none). */
  readonly remoteSyncWaiting = toSignal(
    this.remoteSync.available().pipe(
      switchMap(on => (on ? this.remoteSync.get().pipe(catchError(() => of(null))) : of(null))),
      map((s): RemoteSyncWaiting | null =>
        s?.configured && (s.totals?.threads ?? 0) > 0 ? { threads: s.totals!.threads, personas: s.unmatched_personas ?? [] } : null,
      ),
    ),
    { initialValue: null },
  );

  readonly personalities = signal<Personality[]>([]);
  readonly totalCount = signal(0);
  readonly isLoading = signal(false);
  readonly loadError = signal<string | null>(null);
  private listLoad?: Subscription;
  readonly preferences = signal<UserPreferences | null>(null);
  readonly isUpdatingDefaultId = signal<string | null>(null);

  readonly filters = signal<PersonalityFilterValue>({
    query: '',
    sort: 'recent',
    defaultOnly: false,
  });

  readonly isCreateOpen = signal(false);
  readonly isEditOpen = signal(false);
  readonly editingPersonality = signal<Personality | null>(null);
  private readonly pendingEditId = signal<string | null>(null);
  readonly createForm = signal({ name: '', system_prompt: '' });
  readonly isCreating = signal(false);
  readonly isImportingCard = signal(false);
  private readonly promptLimitLabel = TEXT_LIMIT_HARD_MAX.toLocaleString();
  readonly createErrorMessage = signal<string | null>(null);
  readonly createPromptCharacterCount = computed(() => this.createForm().system_prompt.length);
  readonly createPromptCharacterCountLabel = computed(() => this.createPromptCharacterCount().toLocaleString());
  readonly createPromptIsNearLimit = computed(
    () => this.createPromptCharacterCount() >= TEXT_LIMIT_WARNING_THRESHOLD && !this.createPromptIsOverLimit(),
  );
  readonly createPromptIsOverLimit = computed(() => this.createPromptCharacterCount() > TEXT_LIMIT_HARD_MAX);
  readonly createLimitWarningOpen = signal(false);
  readonly createPromptHardLimitLabel = TEXT_LIMIT_HARD_MAX.toLocaleString();
  readonly createPromptWarningLimitLabel = TEXT_LIMIT_WARNING_THRESHOLD.toLocaleString();
  private readonly createLimitWarningAcknowledged = signal(false);
  readonly defaultPersonalityId = computed<string | null>(() => {
    const id = this.preferences()?.default_personality_id;
    if (!id || id === NULL_PERSONALITY_ID) return null;
    return id;
  });

  readonly visiblePersonalities = computed<Personality[]>(() => {
    const list = [...this.personalities()];
    const filters = this.filters();
    const defaultId = this.defaultPersonalityId();
    let filtered = list;
    if (filters.defaultOnly && defaultId) {
      filtered = filtered.filter(p => p.id === defaultId);
    } else if (filters.defaultOnly) {
      filtered = [];
    }
    return sortPersonalities(filtered, filters.sort);
  });

  readonly hasResults = computed(() => this.visiblePersonalities().length > 0);
  /** First run: no personalities at all (not merely none matching the filters). */
  readonly showWelcome = computed(
    () => !this.isLoading() && !this.loadError() && this.personalities().length === 0 && !this.filters().query.trim(),
  );
  /**
   * The "add a personality" card was chosen: show the first-run card's start options (starter,
   * generate, create, import, Nexus) over the grid, with a way back.
   */
  readonly addMode = signal(false);
  /** The first-run card shows: no personalities yet, or the add card was chosen. */
  readonly showStartCard = computed(() => this.showWelcome() || this.addMode());

  /**
   * Whether the welcome card offers the starter chooser again (ADR 0x057): onboarding is over and
   * the deployment has a catalogue. Read only once the card shows, so accounts with personalities
   * never pay for it.
   */
  readonly canRestartOnboarding = toSignal(
    toObservable(this.showStartCard).pipe(
      filter(show => show),
      switchMap(() => this.onboarding.load()),
      map(state => !!state.can_restart),
    ),
    { initialValue: false },
  );

  ngOnInit(): void {
    this.loadPreferences();
    this.loadPersonalities();

    this.route.queryParamMap
      .pipe(
        map(params => params.get('create') === '1'),
        filter(shouldOpen => shouldOpen),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe(() => {
        this.openCreate();
        void this.router.navigate([], {
          relativeTo: this.route,
          queryParams: { create: null },
          queryParamsHandling: 'merge',
          replaceUrl: true,
        });
      });

    this.route.queryParamMap
      .pipe(
        map(params => params.get('edit')),
        filter((id): id is string => !!id),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe(id => {
        this.pendingEditId.set(id);
        this.openPendingEditor();
        void this.router.navigate([], {
          relativeTo: this.route,
          queryParams: { edit: null },
          queryParamsHandling: 'merge',
          replaceUrl: true,
        });
      });

    const createdSub = this.generatePersonalityModal.personalityCreated$.subscribe(() => {
      this.loadPersonalities();
      this.loadPreferences();
    });
    this.destroyRef.onDestroy(() => createdSub.unsubscribe());
  }

  loadPreferences(): void {
    this.userPreferencesService.getUserPreferences().subscribe({
      next: prefs => this.preferences.set(prefs),
      error: err => console.error('Failed to load preferences', err),
    });
  }

  /** Loads every personality, since the page sorts them itself and has no pager. A newer load replaces one still running. */
  loadPersonalities(): void {
    this.listLoad?.unsubscribe();
    this.isLoading.set(true);
    this.loadError.set(null);
    const filters: PersonalityFilters = {};
    const query = this.filters().query.trim();
    if (query) filters.name = query;

    this.listLoad = loadAllPages((page, limit) => this.personalityService.listPersonalities(page, limit, filters)).subscribe({
      next: personalities => {
        this.personalities.set(personalities);
        this.totalCount.set(personalities.length);
        this.isLoading.set(false);
        this.openPendingEditor();
      },
      error: err => {
        console.error('Failed to load personalities', err);
        this.loadError.set('Could not load your personalities.');
        this.isLoading.set(false);
      },
    });
  }

  onFiltersChanged(value: PersonalityFilterValue): void {
    const previousQuery = this.filters().query;
    this.filters.set(value);
    if (value.query.trim() !== previousQuery.trim()) {
      this.loadPersonalities();
    }
  }

  onAction(event: PersonalityCardActionEvent): void {
    switch (event.action) {
      case 'open':
        this.openPersonality(event.personality);
        return;
      case 'edit':
        this.openPersonality(event.personality, { edit: true });
        return;
      case 'delete':
        void this.deletePersonality(event.personality);
        return;
      case 'set-default':
        void this.makeDefault(event.personality);
        return;
    }
  }

  openPersonality(personality: Personality, opts: { edit?: boolean } = {}): void {
    if (opts.edit) {
      this.editingPersonality.set(personality);
      this.isEditOpen.set(true);
      return;
    }
    this.router.navigate(['/personality', personality.id]);
  }

  closeEditModal(clearSession = true): void {
    const personalityId = this.editingPersonality()?.id;
    this.isEditOpen.set(false);
    this.editingPersonality.set(null);
    if (clearSession) {
      this.editorSession.clear(personalityId);
    }
  }

  openExpandedEditor(): void {
    const personality = this.editingPersonality();
    if (!personality) return;
    this.closeEditModal(false);
    this.router.navigate(['/personality', personality.id]);
  }

  onEditSaved(updated: Personality): void {
    this.personalities.update(list => list.map(item => (item.id === updated.id ? updated : item)));
    this.closeEditModal();
  }

  /** The voice saved on its own route while editing: the list's copy follows, nothing else changes. */
  onEditVoiceChanged(updated: Personality): void {
    const voice = updated.voice ?? null;
    this.personalities.update(list => list.map(item => (item.id === updated.id ? { ...item, voice } : item)));
  }

  /** Like the voice: saved on its own route while editing. */
  onEditBackgroundModelChanged(updated: Personality): void {
    const background_model_id = updated.background_model_id ?? null;
    this.personalities.update(list => list.map(item => (item.id === updated.id ? { ...item, background_model_id } : item)));
  }

  private openPendingEditor(): void {
    const personalityId = this.pendingEditId();
    if (!personalityId) return;
    const personality = this.personalities().find(item => item.id === personalityId);
    if (!personality) return;
    this.pendingEditId.set(null);
    this.openPersonality(personality, { edit: true });
  }

  onEditDeleted(_personalityId: string): void {
    this.closeEditModal();
    this.loadPersonalities();
    this.loadPreferences();
  }

  navigateGenerate(): void {
    this.generatePersonalityModal.show();
  }

  /** Fresh users with an existing export/history can jump straight to Import & Export. */
  goToImport(): void {
    this.router.navigate(['/data']);
  }

  /** Reopens the starter chooser for an account that deleted its only personality. */
  async chooseStarter(): Promise<void> {
    try {
      await firstValueFrom(this.onboarding.restart());
    } catch (err) {
      // 409: a personality appeared in another tab, or a choice is still installing. Stay here;
      // the page's own list reload shows what is true.
      console.warn('Could not restart onboarding', err);
      this.loadPersonalities();
      return;
    }
    await this.router.navigate(['/welcome']);
  }

  goToRemoteSync(): void {
    this.router.navigate(['/integrations'], { queryParams: { tab: 'remote-sync' } });
  }

  openCreate(): void {
    this.createForm.set({ name: '', system_prompt: '' });
    this.createErrorMessage.set(null);
    this.createLimitWarningOpen.set(false);
    this.createLimitWarningAcknowledged.set(false);
    this.isCreateOpen.set(true);
  }

  closeCreate(): void {
    this.isCreateOpen.set(false);
    this.createForm.set({ name: '', system_prompt: '' });
    this.createErrorMessage.set(null);
    this.createLimitWarningOpen.set(false);
    this.createLimitWarningAcknowledged.set(false);
  }

  setCreateName(value: string): void {
    this.createForm.update(form => ({ ...form, name: value }));
  }

  setCreateSystemPrompt(value: string): void {
    this.createForm.update(form => ({ ...form, system_prompt: value }));
    this.createLimitWarningAcknowledged.set(false);
    if (this.createLimitWarningOpen()) {
      this.createLimitWarningOpen.set(false);
    }
  }

  submitCreate(): void {
    const form = this.createForm();
    if (!form.name.trim() || !form.system_prompt.trim()) {
      this.createErrorMessage.set('Both name and system prompt are required.');
      return;
    }
    if (this.createPromptIsOverLimit()) {
      this.createErrorMessage.set(`System prompt cannot exceed ${this.createPromptHardLimitLabel} characters.`);
      return;
    }
    if (this.createPromptIsNearLimit() && !this.createLimitWarningAcknowledged()) {
      this.createLimitWarningOpen.set(true);
      return;
    }

    this.isCreating.set(true);
    this.createErrorMessage.set(null);
    const request: CreatePersonalityRequest = {
      name: form.name.trim(),
      system_prompt: form.system_prompt.trim(),
    };

    this.personalityService.createPersonality(request).subscribe({
      next: personality => {
        this.isCreating.set(false);
        this.closeCreate();
        this.loadPersonalities();
        this.loadPreferences();
        this.router.navigate(['/personality', personality.id]);
      },
      error: err => {
        this.isCreating.set(false);
        this.createErrorMessage.set(apiErrorMessage(err, 'Failed to create personality. Please try again.'));
        console.error('Failed to create personality', err);
      },
    });
  }

  /** Imports the SillyTavern character card the user picked, then opens the new personality. */
  onCardFileChosen(event: Event): void {
    const input = event.target;
    if (!(input instanceof HTMLInputElement)) return;
    const file = input.files?.[0];
    input.value = ''; // let the same file be chosen again
    if (!file) return;

    this.isImportingCard.set(true);
    this.cardService.importCardFile(file).subscribe({
      next: async outcome => {
        this.isImportingCard.set(false);
        this.loadPersonalities();
        this.loadPreferences();
        const notes = cardImportNotes(outcome);
        if (notes) {
          await this.confirmationService.alert({ title: `Imported ${outcome.personality.name}`, message: notes, type: 'warning' });
        }
        this.router.navigate(['/personality', outcome.personality.id]);
      },
      error: async err => {
        this.isImportingCard.set(false);
        console.error('Failed to import character card', err);
        const tooLong = hasErrorCode(err, 'system_prompt_too_long');
        await this.confirmationService.alert({
          title: tooLong ? 'Card is too long to import' : 'Import failed',
          message: tooLong
            ? [
                apiErrorMessage(err, 'The card is too long.'),
                `Personality prompts are limited to ${this.promptLimitLabel} characters. Shorten the card's description or system prompt, then import it again.`,
              ].join('\n\n')
            : apiErrorMessage(err, 'Could not import that character card. Please try again.'),
          type: 'danger',
        });
      },
    });
  }

  confirmCreateDespiteWarning(): void {
    this.createLimitWarningAcknowledged.set(true);
    this.createLimitWarningOpen.set(false);
    this.submitCreate();
  }

  async deletePersonality(personality: Personality): Promise<void> {
    const confirmed = await this.confirmationService.confirm({
      title: 'Delete Personality',
      message: `Are you sure you want to delete "${personality.name}"?`,
      type: 'danger',
      confirmText: 'Delete',
      cancelText: 'Cancel',
    });
    if (!confirmed) return;

    this.personalityService.deletePersonality(personality.id).subscribe({
      next: () => this.loadPersonalities(),
      error: async err => {
        console.error('Failed to delete personality', err);
        await this.confirmationService.alert({
          message: 'Failed to delete personality. Please try again.',
          type: 'danger',
        });
      },
    });
  }

  async makeDefault(personality: Personality): Promise<void> {
    const prefs = this.preferences();
    if (!prefs) return;
    if (this.defaultPersonalityId() === personality.id) return;

    this.isUpdatingDefaultId.set(personality.id);
    try {
      // PUT replaces the whole record, and this page's copy dates from when it loaded: the profile
      // modal (opened over this page) may have changed the default model since. Merge onto a fresh read.
      const current = await firstValueFrom(this.userPreferencesService.getUserPreferences());
      const updated: UserPreferences = { ...current, default_personality_id: personality.id };
      this.preferences.set(await firstValueFrom(this.userPreferencesService.updateUserPreferences(updated)));
    } catch (err) {
      console.error('Failed to update default personality', err);
      await this.confirmationService.alert({
        message: 'Failed to set default personality. Please try again.',
        type: 'danger',
      });
    } finally {
      this.isUpdatingDefaultId.set(null);
    }
  }
}

function sortPersonalities(list: Personality[], sort: PersonalitySortMode): Personality[] {
  switch (sort) {
    case 'alpha':
      return list.sort((a, b) => a.name.localeCompare(b.name));
    case 'most-used':
      return list.sort((a, b) => (b.stats?.chat_count ?? 0) - (a.stats?.chat_count ?? 0));
    case 'recent':
    default:
      return list.sort((a, b) => {
        const aLast = a.stats?.last_used_at ?? null;
        const bLast = b.stats?.last_used_at ?? null;
        if (aLast && bLast) return bLast.localeCompare(aLast);
        if (aLast) return -1;
        if (bLast) return 1;
        return (b.updated_at ?? '').localeCompare(a.updated_at ?? '');
      });
  }
}
