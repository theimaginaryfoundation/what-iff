import { ChangeDetectionStrategy, Component, computed, inject } from '@angular/core';

import { GUIDES_PATH } from '../../../core/constants/guides.constants';
import { BadgeComponent } from '../../../shared/ui/badge/badge.component';
import { ButtonComponent } from '../../../shared/ui/button/button.component';
import { ClockIconComponent, StarIconComponent } from '../../../shared/ui/icons/icons';
import type { ChapterId, Lesson } from '../learning.model';
import { LearningService } from '../learning.service';
import { CHAPTERS, LESSONS } from '../lessons';
import { ConstellationComponent } from './constellation.component';

/** The learning center (ADR 0x068): short tours over sample data, and how far the person has got. */
@Component({
  selector: 'app-learn-page',
  standalone: true,
  imports: [BadgeComponent, ButtonComponent, ClockIconComponent, ConstellationComponent, StarIconComponent],
  templateUrl: './learn-page.component.html',
  styleUrl: './learn-page.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class LearnPageComponent {
  readonly learning = inject(LearningService);
  protected readonly guidesPath = GUIDES_PATH;
  protected readonly total = LESSONS.length;

  readonly done = computed(() => LESSONS.filter(lesson => this.isDone(lesson)).length);
  /** The first lesson still open, in the order they are meant to be taken. */
  readonly upNext = computed(() => LESSONS.find(lesson => !this.isDone(lesson)) ?? null);
  readonly chapters = computed(() =>
    CHAPTERS.map(chapter => {
      const lessons = LESSONS.filter(lesson => lesson.chapter === chapter.id);
      return { ...chapter, lessons, lit: lessons.map(lesson => this.isDone(lesson)) };
    }),
  );
  readonly heroLit = computed(() => [this.done() > 0]);
  /** The finished ones first: how far along, not which. */
  readonly stars = computed(() => LESSONS.map((_, i) => i < this.done()));
  /** What the open lessons still pay together. */
  readonly creditsLeft = computed(() => LESSONS.reduce((sum, lesson) => sum + this.reward(lesson), 0));
  readonly newsTitles = computed(() =>
    (this.learning.news()?.lessons ?? []).map(id => LESSONS.find(lesson => lesson.id === id)?.title).filter(title => !!title),
  );

  constructor() {
    // The service outlives this page, and yesterday's news is not news.
    this.learning.news.set(null);
    void this.learning.load();
  }

  isDone(lesson: Lesson): boolean {
    return this.learning.completed().has(lesson.id);
  }

  reward(lesson: Lesson): number {
    return this.isDone(lesson) ? 0 : (this.learning.rewards()[lesson.id] ?? 0);
  }

  doneIn(chapter: { readonly id: ChapterId; readonly lit: readonly boolean[] }): number {
    return chapter.lit.filter(Boolean).length;
  }

  start(lesson: Lesson): void {
    void this.learning.start(lesson);
  }
}
