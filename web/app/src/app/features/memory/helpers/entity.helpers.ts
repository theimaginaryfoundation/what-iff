import { entityTextSegments, normalizeEntityName } from '../../../core/utils/entity-links';

export { normalizeEntityName };

/** A run of an entity's text: plain text, or a [[Name]] link to another entity. */
export interface EntitySegment {
  /** What is shown: the text, or the link's shown text ([[Name|shown text]]) or name. */
  text: string;
  link: boolean;
  /** For a link, the entity it names. */
  name?: string;
}

/** Splits entity text into plain runs and [[Name]] links, so links can be followed in the UI. */
export function entitySegments(body: string): EntitySegment[] {
  return entityTextSegments(body).map(segment =>
    segment.kind === 'text' ? { text: segment.text, link: false } : { text: segment.display, link: true, name: segment.name },
  );
}
