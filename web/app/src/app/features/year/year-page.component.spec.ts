import { HttpErrorResponse, provideHttpClient } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { ActivatedRoute, convertToParamMap, provideRouter } from '@angular/router';
import { BehaviorSubject, of, throwError } from 'rxjs';

import { YearInReview } from '../../core/models/year-review.model';
import { YearReviewService } from '../../core/services/year-review.service';
import { YearPageComponent } from './year-page.component';
import { aYear } from './year.fixture';

describe('YearPageComponent', () => {
  const get = vi.fn();
  let params: BehaviorSubject<ReturnType<typeof convertToParamMap>>;

  function render(year = '2026') {
    params = new BehaviorSubject(convertToParamMap({ year }));
    TestBed.configureTestingModule({
      imports: [YearPageComponent],
      providers: [
        provideRouter([]),
        { provide: ActivatedRoute, useValue: { paramMap: params } },
        { provide: YearReviewService, useValue: { get } },
        provideHttpClient(),
        provideHttpClientTesting(),
      ],
    });
    const fixture = TestBed.createComponent(YearPageComponent);
    fixture.detectChanges();
    return { fixture, el: fixture.nativeElement as HTMLElement };
  }

  const show = (review: YearInReview) => {
    get.mockReturnValue(of(review));
    return render().el;
  };

  beforeEach(() => get.mockReset());

  it('tells the whole year, with links to the threads', () => {
    const el = show(aYear());
    expect(get).toHaveBeenCalledWith(2026);
    expect(el.querySelectorAll('section').length).toBe(5);
    expect(el.querySelector('blockquote')!.textContent).toBe('Morning.');
    const links = [...el.querySelectorAll('a')].map(a => a.getAttribute('href'));
    expect(links).toEqual(expect.arrayContaining(['/chat/c1', '/chat/c2', '/personality/p1']));
  });

  it('leaves out what is empty', () => {
    const el = show(
      aYear({
        days_talked: 1,
        days: [{ date: '2026-12-20', messages: 1 }],
        longest_streak: { days: 1, start: '2026-12-20', end: '2026-12-20' },
        first_message: { date: '2026-12-20' },
        longest_thread: { messages: 1 },
        made: { memories: 0, images: 0, files: 0, entities: 0 },
      }),
    );
    expect(el.querySelector('#year-made, #year-rhythm, blockquote')).toBeNull();
    expect(el.querySelector('a[href^="/chat"]')).toBeNull();
    expect(el.textContent).not.toMatch(/\b0 (messages|days|images)/);
  });

  it('links to the year before only when there is one', () => {
    expect(show(aYear()).querySelector('a[href="/year/2025"]')).toBeNull();
    TestBed.resetTestingModule();
    expect(show(aYear({ has_earlier_year: true })).querySelector('a[href="/year/2025"]')).not.toBeNull();
  });

  it('is friendly about a year without messages', () => {
    expect(show(aYear({ messages_sent: 0 })).querySelector('[data-testid="year-empty"]')).not.toBeNull();
  });

  it('treats a year that is not available as empty, and does not ask for nonsense', () => {
    get.mockReturnValue(throwError(() => new HttpErrorResponse({ status: 404 })));
    expect(render('1999').el.querySelector('[data-testid="year-empty"]')).not.toBeNull();
    TestBed.resetTestingModule();
    get.mockClear();
    expect(render('soon').el.querySelector('[data-testid="year-empty"]')).not.toBeNull();
    expect(get).not.toHaveBeenCalled();
  });

  it('offers another try when loading fails', () => {
    get.mockReturnValueOnce(throwError(() => new HttpErrorResponse({ status: 503 })));
    const { fixture, el } = render();
    expect(el.querySelector('[role="alert"]')).not.toBeNull();
    get.mockReturnValue(of(aYear()));
    el.querySelector('button')!.click();
    fixture.detectChanges();
    expect(el.querySelector('[role="alert"]')).toBeNull();
    expect(el.querySelector('#year-days')).not.toBeNull();
  });

  it('loads again when the year in the address changes', () => {
    get.mockReturnValue(of(aYear()));
    const { fixture } = render();
    params.next(convertToParamMap({ year: '2025' }));
    fixture.detectChanges();
    expect(get).toHaveBeenLastCalledWith(2025);
  });
});
