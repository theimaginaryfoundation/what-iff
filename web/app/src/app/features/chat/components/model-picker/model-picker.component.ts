import { CommonModule } from '@angular/common';
import { ChangeDetectionStrategy, Component, ElementRef, computed, inject, input, output, signal } from '@angular/core';

import { PlanUpsell } from '../../../../core/plan/plan-upsell';
import { Model } from '../../../../core/models/model.model';
import {
  compareModelsByName,
  modelTierCompactLabel,
  modelTierRank,
  sortedModelsByName,
} from '../../../../core/utils/model-display.helpers';
import { ModelTierGroup, groupModelsByTier, isConnectionGroup, modelGroupKey, sortedGroups } from '../../helpers/model-picker.helpers';
import { ProviderKeysService } from '../../../../core/services/provider-keys.service';
import { ProfileSettingsModalService } from '../../../profile-settings/profile-settings-modal.service';
import { ModelFavoritesService } from '../../services/model-favorites.service';
import { listenForOutsideClick } from '../../../../shared/ui/helpers/outside-click.helpers';
import { EyeOffIconComponent, InfoIconComponent } from '../../../../shared/ui/icons/icons';
import { TooltipDirective } from '../../../../shared/ui/tooltip/tooltip.directive';

type VendorStep = 'vendor' | 'model';
type TierStep = 'tier' | 'model';
/** Selected tier bucket: 1–4, or `'other'` for untiered models. */
type TierKey = number | 'other';
type ViewMode = 'favorites' | 'vendor' | 'tier';

@Component({
  selector: 'app-model-picker',
  standalone: true,
  imports: [CommonModule, EyeOffIconComponent, InfoIconComponent, TooltipDirective],
  template: `
    <div class="model-picker">
      <button
        class="model-picker__trigger"
        type="button"
        role="combobox"
        aria-controls="model-picker-options"
        [attr.aria-expanded]="open()"
        [disabled]="disabled()"
        [uiTooltip]="triggerTooltip()"
        [truncatedOnly]="!lacksVision(selectedModel())"
        [truncationTarget]="triggerName"
        (click)="toggle()"
      >
        <span #triggerName class="model-picker__trigger-name">{{ selectedModel()?.display_name || 'Model' }}</span>
        @if (lacksVision(selectedModel())) {
          <!-- The trigger's own tooltip covers this icon, so it has none of its own. -->
          <span class="model-picker__no-vision" role="img" [attr.aria-label]="noVisionLabel">
            <ui-eye-off-icon [size]="12" />
          </span>
        }
      </button>
      @if (open()) {
        <div
          id="model-picker-options"
          class="model-picker__options"
          [class.model-picker__options--below]="menuPlacement() === 'below'"
          [class.model-picker__options--above]="menuPlacement() === 'above'"
        >
          <div class="model-picker__tabs" role="tablist" aria-label="Browse models by">
            <button
              type="button"
              role="tab"
              class="model-picker__tab"
              [class.model-picker__tab--active]="viewMode() === 'favorites'"
              [attr.aria-selected]="viewMode() === 'favorites'"
              (click)="setViewMode('favorites')"
            >
              <span aria-hidden="true">★</span> Favorites
            </button>
            <button
              type="button"
              role="tab"
              class="model-picker__tab"
              [class.model-picker__tab--active]="viewMode() === 'vendor'"
              [attr.aria-selected]="viewMode() === 'vendor'"
              (click)="setViewMode('vendor')"
            >
              Provider
            </button>
            @if (hasTiers()) {
              <button
                type="button"
                role="tab"
                class="model-picker__tab"
                [class.model-picker__tab--active]="viewMode() === 'tier'"
                [attr.aria-selected]="viewMode() === 'tier'"
                (click)="setViewMode('tier')"
              >
                Tier
              </button>
            }
          </div>

          @if (favoritesError(); as favoritesError) {
            <p class="model-picker__error" role="alert">{{ favoritesError }}</p>
          }

          @if (showBack()) {
            <button type="button" class="model-picker__back" (click)="onBack()">← {{ backLabel() }}</button>
          }

          <div class="model-picker__panel" role="listbox">
            @switch (viewMode()) {
              @case ('favorites') {
                @if (favoriteModels().length) {
                  @for (model of favoriteModels(); track model.id) {
                    <ng-container [ngTemplateOutlet]="modelRow" [ngTemplateOutletContext]="{ $implicit: model }" />
                  }
                } @else {
                  <p class="model-picker__empty">No favorites yet. Tap the ★ next to any model to pin it here.</p>
                }
              }
              @case ('tier') {
                @if (tierStep() === 'tier') {
                  @for (group of tierGroups(); track group.label) {
                    <button type="button" class="model-picker__vendor" (click)="chooseTier(group)">
                      <span class="model-picker__vendor-label">{{ group.label }}</span>
                      <span class="model-picker__vendor-count"
                        >{{ group.models.length }} {{ group.models.length === 1 ? 'model' : 'models' }}</span
                      >
                    </button>
                  }
                } @else {
                  @for (model of tierModels(); track model.id) {
                    <ng-container [ngTemplateOutlet]="modelRow" [ngTemplateOutletContext]="{ $implicit: model }" />
                  }
                }
              }
              @default {
                @if (vendorStep() === 'vendor') {
                  @for (group of availableGroups(); track group.key) {
                    <button type="button" class="model-picker__vendor" (click)="chooseGroup(group.key)">
                      <span class="model-picker__vendor-label">{{ group.label }}</span>
                      <span class="model-picker__vendor-count"
                        >{{ groupModelCount(group.key) }} {{ groupModelCount(group.key) === 1 ? 'model' : 'models' }}</span
                      >
                    </button>
                  } @empty {
                    <p class="model-picker__empty" data-testid="model-picker-empty">
                      No models yet.
                      @if (canChooseModels()) {
                        Choose the ones you'll chat with from your providers.
                      }
                    </p>
                  }
                } @else {
                  @for (model of providerModels(); track model.id) {
                    <ng-container [ngTemplateOutlet]="modelRow" [ngTemplateOutletContext]="{ $implicit: model }" />
                  }
                }
              }
            }
          </div>
          @if (canChooseModels()) {
            <button type="button" class="model-picker__manage" data-testid="model-picker-manage" (click)="chooseModels()">
              Choose models…
            </button>
          }
        </div>
      }
    </div>

    <ng-template #modelRow let-model>
      <div
        class="model-picker__row"
        [class.model-picker__row--selected]="model.id === selectedId()"
        [class.model-picker__row--locked]="model.locked"
      >
        <button
          type="button"
          role="option"
          class="model-picker__option"
          [attr.aria-selected]="model.id === selectedId()"
          [attr.aria-disabled]="model.locked ? true : null"
          (click)="choose(model)"
        >
          <span class="model-picker__option-name" [uiTooltip]="model.display_name" truncatedOnly>{{ model.display_name }}</span>
          @if (viewMode() !== 'vendor' && sourceLabel(model); as source) {
            <!-- Flat views have no group heading: say which connection serves it. -->
            <span class="model-picker__source">· {{ source }}</span>
          }
          @if (lacksVision(model)) {
            <span class="model-picker__no-vision" role="img" [attr.aria-label]="noVisionLabel" [uiTooltip]="noVisionLabel">
              <ui-eye-off-icon [size]="14" />
            </span>
          }
          @if (tierLabel(model); as tier) {
            <span class="model-picker__tier" [uiTooltip]="tierTooltip(model)">{{ tier }}</span>
          }
          @if (model.locked) {
            <span
              class="model-picker__locked"
              role="img"
              data-testid="model-locked"
              [attr.aria-label]="lockedNote(model)"
              [uiTooltip]="lockedNote(model)"
            >
              <ui-info-icon [size]="14" />
            </span>
          }
        </button>
        <button
          type="button"
          class="model-picker__star"
          [class.model-picker__star--on]="isFavorite(model)"
          [attr.aria-pressed]="isFavorite(model)"
          [attr.aria-label]="
            (isFavorite(model) ? 'Remove ' : 'Add ') + model.display_name + (isFavorite(model) ? ' from favorites' : ' to favorites')
          "
          [uiTooltip]="isFavorite(model) ? 'Remove from favorites' : 'Add to favorites'"
          placement="left"
          (click)="toggleFavorite(model, $event)"
        >
          {{ isFavorite(model) ? '★' : '☆' }}
        </button>
      </div>
    </ng-template>
  `,
  styles: [
    `
      :host {
        display: block;
        height: 2.25rem;
      }

      .model-picker {
        height: 2.25rem;
        position: relative;
      }

      .model-picker__trigger {
        align-items: center;
        background: var(--color-surface-base);
        border: 1px solid var(--color-border-base);
        border-radius: 0.5rem;
        box-sizing: border-box;
        color: var(--color-text-secondary);
        cursor: pointer;
        display: inline-flex;
        font-size: 0.6875rem;
        gap: 0.25rem;
        height: 2.25rem;
        line-height: 1;
        /* 100%: shrink with the composer's controls row instead of pushing Send off a narrow screen. */
        max-width: min(8rem, 100%);
        padding: 0 0.5rem;
        white-space: nowrap;
      }

      .model-picker__trigger-name {
        overflow: hidden;
        text-overflow: ellipsis;
      }

      button:disabled {
        cursor: not-allowed;
        opacity: 0.5;
      }

      .model-picker__options {
        background: var(--color-surface-base);
        border: 1px solid var(--color-border-base);
        border-radius: 1rem;
        box-shadow: 0 0.5rem 1.5rem color-mix(in srgb, black 20%, transparent);
        display: flex;
        flex-direction: column;
        gap: 0.25rem;
        left: 0;
        max-height: min(60dvh, 18rem);
        min-width: min(18rem, calc(100vw - 1.5rem));
        overflow: hidden;
        padding: 0.375rem;
        position: absolute;
        z-index: 50;
      }

      .model-picker__options--above {
        bottom: calc(100% + 0.5rem);
      }

      .model-picker__options--below {
        top: calc(100% + 0.5rem);
      }

      .model-picker__panel {
        display: grid;
        gap: 0.25rem;
        min-height: 0;
        overflow-y: auto;
        overscroll-behavior: contain;
        -webkit-overflow-scrolling: touch;
      }

      .model-picker__tabs {
        background: var(--color-surface-muted);
        border-radius: 0.625rem;
        display: grid;
        flex-shrink: 0;
        gap: 0.125rem;
        grid-template-columns: repeat(3, 1fr);
        padding: 0.1875rem;
      }

      .model-picker__tab {
        background: transparent;
        border: 0;
        border-radius: 0.5rem;
        color: var(--color-text-secondary);
        cursor: pointer;
        font-size: 0.6875rem;
        font-weight: 700;
        min-height: 1.875rem;
        padding: 0.25rem 0.375rem;
        white-space: nowrap;
      }

      .model-picker__tab:hover:not(.model-picker__tab--active) {
        color: var(--color-text-primary);
      }

      .model-picker__tab--active {
        background: var(--color-surface-base);
        box-shadow: 0 1px 2px color-mix(in srgb, black 12%, transparent);
        color: var(--color-text-primary);
      }

      .model-picker__empty {
        color: var(--color-text-muted);
        font-size: 0.75rem;
        line-height: 1.5;
        margin: 0;
        padding: 0.75rem;
        text-align: center;
      }

      .model-picker__error {
        color: var(--color-danger, #dc2626);
        font-size: 0.75rem;
        line-height: 1.5;
        margin: 0;
        padding: 0.5rem 0.75rem;
        text-align: center;
      }

      .model-picker__row {
        align-items: center;
        border-radius: 0.75rem;
        display: flex;
        gap: 0.125rem;
      }

      .model-picker__row--selected,
      .model-picker__row:hover {
        background: var(--color-surface-muted);
      }

      .model-picker__star {
        align-items: center;
        background: transparent;
        border: 0;
        border-radius: 0.5rem;
        color: var(--color-text-muted);
        cursor: pointer;
        display: flex;
        flex-shrink: 0;
        font-size: 1rem;
        justify-content: center;
        line-height: 1;
        margin-right: 0.25rem;
        min-height: 2rem;
        width: 2rem;
      }

      .model-picker__star:hover {
        color: var(--color-accent, #8c87ff);
      }

      .model-picker__star--on {
        color: var(--color-accent, #8c87ff);
      }

      .model-picker__vendor,
      .model-picker__option,
      .model-picker__back {
        align-items: center;
        background: transparent;
        border: 0;
        border-radius: 0.75rem;
        color: var(--color-text-primary);
        display: flex;
        font-size: 0.8125rem;
        font-weight: 600;
        gap: 0.5rem;
        justify-content: space-between;
        min-height: 2.75rem;
        padding: 0.625rem 0.75rem;
        text-align: left;
        width: 100%;
      }

      .model-picker__option {
        cursor: pointer;
        flex: 1;
        min-width: 0;
      }

      .model-picker__back {
        background: var(--color-surface-base);
        color: var(--color-text-secondary);
        flex-shrink: 0;
        font-size: 0.75rem;
        font-weight: 700;
        justify-content: flex-start;
        min-height: 2.25rem;
      }

      .model-picker__vendor-label {
        font-size: 0.875rem;
        font-weight: 700;
      }

      .model-picker__source {
        color: var(--color-text-muted);
        flex-shrink: 0;
        font-size: 0.6875rem;
        white-space: nowrap;
      }

      .model-picker__manage {
        background: none;
        border: 0;
        border-top: 1px solid var(--color-border-base);
        color: var(--color-accent);
        cursor: pointer;
        font-size: 0.75rem;
        font-weight: 600;
        padding: 0.5rem 0.75rem;
        text-align: left;
        width: 100%;
      }

      .model-picker__vendor-count {
        color: var(--color-text-muted);
        font-size: 0.6875rem;
        font-weight: 600;
      }

      .model-picker__option-name {
        min-width: 0;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }

      .model-picker__no-vision {
        color: var(--color-text-muted);
        display: inline-flex;
        flex-shrink: 0;
      }

      .model-picker__tier {
        margin-left: auto;
        color: var(--color-text-primary);
        flex-shrink: 0;
        font-size: 0.625rem;
        font-weight: 700;
        letter-spacing: 0.02em;
      }

      .model-picker__row--locked .model-picker__option-name,
      .model-picker__row--locked .model-picker__tier,
      .model-picker__row--locked .model-picker__source {
        opacity: 0.5;
      }

      .model-picker__locked {
        color: var(--color-text-muted);
        display: inline-flex;
        flex-shrink: 0;
      }

      .model-picker__vendor:hover,
      .model-picker__back:hover {
        background: var(--color-surface-muted);
      }
    `,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModelPickerComponent {
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
  private readonly favoritesService = inject(ModelFavoritesService);
  private readonly providerKeys = inject(ProviderKeysService);
  private readonly settings = inject(ProfileSettingsModalService);
  private readonly upsell = inject(PlanUpsell);

  /** Accounts that bring their own keys choose their models; elsewhere the deployment does. */
  readonly canChooseModels = computed(() => this.providerKeys.accountsSupplyKeys());
  readonly models = input<readonly Model[]>([]);
  readonly selectedId = input<string | null>(null);
  readonly disabled = input(false);
  readonly selected = output<Model>();
  readonly open = signal(false);
  readonly viewMode = signal<ViewMode>('vendor');
  readonly vendorStep = signal<VendorStep>('vendor');
  /** The vendor view's open group (modelGroupKey), or null on the list of groups. */
  readonly activeGroup = signal<string | null>(null);
  readonly tierStep = signal<TierStep>('tier');
  readonly activeTier = signal<TierKey | null>(null);
  readonly menuPlacement = signal<'above' | 'below'>('above');
  readonly selectedModel = computed(() => this.models().find(model => model.id === this.selectedId()));
  readonly sortedModels = computed(() => sortedModelsByName(this.models()));
  /** The API sends tiers only where a deployment bills by them; without any, there is no Tier tab. */
  readonly hasTiers = computed(() => this.models().some(model => modelTierRank(model.subscription_tier) != null));
  readonly availableGroups = computed(() => sortedGroups(this.sortedModels()));
  readonly providerModels = computed(() => {
    const group = this.activeGroup();
    if (!group) {
      return [];
    }
    return this.sortedModels().filter(model => modelGroupKey(model) === group);
  });
  readonly tierGroups = computed<ModelTierGroup[]>(() => groupModelsByTier(this.models()));
  readonly tierModels = computed(() => {
    const key = this.activeTier();
    if (key === null) {
      return [];
    }
    const group = this.tierGroups().find(g => tierGroupKey(g) === key);
    return group?.models ?? [];
  });
  readonly activeTierLabel = computed(() => {
    const key = this.activeTier();
    if (key === null) {
      return 'Tiers';
    }
    return key === 'other' ? 'Other' : `Tier ${key}`;
  });
  /** True when drilled into a vendor or tier model list (back sits outside the scroll panel). */
  readonly showBack = computed(
    () => (this.viewMode() === 'vendor' && this.vendorStep() === 'model') || (this.viewMode() === 'tier' && this.tierStep() === 'model'),
  );
  readonly backLabel = computed(() => {
    if (this.viewMode() === 'tier') {
      return this.activeTierLabel();
    }
    const group = this.activeGroup();
    return (group && this.availableGroups().find(g => g.key === group)?.label) || 'Providers';
  });
  private readonly favoriteIdSet = computed(() => this.favoritesService.favoriteIds());
  /**
   * Surfaced inside the panel rather than as a toast, matching how the thread list reports
   * a failed optimistic write. The panel is a dropdown, so a failure that lands after it
   * closes is shown the next time it opens — the state persists on the service.
   */
  readonly favoritesError = computed(() => this.favoritesService.error());
  readonly favoriteModels = computed(() => {
    const ids = this.favoriteIdSet();
    // The same model from two connections sorts by where it comes from.
    return this.models()
      .filter(model => ids.has(model.id))
      .sort((a, b) => compareModelsByName(a, b) || (a.connection_name ?? '').localeCompare(b.connection_name ?? ''));
  });

  isFavorite(model: Model): boolean {
    return this.favoriteIdSet().has(model.id);
  }

  toggleFavorite(model: Model, event: Event): void {
    event.stopPropagation();
    this.favoritesService.toggle(model.id);
  }

  setViewMode(mode: ViewMode): void {
    this.viewMode.set(mode);
    if (mode === 'vendor') {
      this.resetVendorStep();
    } else if (mode === 'tier') {
      this.resetTierStep();
    }
  }

  readonly noVisionLabel = "Can't see images";

  lacksVision(model: Model | undefined): boolean {
    return model?.vision_support === false;
  }

  tierLabel(model: Model): string {
    return modelTierCompactLabel(model.subscription_tier);
  }

  /** Shown only where the deployment bills by tier: low is included in the most plans, ultra in none. */
  tierTooltip(model: Model): string {
    const rank = modelTierRank(model.subscription_tier);
    return rank == null ? '' : `Tier ${rank} of 4: higher tiers are included in fewer plans`;
  }

  readonly triggerTooltip = computed(() => {
    const model = this.selectedModel();
    const name = model?.display_name ?? '';
    return this.lacksVision(model) ? `${name}: can't see images` : name;
  });

  groupModelCount(group: string): number {
    return this.sortedModels().filter(model => modelGroupKey(model) === group).length;
  }

  /** The connection a model comes from, where that isn't a built-in provider. */
  sourceLabel(model: Model): string | null {
    return isConnectionGroup(model) ? model.connection_name || null : null;
  }

  /** Opens Profile & Settings on the Providers tab, where the account chooses its models. */
  chooseModels(): void {
    this.close();
    this.settings.open('providers');
  }

  constructor() {
    listenForOutsideClick(() => this.close());
  }

  toggle(): void {
    if (this.disabled()) return;
    if (this.open()) {
      this.close();
      return;
    }
    this.resetPickerStep();
    this.updateMenuPlacement();
    this.open.set(true);
  }

  chooseGroup(group: string): void {
    this.activeGroup.set(group);
    this.vendorStep.set('model');
  }

  backToProviders(): void {
    this.vendorStep.set('vendor');
    this.activeGroup.set(null);
  }

  chooseTier(group: ModelTierGroup): void {
    this.activeTier.set(tierGroupKey(group));
    this.tierStep.set('model');
  }

  backToTiers(): void {
    this.tierStep.set('tier');
    this.activeTier.set(null);
  }

  onBack(): void {
    if (this.viewMode() === 'tier') {
      this.backToTiers();
      return;
    }
    this.backToProviders();
  }

  lockedNote(model: Model): string {
    return this.upsell.lockedModelNote(model);
  }

  /** A model the plan does not include opens the plans instead: on a phone there is no tooltip. */
  choose(model: Model): void {
    if (model.locked) {
      this.close();
      this.upsell.openPlans();
      return;
    }
    this.selected.emit(model);
    this.close();
  }

  private close(): void {
    this.open.set(false);
    this.vendorStep.set('vendor');
    this.activeGroup.set(null);
    this.tierStep.set('tier');
    this.activeTier.set(null);
  }

  /** Pick the default view on open: Favorites when the personality has any, else Provider. */
  private resetPickerStep(): void {
    this.resetVendorStep();
    this.resetTierStep();
    this.viewMode.set(this.favoriteModels().length > 0 ? 'favorites' : 'vendor');
  }

  /** Drill straight to the selected model's provider when one is chosen. */
  private resetVendorStep(): void {
    const current = this.selectedModel();
    if (current) {
      this.activeGroup.set(modelGroupKey(current));
      this.vendorStep.set('model');
      return;
    }
    this.activeGroup.set(null);
    this.vendorStep.set('vendor');
  }

  /** Drill straight to the selected model's tier when one is chosen. */
  private resetTierStep(): void {
    const current = this.selectedModel();
    if (current) {
      const rank = modelTierRank(current.subscription_tier);
      this.activeTier.set(rank === null ? 'other' : rank);
      this.tierStep.set('model');
      return;
    }
    this.activeTier.set(null);
    this.tierStep.set('tier');
  }

  private updateMenuPlacement(): void {
    if (typeof window === 'undefined') {
      this.menuPlacement.set('above');
      return;
    }
    const rect = this.host.nativeElement.getBoundingClientRect();
    const spaceAbove = rect.top;
    const spaceBelow = window.innerHeight - rect.bottom;
    const estimatedMenuHeight = Math.min(window.innerHeight * 0.6, 288);
    this.menuPlacement.set(spaceAbove >= estimatedMenuHeight || spaceAbove >= spaceBelow ? 'above' : 'below');
  }
}

function tierGroupKey(group: ModelTierGroup): TierKey {
  return group.rank === null ? 'other' : group.rank;
}
