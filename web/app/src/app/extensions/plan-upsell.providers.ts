import { Provider } from '@angular/core';

import { NoopPlanUpsell, PlanUpsell } from '../core/plan/plan-upsell';

/**
 * DI providers for locked models (swap-point file). This build has no plans; another build replaces
 * this file to say what a plan includes and to open its plan screen. `app.config.ts` spreads these
 * into the application config.
 */
export const planUpsellProviders: Provider[] = [{ provide: PlanUpsell, useClass: NoopPlanUpsell }];
