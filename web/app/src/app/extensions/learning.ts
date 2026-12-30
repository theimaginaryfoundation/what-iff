import type { Lesson } from '../features/learning/learning.model';

/**
 * The lessons a build adds to the learning center (swap-point file, ADR 0x068).
 *
 * The open-source build adds none. A private build replaces this file with lessons on its own
 * features. A lesson with the id of a shared one takes its place. The sample answers for the
 * screens they show go in `learning-samples.ts`: the learning center loads this file, but not that one.
 */
export const EDITION_LESSONS: readonly Lesson[] = [];
