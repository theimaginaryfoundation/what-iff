import type { NavItem } from '../layout/sidebar/nav.helpers';

/**
 * Extra sidebar entries (swap-point file).
 *
 * The open-source build contributes none. A private build replaces this file
 * to add its own sections without forking the sidebar;
 * `layout/sidebar/nav.helpers.ts` reads both lists.
 *
 * - `extraConfigNavItems` follow the base config items (e.g. a marketplace
 *   settings page). Routes named here must also exist in
 *   `extensions/private-routes.ts`.
 * - `extraAppNavItems` follow Chat, Personalities and Gallery in the app-mode
 *   nav, before Config. An entry with `href` links to another site (e.g. a
 *   marketplace hosted on its own domain) and opens it in a new tab.
 *
 * The import is type-only so this file and nav.helpers.ts form no runtime cycle.
 */
export const extraConfigNavItems: ReadonlyArray<NavItem> = [];

export const extraAppNavItems: ReadonlyArray<NavItem> = [];
