import { HttpErrorResponse, HttpInterceptorFn, HttpResponse } from '@angular/common/http';
import { Injectable, Provider } from '@angular/core';
import { delay, from, of, switchMap, throwError } from 'rxjs';

import { ExternalAuthProvider, NoopExternalAuthProvider } from '../../../core/auth/external-auth.provider';
import { ConfirmationService } from '../../../core/services/confirmation.service';
import { environment } from '../../../../environments/environment';
import { inSampleSpace } from './visit';

/** Long enough for spinners to behave as they do with a server, short enough not to wait for. */
const ANSWER_MS = 40;

/**
 * Answers every API call from the sample data. It goes first in the chain and never passes an API
 * call on: what the sample data has no answer for fails here, in the browser.
 */
export const sampleSpaceInterceptor: HttpInterceptorFn = (req, next) => {
  if (!req.url.startsWith(environment.apiUrl)) return next(req);
  return from(import('./sample-backend')).pipe(
    switchMap(backend => {
      const { status, body } = backend.answer(req.method, req.urlWithParams.slice(environment.apiUrl.length), req.body);
      return status < 400
        ? of(new HttpResponse({ status, body, url: req.url })).pipe(delay(ANSWER_MS))
        : throwError(() => new HttpErrorResponse({ status, error: body, url: req.url }));
    }),
  );
};

/** Spread first into the app's interceptors; empty in the real app. */
export const sampleSpaceInterceptors: HttpInterceptorFn[] = inSampleSpace() ? [sampleSpaceInterceptor] : [];

/** Nothing is kept in the sample space, so nobody is asked about changes that are not saved. */
@Injectable()
class SampleConfirmationService extends ConfirmationService {
  override confirmDiscardChanges(): Promise<boolean> {
    return Promise.resolve(true);
  }
}

/** Spread after the build's own auth provider: a visit has no real session to refresh or end. */
export const sampleSpaceProviders: Provider[] = inSampleSpace()
  ? [
      { provide: ExternalAuthProvider, useClass: NoopExternalAuthProvider },
      { provide: ConfirmationService, useClass: SampleConfirmationService },
    ]
  : [];
