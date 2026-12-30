import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { environment } from '../../../environments/environment';
import { AuthImagePipe } from './auth-image.pipe';

const URL_PATH = `${environment.apiUrl}/image-gallery/i1`;

describe('AuthImagePipe', () => {
  let http: HttpTestingController;
  let pipe: AuthImagePipe;
  let create: ReturnType<typeof vi.spyOn>;
  let revoke: ReturnType<typeof vi.spyOn>;
  let shown: (string | null)[];

  beforeEach(() => {
    vi.useFakeTimers();
    create = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:cover');
    revoke = vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => undefined);
    TestBed.configureTestingModule({ providers: [AuthImagePipe, provideHttpClient(), provideHttpClientTesting()] });
    http = TestBed.inject(HttpTestingController);
    pipe = TestBed.inject(AuthImagePipe);
    shown = [];
  });

  afterEach(() => {
    http.verify();
    vi.restoreAllMocks();
    vi.useRealTimers();
  });

  const show = () => pipe.transform(URL_PATH).subscribe(value => shown.push(value));
  const answer = () => http.expectOne(URL_PATH).flush(new Blob(['x']));
  const fail = (status: number) => http.expectOne(URL_PATH).flush(new Blob([]), { status, statusText: 'failed' });

  it('finds a picture of the API from its path alone', () => {
    pipe.transform('/api/image-gallery/i1').subscribe(value => shown.push(value));
    answer();
    expect(shown).toEqual(['blob:cover']);
  });

  it.each(['https://images.example.com/a.png', '//images.example.com/a.png'])('does not fetch from another site: %s', url => {
    pipe.transform(url).subscribe(value => shown.push(value));
    http.expectNone(() => true);
    expect(shown).toEqual([null]);
  });

  it('fetches a URL once and frees its blob with the view', () => {
    show();
    answer();
    show();
    expect(shown).toEqual(['blob:cover', 'blob:cover']);
    pipe.ngOnDestroy();
    expect(revoke).toHaveBeenCalledExactlyOnceWith('blob:cover');
  });

  it('cancels an image still loading when the view goes away', () => {
    show().unsubscribe();
    const request = http.expectOne(URL_PATH);
    pipe.ngOnDestroy();
    expect(request.cancelled).toBe(true);
    expect(create).not.toHaveBeenCalled();
  });

  it('tries again after a server error, and stops when the view goes away', () => {
    show();
    fail(503);
    vi.advanceTimersByTime(1000);
    answer();
    expect(shown).toEqual(['blob:cover']);

    pipe.transform(URL_PATH + '2').subscribe();
    http.expectOne(URL_PATH + '2').flush(new Blob([]), { status: 503, statusText: 'failed' });
    pipe.ngOnDestroy();
    vi.advanceTimersByTime(60_000);
  });

  it('shows no image after three failed tries, or at once when there is none', () => {
    show();
    fail(503);
    vi.advanceTimersByTime(1000);
    fail(502);
    vi.advanceTimersByTime(2000);
    fail(500);
    expect(shown).toEqual([null]);

    pipe.transform(URL_PATH + '2').subscribe(value => shown.push(value));
    http.expectOne(URL_PATH + '2').flush(new Blob([]), { status: 404, statusText: 'Not Found' });
    vi.advanceTimersByTime(60_000);
    expect(shown).toEqual([null, null]);
  });
});
