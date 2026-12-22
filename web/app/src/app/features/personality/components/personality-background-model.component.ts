import { ChangeDetectionStrategy, Component, OnInit, computed, inject, input, output, signal } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { Model } from '../../../core/models/model.model';
import { Personality } from '../../../core/models/personality.model';
import { UtilityModels } from '../../../core/models/utility-model.model';
import { ModelService } from '../../../core/services/model.service';
import { UtilityModelsService } from '../../../core/services/utility-models.service';
import { apiErrorMessage } from '../../../core/utils/api-error.helpers';
import { backgroundModelLabel, canChooseBackgroundModels, choosableBackgroundModels } from '../../../core/utils/background-models';

/**
 * The model a personality's background work runs on (ADR 0x027 section 6), over the account's
 * choices: one model for its memory, summaries and simple tasks. Saved on its own route, so nothing
 * else on the page can clear it. Shown only where the account may choose background models.
 */
@Component({
  selector: 'app-personality-background-model',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    @if (canChoose()) {
      <section
        class="background-model"
        [class.background-model--borderless]="borderless()"
        aria-labelledby="personality-background-model-heading"
        data-testid="personality-background-model"
      >
        <h2 id="personality-background-model-heading">Background model</h2>
        <small id="personality-background-model-help">
          Saves {{ personality().name }}'s memories, summarizes long threads, names them and picks expressions. Changes save immediately.
        </small>
        <select
          class="w-full rounded-md border border-border-base bg-(--color-surface-input) px-3 py-2 text-sm text-(--color-text-primary) outline-none focus:border-accent focus:ring-1 focus:ring-accent"
          data-testid="personality-background-model-select"
          aria-labelledby="personality-background-model-heading"
          aria-describedby="personality-background-model-help"
          [disabled]="saving() || !loaded()"
          (change)="onChange($any($event.target))"
        >
          <option value="" [selected]="!chosen()">Default (your settings)</option>
          @if (unavailable()) {
            <option [value]="chosen()" selected>Chosen model is unavailable</option>
          }
          @for (model of models(); track model.id) {
            <option [value]="model.id" [selected]="model.id === chosen()">{{ modelLabel(model) }}</option>
          }
        </select>
        @if (unavailable()) {
          <p class="background-model__error" role="status" data-testid="personality-background-model-unavailable">
            That model isn't available any more, so your settings are used. Choose another model.
          </p>
        }
        @if (error()) {
          <p class="background-model__error" role="alert">{{ error() }}</p>
        }
      </section>
    }
  `,
  styles: `
    .background-model {
      background: var(--color-surface-card);
      border-radius: 1rem;
      display: flex;
      flex-direction: column;
      gap: 0.6rem;
      padding: 1rem;
    }
    .background-model--borderless {
      background: none;
      gap: 0.5rem;
      padding: 0;
    }
    h2 {
      color: var(--color-text-primary);
      font-size: 1rem;
      font-weight: 600;
      margin: 0;
    }
    .background-model--borderless h2 {
      font-size: 0.875rem;
    }
    small {
      color: var(--color-text-secondary);
      font-size: 0.85rem;
    }
    .background-model__error {
      color: var(--color-danger);
      font-size: 0.85rem;
      margin: 0;
    }
  `,
})
export class PersonalityBackgroundModelComponent implements OnInit {
  private readonly service = inject(UtilityModelsService);
  private readonly modelService = inject(ModelService);

  readonly personality = input.required<Personality>();
  /** Without its card, as a section of a form that has its own (the edit modal). */
  readonly borderless = input(false);
  /** The personality after its background model was saved or given back. */
  readonly changed = output<Personality>();

  private readonly utility = signal<UtilityModels | null>(null);
  private readonly accountModels = signal<readonly Model[]>([]);
  /** The account's models have loaded, so a choice missing from them really is gone. */
  readonly loaded = signal(false);
  readonly saving = signal(false);
  readonly error = signal('');

  readonly canChoose = computed(() => canChooseBackgroundModels(this.utility()));
  readonly models = computed(() => choosableBackgroundModels(this.accountModels(), this.utility()));
  readonly chosen = computed(() => this.personality().background_model_id ?? '');
  readonly unavailable = computed(() => this.loaded() && !!this.chosen() && !this.models().some(m => m.id === this.chosen()));
  readonly modelLabel = backgroundModelLabel;

  async ngOnInit(): Promise<void> {
    try {
      this.utility.set(await firstValueFrom(this.service.get()));
    } catch (err) {
      // An optional setting: without knowing whether the account may choose, it isn't offered.
      console.warn('Failed to load background models:', err);
      return;
    }
    if (!this.canChoose()) return;
    try {
      this.accountModels.set(await firstValueFrom(this.modelService.getModels()));
      this.loaded.set(true);
    } catch (err) {
      this.error.set(apiErrorMessage(err, "Couldn't load your models."));
    }
  }

  async onChange(select: HTMLSelectElement): Promise<void> {
    const before = this.chosen();
    if (select.value === before) return;
    this.saving.set(true);
    this.error.set('');
    try {
      this.changed.emit(await firstValueFrom(this.service.setPersonalityModel(this.personality().id, select.value || null)));
    } catch (err) {
      this.error.set(apiErrorMessage(err, "Couldn't save that choice."));
      // Nothing changed, so the select goes back to what is saved.
      select.value = before;
    } finally {
      this.saving.set(false);
    }
  }
}
