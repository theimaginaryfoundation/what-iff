import { Type } from '@angular/core';
import {
  BoltIconComponent,
  BrainIconComponent,
  ChatIconComponent,
  ClockIconComponent,
  ImageIconComponent,
  LinkIconComponent,
  SmileIconComponent,
  UsersIconComponent,
  WrenchIconComponent,
} from '../../shared/ui/icons/icons';
import { extraAppNavItems, extraConfigNavItems } from '../../extensions/nav-items';
import { environment } from '../../../environments/environment';
import { shareSiteUrl } from '../../core/services/share-link.service';

/**
 * Sidebar nav modes. Mirrors Concept D's left-sidebar `navMode` state. Mode is
 * derived from the active route by `isConfigPath()` so the URL stays the
 * source of truth.
 */
export type NavMode = 'app' | 'config';

/**
 * Single nav-list entry. `route` is an absolute path matching `app.routes.ts`.
 * Components render `IconComponent` directly via Angular's `<ng-container>` /
 * dynamic component creation; helpers stay framework-agnostic data-only.
 */
export interface NavItem {
  readonly id: string;
  readonly label: string;
  /** What the section is for; shown as the nav tooltip in every sidebar state. */
  readonly hint: string;
  readonly route: string;
  /**
   * An absolute URL on another site. When set the entry is a plain link that opens it in a new
   * tab, and `route` is unused (leave it '').
   */
  readonly href?: string;
  readonly icon: Type<unknown>;
}

/** What the mode switch leads to, shared by the expanded and collapsed sidebar. */
export const CONFIG_MODE_HINT = 'Memories, modes, skills, tools and jobs';
export const APP_MODE_HINT = 'Back to chat, personalities and gallery';

/**
 * Tooltip for a nav control. When the label is on screen the hint says what it's for; when the
 * control is icon-only the tooltip is its only name, so it leads with the label.
 */
export function navTooltip(label: string, hint: string, labelVisible: boolean): string {
  if (labelVisible) return hint;
  return `${label}: ${hint.charAt(0).toLowerCase()}${hint.slice(1)}`;
}

const APP_NAV_ITEMS: ReadonlyArray<NavItem> = [
  {
    id: 'chat',
    label: 'Chat',
    hint: 'Your threads. Click again to open or close the Thread Manager',
    route: '/chat',
    icon: ChatIconComponent,
  },
  {
    id: 'personalities',
    label: 'Personalities',
    hint: 'The characters you talk to: prompt, portraits and notes',
    route: '/personality',
    icon: UsersIconComponent,
  },
  {
    id: 'gallery',
    label: 'Gallery',
    hint: "Images you've generated or imported, and expressions",
    route: '/gallery',
    icon: ImageIconComponent,
  },
];

const CONFIG_BASE_ITEMS: ReadonlyArray<NavItem> = [
  {
    id: 'memories',
    label: 'Memories',
    hint: 'What your personalities remember across threads',
    route: '/memories',
    icon: BrainIconComponent,
  },
  {
    id: 'modes',
    label: 'Modes',
    hint: 'Sets of instructions, skills and a model a thread can switch into',
    route: '/mode',
    icon: SmileIconComponent,
  },
  { id: 'skills', label: 'Skills', hint: "Saved instructions you add to a message with '/'", route: '/skills', icon: BoltIconComponent },
  { id: 'tools', label: 'Tools', hint: 'Connectors (MCP servers) and webhook tokens', route: '/integrations', icon: WrenchIconComponent },
  { id: 'jobs', label: 'Jobs', hint: 'Prompts your personalities run on a schedule', route: '/agent-jobs', icon: ClockIconComponent },
  {
    id: 'shared',
    label: 'Shared',
    hint: 'Files you shared with a link, to copy a link or stop sharing',
    route: '/shared-links',
    icon: LinkIconComponent,
  },
];

/**
 * Extra config-mode entries contributed by the build (see
 * `extensions/nav-items.ts`, a swap-point file). Empty in the open-source build;
 * a private build appends its own sections here without forking this module.
 */
export const extraConfigItems: ReadonlyArray<NavItem> = extraConfigNavItems;

/**
 * Extra app-mode entries contributed by the build (see `extensions/nav-items.ts`). Empty in the
 * open-source build.
 */
export const extraAppItems: ReadonlyArray<NavItem> = extraAppNavItems;

/**
 * App-mode primary nav: chat / personalities / gallery, then `extras` (the build's own entries).
 */
export function appNavItems(extras: ReadonlyArray<NavItem> = extraAppItems): ReadonlyArray<NavItem> {
  return extras.length ? [...APP_NAV_ITEMS, ...extras] : APP_NAV_ITEMS;
}

/**
 * Config-mode nav. Jobs is always included; Shared only where the build names a share site, as
 * nothing can be shared without one. `extraConfigItems` is appended last.
 */
export function configNavItems(sharing = !!shareSiteUrl(environment.shareUrl)): ReadonlyArray<NavItem> {
  const items: NavItem[] = CONFIG_BASE_ITEMS.filter(item => sharing || item.id !== 'shared');
  items.push(...extraConfigItems);
  return items;
}

/**
 * Returns true when the given URL belongs to a config-mode page. Matches the
 * top path segment so `/memories/<id>` and `/agent-jobs/<id>` are still config.
 *
 * Future config routes (`/tools`, `/features`) are pre-registered so Phases
 * 13 and 14 can ship leaf views without touching this helper again.
 */
export function isConfigPath(url: string): boolean {
  if (!url) return false;
  const path = stripQueryAndHash(url);
  const segments = path.split('/').filter(Boolean);
  if (segments.length === 0) return false;
  if (CONFIG_TOP_SEGMENTS.has(segments[0])) return true;
  // Build-contributed config pages (extensions/nav-items.ts) are config too.
  return extraConfigItems.some(item => topSegment(item.route) === segments[0]);
}

function topSegment(route: string): string | undefined {
  return route.split('/').filter(Boolean)[0];
}

const CONFIG_TOP_SEGMENTS: ReadonlySet<string> = new Set([
  'memories',
  'shared-links',
  'memory',
  'mode',
  'skills',
  'integrations',
  'rituals',
  'ritual',
  'agent-jobs',
  'tools',
  'features',
]);

function stripQueryAndHash(url: string): string {
  const q = url.indexOf('?');
  const h = url.indexOf('#');
  let cut = url.length;
  if (q !== -1) cut = Math.min(cut, q);
  if (h !== -1) cut = Math.min(cut, h);
  return url.slice(0, cut);
}
