import { ChangeDetectionStrategy, Component, input } from '@angular/core';
import type { MarketplaceEntityKind } from './entity-marketplace-outlet.component';

/**
 * Where a host renders the browse link:
 *
 * - `button`: next to the page title of a list page, as a secondary button.
 * - `welcome`: inside the personalities page's first-run welcome card, in that
 *   card's own row of start actions.
 * - `strip`: full width under a list page's header, above the list, while the
 *   list has entries. Room for a short row of featured marketplace entries.
 * - `empty`: inside a list page's empty state ("No skills match your
 *   filters."), under its message. One short line or a small button.
 */
export type MarketplaceBrowseVariant = 'button' | 'welcome' | 'strip' | 'empty';

/**
 * Mount point for a marketplace extension's "browse the marketplace" link on
 * the list pages (swap-point file). Empty in the open-source build; a private
 * build replaces this file (via the overlay) to render a link into its
 * marketplace, filtered to `kind`, so people discover they can install
 * personalities, skills, modes, connectors and jobs instead of building them,
 * and that they can share their own.
 *
 * Hosts render it unconditionally on the personalities, skills, modes,
 * connectors and jobs pages, once per variant that page has room for (see
 * MarketplaceBrowseVariant). A replacement may render nothing for a variant,
 * for example the title button once it shows a strip.
 *
 * The stub hides its host so the empty slot adds no gap to a flex row. A
 * replacement must set its own :host display.
 */
@Component({
  selector: 'app-marketplace-browse-link',
  standalone: true,
  template: '',
  styles: [':host { display: none; }'],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class MarketplaceBrowseLinkComponent {
  readonly kind = input.required<MarketplaceEntityKind>();
  readonly variant = input<MarketplaceBrowseVariant>('button');
}
