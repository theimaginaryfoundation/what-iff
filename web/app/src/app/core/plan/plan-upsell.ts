import { Injectable } from '@angular/core';

import { Model } from '../models/model.model';

/**
 * Extension point for models the account's plan does not include (`Model.locked`, ADR 0x062). They
 * stay listed, so the account can see they exist; this says why one can't be used and where to go
 * for it. A build without plans never sees a locked model.
 */
@Injectable({ providedIn: 'root', useFactory: () => new NoopPlanUpsell() })
export abstract class PlanUpsell {
  /** Why the model can't be used, for its tooltip. */
  abstract lockedModelNote(model: Pick<Model, 'display_name'>): string;
  /** Marks the model's name in a `<select>`, where an option can't have a tooltip. */
  abstract lockedOptionLabel(label: string): string;
  /** Opens wherever the account can change its plan. */
  abstract openPlans(): void;
}

/** Default: nothing to sell. */
export class NoopPlanUpsell extends PlanUpsell {
  lockedModelNote(model: Pick<Model, 'display_name'>): string {
    return `${model.display_name} isn't available on your account.`;
  }

  lockedOptionLabel(label: string): string {
    return `${label} (not available)`;
  }

  openPlans(): void {
    // No plans in this build.
  }
}
