import { ChangeDetectionStrategy, Component, OnInit, computed, inject, input, output, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { firstValueFrom } from 'rxjs';

import { Model } from '../../core/models/model.model';
import { UtilityModels, UtilityRole } from '../../core/models/utility-model.model';
import { ModelService } from '../../core/services/model.service';
import { UtilityModelsService } from '../../core/services/utility-models.service';
import { apiErrorMessage, hasErrorCode } from '../../core/utils/api-error.helpers';
import { UTILITY_ROLE_COPY } from '../../core/utils/utility-role-copy';
import { OFF_VALUE, backgroundModelLabel, roleNotSet } from '../../core/utils/background-models';

/**
 * The first-run step that chooses the models background work runs on (ADR 0x027 section 6):
 * one select per role with nothing chosen, pre-filled with the account's default chat model,
 * offering the account's models or Off. Thinking and speed stay in Settings. `save()` writes
 * every row and emits the roles after it; the host's button calls it.
 */
@Component({
  selector: 'app-background-models-step',
  standalone: true,
  templateUrl: './background-models-step.component.html',
  styleUrl: './background-models-step.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class BackgroundModelsStepComponent implements OnInit {
  private readonly service = inject(UtilityModelsService);
  private readonly modelService = inject(ModelService);

  /** Every role, as the server reports them; the step shows the ones not set. */
  readonly utility = input.required<UtilityModels>();
  /** The account's default chat model, which each row starts on. */
  readonly defaultModelId = input.required<string>();
  /** The roles after every row is saved. */
  readonly saved = output<UtilityModels>();

  readonly offValue = OFF_VALUE;
  readonly modelLabel = backgroundModelLabel;
  readonly models = signal<readonly Model[]>([]);
  /** What each row is set to, where the person changed it: a model's id or OFF_VALUE. */
  private readonly picked = signal<Partial<Record<UtilityRole, string>>>({});
  readonly saving = signal(false);
  /** The account's models are still on their way, and every row would read as Off until they arrive. */
  readonly loading = signal(true);
  /** The account's models couldn't be loaded, so every row would save as Off; saving waits until they arrive. */
  readonly loadFailed = signal(false);
  readonly error = signal('');

  readonly rows = computed(() => {
    const models = this.models();
    const defaultId = this.defaultModelId();
    // The default model, or the first of the account's if the default isn't among them. With no
    // models every row starts on Off, which is why save() refuses after a failed load.
    const start = models.some(m => m.id === defaultId) ? defaultId : (models[0]?.id ?? OFF_VALUE);
    const picked = this.picked();
    return this.utility()
      .roles.filter(roleNotSet)
      .map(r => ({ role: r.role, ...UTILITY_ROLE_COPY[r.role], value: picked[r.role] ?? start }));
  });

  constructor() {
    this.modelService.models$.pipe(takeUntilDestroyed()).subscribe(models => {
      this.models.set(models);
      if (models.length > 0) this.loading.set(false);
      // Models loaded elsewhere after this step's own load failed: the rows have real models
      // to start on again, so saving is safe.
      if (models.length > 0 && this.loadFailed()) {
        this.loadFailed.set(false);
        this.error.set('');
      }
    });
  }

  async ngOnInit(): Promise<void> {
    if (this.models().length === 0) {
      try {
        await firstValueFrom(this.modelService.getModels());
      } catch (err) {
        console.warn('Failed to load models for the background models step:', err);
        this.loadFailed.set(true);
        this.error.set("Your models couldn't be loaded. Reload the page to try again.");
      } finally {
        this.loading.set(false);
      }
    }
  }

  pick(role: UtilityRole, select: HTMLSelectElement): void {
    this.picked.update(p => ({ ...p, [role]: select.value }));
  }

  /**
   * Saves every row in turn; on a failure, says why and stops. Whatever was saved before it is
   * handed back too, so the host shows only the roles still to choose.
   */
  async save(): Promise<void> {
    if (this.saving() || this.loading() || this.loadFailed()) return;
    this.saving.set(true);
    this.error.set('');
    let after: UtilityModels | null = null;
    // The rows as they are now: each save changes the roles, and so what rows() would list.
    const rows = this.rows();
    try {
      for (const row of rows) {
        const write = row.value === OFF_VALUE ? this.service.switchOff(row.role) : this.service.choose(row.role, { model_id: row.value });
        after = await firstValueFrom(write);
      }
      if (after) this.saved.emit(after);
    } catch (err) {
      if (after) this.saved.emit(after);
      const message = apiErrorMessage(err, 'Could not save your background models.');
      this.error.set(
        hasErrorCode(err, 'provider_not_configured') ? `${message} Choose another model, or add the key in Settings.` : message,
      );
    } finally {
      this.saving.set(false);
    }
  }
}
