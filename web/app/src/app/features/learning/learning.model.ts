import type { Anchor } from './tour/tour-anchors';

/**
 * A lesson of the learning center (ADR 0x068): a short tour over the sample space, then one thing
 * to try in the person's own account.
 */
export interface Lesson {
  /** Saved with a person's progress. Never rename one: add a new id instead. */
  readonly id: string;
  readonly chapter: ChapterId;
  readonly title: string;
  /** What the person can do afterwards, in one line. */
  readonly summary: string;
  readonly minutes: number;
  readonly stops: readonly TourStop[];
  readonly tryIt: TryIt;
  /** The guide with the details, as a path from `guidePath()`. */
  readonly guide?: string;
}

/** `first` holds the one lesson everybody is offered before the chapters. */
export type ChapterId = 'first' | 'basics' | 'control' | 'doing';

export interface Chapter {
  readonly id: ChapterId;
  readonly title: string;
  readonly summary: string;
}

/** What to do for real once the tour is over, in the person's own account. */
export interface TryIt {
  readonly label: string;
  readonly route: string;
  readonly queryParams?: Readonly<Record<string, string>>;
  /** Shows the list of threads at /chat, where the last open one would come up otherwise. */
  readonly threadList?: boolean;
}

/** How a stop gets its target on screen. */
export interface StopTarget {
  /** What the stop points at. Left out for a stop about the whole screen. */
  readonly anchor?: Anchor;
  /** Clicked in order, the way a person would get there, until the target is on screen. */
  readonly open?: readonly Anchor[];
  /** Clicked when the tour moves on, to close what the stop opened. */
  readonly close?: Anchor;
}

export interface TourStop extends StopTarget {
  /** Unique within the lesson. */
  readonly id: string;
  /** The screen it is on, as a path in the sample space. */
  readonly route: string;
  readonly title: string;
  readonly body: string;
  /** Something harmless to try on this stop. */
  readonly tryThis?: string;
  /** Where the target is on phones and small tablets, when it is somewhere else there. */
  readonly phone?: StopTarget;
}
