import type { StopTarget } from '../learning.model';
import type { Anchor } from '../tour/tour-anchors';

type PanelTab = 'Scratchpad' | 'Memories' | 'Tools' | 'Files' | 'Context';

const RAIL_LABEL: Record<PanelTab, string> = {
  Scratchpad: 'Open scratchpad',
  Memories: 'Open memories',
  Tools: 'Open tools',
  Files: 'Open files',
  Context: 'Open context breakdown',
};

/**
 * A target in the panel beside a thread. On a computer a rail of buttons opens it (the button of
 * the tab that is already open would close it); on a phone it is a sheet with tabs of its own.
 */
export function inPanel(tab: PanelTab, anchor: Anchor, then: readonly Anchor[] = []): StopTarget & { phone: StopTarget } {
  return {
    anchor,
    open: [{ css: `.chat-page__context-rail button[aria-label^="${RAIL_LABEL[tab]}"]:not([aria-current="true"])` }, ...then],
    phone: {
      anchor,
      open: ['panelToggle', { css: '.context-panel__primary-tabs button', text: tab }, ...then],
      close: 'panelClose',
    },
  };
}

/** A target in the "Thread settings" pop-over of the message box. It closes on any click outside it, so each stop opens it. */
export function inThreadSettings(anchor: Anchor): StopTarget {
  return { anchor, open: ['threadSettings'] };
}
