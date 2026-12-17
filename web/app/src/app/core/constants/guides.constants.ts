/**
 * Links to the user guides that ship with the app (`web/app/guides`, shown at `/guides`).
 *
 * Always write a guide's address as a guidePath() call with literal arguments, the guide and
 * optionally a heading's id: the guides build reads the source for those calls and fails on one
 * that goes nowhere (scripts/guides/build.mjs). Open guides in a new tab, so people keep their place.
 */
export function guidePath(slug: string, anchor?: string): string {
  return `/guides/${slug}${anchor ? `#${anchor}` : ''}`;
}

/** Every guide. */
export const GUIDES_PATH = '/guides';

/** Guides linked from help hints, by what the hint explains. */
export const GUIDE_LINKS = {
  gettingStarted: guidePath('getting-started'),
  context: guidePath('how-context-works'),
  continuity: guidePath('memory-and-context'),
  expressions: guidePath('expressions'),
  advanced: guidePath('advanced-features'),
  webhooks: guidePath('webhooks'),
  connectors: guidePath('mcp-connectors'),
  remoteSync: guidePath('remote-sync'),
} as const;

export type GuideKey = keyof typeof GUIDE_LINKS;
