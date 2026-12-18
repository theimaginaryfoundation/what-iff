import { ChangeDetectionStrategy, Component, input } from '@angular/core';

/**
 * The kinds of user-owned entity a marketplace extension can publish or keep
 * linked to a published copy. Values are the API's `entity_type` strings.
 */
export type MarketplaceEntityKind = 'personality' | 'skill' | 'mode' | 'connector' | 'job';

/**
 * Where a host renders the outlet:
 *
 * - `card`: inside a card or row that is itself clickable, or tight on space.
 *   One badge, nothing interactive: a link or button there would nest inside
 *   the card's own click target.
 * - `header`: the title row of an editor or detail page (or a row whose only
 *   controls are its own action buttons). The badge may be a link, and the
 *   outlet may add one compact action button next to it, such as "Publish".
 */
export type MarketplaceOutletPlacement = 'card' | 'header';

/**
 * Mount point for a marketplace extension's status on an entity (swap-point
 * file). Empty in the open-source build; a private build replaces this file
 * (via the overlay) to render how the entity relates to the marketplace
 * (published there, installed from there) and, in `header` placements, the
 * action that fits that state (publish it, publish an update, open the draft).
 *
 * Hosts render it unconditionally, inline with the entity's other badges, on
 * cards, rows, editor headers and detail pages, so the overlay needs no edits
 * to those pages. A replacement must fit the placement it is given (see
 * MarketplaceOutletPlacement): sized like a badge, plus at most one compact
 * button in a header.
 *
 * The stub hides its host so the empty slot adds no gap to a flex row. A
 * replacement sets its own :host display, and should hide the host again when
 * it has nothing to show.
 */
@Component({
  selector: 'app-entity-marketplace-outlet',
  standalone: true,
  template: '',
  styles: [':host { display: none; }'],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class EntityMarketplaceOutletComponent {
  readonly kind = input.required<MarketplaceEntityKind>();
  readonly entityId = input.required<string>();
  readonly placement = input<MarketplaceOutletPlacement>('card');
}
