import type { Lesson } from '../learning.model';
import { ConstellationComponent } from '../learn-page/constellation.component';
import { TOUR_ANCHORS } from '../tour/tour-anchors';
import { CHAPTERS, LESSONS, SHARED_LESSONS, withEditionLessons } from '.';

const words = (text: string): number => text.split(/\s+/).length;

describe('the lessons', () => {
  it('start with the first look, then follow the chapters', () => {
    expect(LESSONS[0].id).toBe('first-look');
    expect([...new Set(LESSONS.slice(1).map(lesson => lesson.chapter))]).toEqual(CHAPTERS.map(chapter => chapter.id));
  });

  it('have ids of their own that the server accepts', () => {
    const ids = LESSONS.map(lesson => lesson.id);
    expect(new Set(ids).size).toBe(ids.length);
    for (const id of ids) expect(id).toMatch(/^[a-z0-9]+(-[a-z0-9]+)*$/);
  });

  for (const lesson of LESSONS) {
    it(`"${lesson.title}" is short enough to finish`, () => {
      expect(lesson.stops.length).toBeGreaterThan(2);
      expect(lesson.stops.length).toBeLessThanOrEqual(7);
      expect(new Set(lesson.stops.map(stop => stop.id)).size).toBe(lesson.stops.length);
      for (const stop of lesson.stops) {
        expect(words(stop.title), stop.title).toBeLessThanOrEqual(9);
        expect(words(stop.body), stop.title).toBeLessThanOrEqual(48);
      }
    });
  }

  it('use every anchor there is', () => {
    const used = new Set(
      [...SHARED_LESSONS, ...LESSONS]
        .flatMap(lesson => lesson.stops)
        .flatMap(stop => [stop, stop.phone])
        .flatMap(where => [where?.anchor, where?.close, ...(where?.open ?? [])]),
    );
    expect(Object.keys(TOUR_ANCHORS).filter(id => !used.has(id as keyof typeof TOUR_ANCHORS))).toEqual([]);
  });
});

describe('withEditionLessons', () => {
  const lesson = (id: string, chapter: Lesson['chapter'], title = id): Lesson => ({
    id,
    chapter,
    title,
    summary: '',
    minutes: 1,
    stops: [],
    tryIt: { label: '', route: '/' },
  });
  const shared = [lesson('a', 'first'), lesson('b', 'basics'), lesson('c', 'doing')];

  it("puts a build's lesson in the place of the shared one, and a new one at the end of its chapter", () => {
    const all = withEditionLessons(shared, [lesson('b', 'basics', 'Ours'), lesson('d', 'basics')]);
    expect(all.map(l => l.title)).toEqual(['a', 'Ours', 'd', 'c']);
  });
});

describe('the constellations', () => {
  it('have a star for every lesson', () => {
    for (const chapter of CHAPTERS) {
      const lessons = LESSONS.filter(lesson => lesson.chapter === chapter.id);
      expect(ConstellationComponent.room(chapter.id), chapter.title).toBeGreaterThanOrEqual(lessons.length);
    }
  });
});
