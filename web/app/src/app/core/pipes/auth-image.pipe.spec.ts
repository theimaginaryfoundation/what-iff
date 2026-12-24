import { provideZonelessChangeDetection } from '@angular/core';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { firstValueFrom } from 'rxjs';

import { environment } from '../../../environments/environment';
import { AuthImagePipe } from './auth-image.pipe';

describe('AuthImagePipe', () => {
  let pipe: AuthImagePipe;
  let backend: HttpTestingController;

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [provideZonelessChangeDetection(), provideHttpClient(), provideHttpClientTesting(), AuthImagePipe],
    });
    pipe = TestBed.inject(AuthImagePipe);
    backend = TestBed.inject(HttpTestingController);
    vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:picture');
    vi.spyOn(URL, 'revokeObjectURL').mockReturnValue(undefined);
  });

  afterEach(() => {
    backend.verify();
    vi.restoreAllMocks();
  });

  it.each(['/api/image-gallery/i1', `${environment.apiUrl}/image-gallery/i1`])('fetches an API picture: %s', async url => {
    const picture = firstValueFrom(pipe.transform(url));
    backend.expectOne(`${environment.apiUrl}/image-gallery/i1`).flush(new Blob(['x']));
    await expect(picture).resolves.toBe('blob:picture');
  });

  it.each(['https://images.example.com/a.png', '//images.example.com/a.png'])('does not fetch from another site: %s', async url => {
    await expect(firstValueFrom(pipe.transform(url))).resolves.toBeNull();
    backend.expectNone(() => true);
  });
});
