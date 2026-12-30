import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideZonelessChangeDetection, signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { Subject } from 'rxjs';

import { environment } from '../../../../environments/environment';
import { AuthService } from '../../../core/services/auth.service';
import { LearningService } from '../learning.service';
import { LESSONS } from '../lessons';
import { finishedLessons, forgetFinished, noteFinished } from '../sample-space/visit';
import { LearnPageComponent } from './learn-page.component';

const URL = `${environment.apiUrl}/learning`;

describe('LearnPageComponent', () => {
  let http: HttpTestingController;
  let fixture: ComponentFixture<LearnPageComponent>;
  const currentUser = signal<{ id: string } | null>(null);
  const getUserProfile = vi.fn();

  beforeEach(() => {
    currentUser.set({ id: 'me' });
    TestBed.configureTestingModule({
      providers: [
        provideZonelessChangeDetection(),
        provideHttpClient(),
        provideHttpClientTesting(),
        { provide: AuthService, useValue: { currentUser, getUserProfile } },
      ],
    });
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    http.verify();
    forgetFinished(finishedLessons());
  });

  const text = (testId: string): string =>
    fixture.nativeElement.querySelector(`[data-testid="${testId}"]`)?.textContent.replace(/\s+/g, ' ').trim() ?? '';

  /** A finished lesson is sent once it is known whose page this is. */
  const saving = () => vi.waitFor(() => http.expectOne(`${URL}/complete`));

  /** Until the page has shown the progress, or that there is none. */
  async function settled(): Promise<void> {
    const learning = TestBed.inject(LearningService);
    await vi.waitFor(() => expect(learning.loaded() || learning.failed()).toBe(true));
    await fixture.whenStable();
  }

  async function open(completed: string[], rewards: Record<string, number> = {}): Promise<void> {
    fixture = TestBed.createComponent(LearnPageComponent);
    fixture.detectChanges();
    http.expectOne(URL).flush({ completed, rewards });
    await settled();
  }

  it('offers a newcomer the first look, and says nothing of credits where lessons pay none', async () => {
    await open([]);
    expect(text('learn-start')).toBe('Show me around');
    expect(text('learn-progress')).toBe(`0 of ${LESSONS.length} lessons done`);
    expect(fixture.nativeElement.textContent).not.toContain('credits still to earn');
  });

  it('offers the next open lesson and adds up what is left to earn', async () => {
    await open(['first-look', LESSONS[1].id], { [LESSONS[2].id]: 80, [LESSONS[3].id]: 80 });
    expect(fixture.nativeElement.querySelector('#learn-next').textContent).toBe(LESSONS[2].title);
    expect(text('learn-progress')).toContain('160 credits still to earn');
  });

  it('starts the lesson that is clicked', async () => {
    const start = vi.spyOn(TestBed.inject(LearningService), 'start').mockResolvedValue();
    await open([]);
    fixture.nativeElement.querySelector('[data-testid="lesson-jobs"]').click();
    expect(start).toHaveBeenCalledWith(LESSONS.find(lesson => lesson.id === 'jobs'));
  });

  it('saves the lessons this account finished in the sample space, and leaves those of others', async () => {
    noteFinished({ lesson: 'first-look', account: 'me' });
    noteFinished({ lesson: 'jobs', account: 'someone-else' });
    fixture = TestBed.createComponent(LearnPageComponent);
    fixture.detectChanges();
    const save = await saving();
    expect(save.request.body).toEqual({ lesson_id: 'first-look' });
    save.flush({ completed: ['first-look'], rewards: {}, granted_credits: 40 });
    await vi.waitFor(() => http.expectOne(URL).flush({ completed: ['first-look'], rewards: {} }));
    await settled();
    expect(text('learn-news')).toBe('First look is done. 40 credits are on your account.');
    expect(finishedLessons()).toEqual([{ lesson: 'jobs', account: 'someone-else' }]);
  });

  it('waits for the profile, which is still on its way right after a tour', async () => {
    currentUser.set(null);
    const profile = new Subject<{ id: string }>();
    getUserProfile.mockReturnValue(profile);
    noteFinished({ lesson: 'first-look', account: 'me' });
    fixture = TestBed.createComponent(LearnPageComponent);
    fixture.detectChanges();
    http.expectNone(`${URL}/complete`);
    profile.next({ id: 'me' });
    (await saving()).flush({ completed: ['first-look'], rewards: {}, granted_credits: 0 });
    await vi.waitFor(() => http.expectOne(URL).flush({ completed: ['first-look'], rewards: {} }));
    await settled();
    expect(text('learn-progress')).toContain('1 of');
    expect(finishedLessons()).toEqual([]);
  });

  it('does not repeat old news on the next visit', async () => {
    TestBed.inject(LearningService).news.set({ lessons: ['first-look'], credits: 40 } as never);
    await open(['first-look']);
    expect(text('learn-news')).toBe('');
  });

  it('keeps a finished lesson for next time when it could not be saved, and still shows the lessons', async () => {
    noteFinished({ lesson: 'first-look', account: 'me' });
    fixture = TestBed.createComponent(LearnPageComponent);
    fixture.detectChanges();
    (await saving()).flush(null, { status: 500, statusText: 'No' });
    await settled();
    expect(finishedLessons()).toHaveLength(1);
    expect(fixture.nativeElement.querySelector('[role="alert"]').textContent).toContain("couldn't be loaded");
    expect(fixture.nativeElement.querySelectorAll('.learn__lesson')).toHaveLength(LESSONS.length - 1);
  });

  it('drops a lesson the server refuses, so it cannot hold up the page for good', async () => {
    noteFinished({ lesson: 'No such id', account: 'me' });
    fixture = TestBed.createComponent(LearnPageComponent);
    fixture.detectChanges();
    (await saving()).flush(null, { status: 400, statusText: 'No' });
    await vi.waitFor(() => http.expectOne(URL).flush({ completed: [], rewards: {} }));
    await settled();
    expect(finishedLessons()).toEqual([]);
    expect(text('learn-news')).toBe('');
    expect(text('learn-progress')).toContain('0 of');
  });
});
