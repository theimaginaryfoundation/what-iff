import { EDITION_LESSONS } from '../../../extensions/learning';
import type { Chapter, ChapterId, Lesson } from '../learning.model';
import { HISTORY, MEMORY, PERSONALITY, THREAD } from './basics';
import { COST, MODELS, UNDO } from './control';
import { CONNECTORS, JOBS_LESSON, MAKING, SKILLS_MODES, THINKING } from './doing';
import { FIRST_LOOK } from './first-look';

export const CHAPTERS: readonly Chapter[] = [
  { id: 'basics', title: 'Settle in', summary: 'Here to talk? This is all you need.' },
  { id: 'control', title: 'Stay in control', summary: 'What it costs, what it did, and how to undo it.' },
  { id: 'doing', title: 'Put it to work', summary: 'Connect it, schedule it, teach it.' },
];

export const SHARED_LESSONS: readonly Lesson[] = [
  FIRST_LOOK,
  HISTORY,
  THREAD,
  MEMORY,
  PERSONALITY,
  MODELS,
  COST,
  UNDO,
  CONNECTORS,
  JOBS_LESSON,
  SKILLS_MODES,
  MAKING,
  THINKING,
];

/** Every lesson of this build, in the order to take them. */
export const LESSONS: readonly Lesson[] = withEditionLessons(SHARED_LESSONS, EDITION_LESSONS);

/** A build's lesson takes the place of the shared one with the same id; a new one joins the end of its chapter. */
export function withEditionLessons(shared: readonly Lesson[], edition: readonly Lesson[]): Lesson[] {
  const lessons = shared.map(lesson => edition.find(own => own.id === lesson.id) ?? lesson);
  const added = edition.filter(own => !shared.some(lesson => lesson.id === own.id));
  const order: readonly ChapterId[] = ['first', ...CHAPTERS.map(chapter => chapter.id)];
  return order.flatMap(chapter => [...lessons, ...added].filter(lesson => lesson.chapter === chapter));
}
