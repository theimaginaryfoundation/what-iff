import type { SampleRoute } from '../features/learning/sample-space/sample-route';

/**
 * Sample answers for the API calls a build's own screens make (swap-point file, ADR 0x068). They
 * are tried before the shared ones. The open-source build adds none. Loaded only in the sample space.
 */
export const EDITION_SAMPLE_ROUTES: readonly SampleRoute[] = [];
