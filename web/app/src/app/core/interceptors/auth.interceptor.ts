import { HttpInterceptorFn, HttpErrorResponse, HttpRequest } from '@angular/common/http';
import { inject } from '@angular/core';
import { catchError, switchMap } from 'rxjs/operators';
import { throwError, from } from 'rxjs';
import { AuthService, isRejectedRefresh } from '../services/auth.service';
import { ExternalAuthProvider } from '../auth/external-auth.provider';
import { LoggerService } from '../services/logger.service';
import { isApiUrl } from '../utils/request-origin.helpers';

export const authInterceptor: HttpInterceptorFn = (req, next) => {
  // Another host gets no token, and its 401 says nothing about this session.
  if (!isApiUrl(req.url)) return next(req);

  const authService = inject(AuthService);
  const externalAuth = inject(ExternalAuthProvider);
  const logger = inject(LoggerService);

  // Try to get a usable token for this request
  return from(
    (async (): Promise<HttpRequest<unknown>> => {
      const storedToken = authService.getAccessToken();
      let accessToken: string | null = storedToken;

      if (externalAuth.available) {
        try {
          const tokens = await externalAuth.fetchSession();
          const sessionIdToken = tokens?.idToken ?? null;

          if (sessionIdToken) {
            authService.syncExternalTokens(tokens, 'while attaching auth header');
            accessToken = authService.getAccessToken() ?? sessionIdToken;
          }
        } catch {
          accessToken = storedToken;
        }
      } else {
        accessToken = storedToken;
      }

      if (!accessToken && authService.hasExternalSession()) {
        accessToken = authService.getAccessToken();
      }

      // Clone request and add authorization header when appropriate
      let authReq: HttpRequest<unknown> = req;
      if (accessToken && !req.url.includes('/user/login') && !req.url.includes('/user/register')) {
        authReq = req.clone({
          headers: req.headers.set('Authorization', `Bearer ${accessToken}`),
        });
      }

      return authReq;
    })(),
  ).pipe(
    switchMap((authReq: HttpRequest<unknown>) =>
      next(authReq).pipe(
        catchError((error: HttpErrorResponse) => {
          // If we get a 401 error and it's not a login/register request, try to refresh the token
          if (
            error.status !== 401 ||
            req.url.includes('/user/login') ||
            req.url.includes('/user/register') ||
            req.url.includes('/user/refresh')
          ) {
            return throwError(() => error);
          }

          // An error of the retried request reaches the caller as it is: the session was just
          // renewed, so even a 401 (a wrong current password, say) is about that request alone.
          const retryWith = (token: string | null) => next(req.clone({ headers: req.headers.set('Authorization', `Bearer ${token}`) }));

          if (authService.hasExternalSession()) {
            return from(externalAuth.fetchSession(true)).pipe(
              // The provider could not be asked, which says nothing about the session: keep it. The
              // caller gets a failed connection and not the 401, which it would take for a rejected
              // session.
              catchError((renewalError: unknown) => {
                logger.error('Could not renew the external session; keeping it', renewalError);
                return throwError(() => new HttpErrorResponse({ status: 0, url: req.url }));
              }),
              switchMap(tokens => {
                // No session: the stored token is the one the server just rejected.
                if (!tokens?.idToken) {
                  void authService.logoutExternal();
                  return throwError(() => error);
                }
                authService.syncExternalTokens(tokens, 'after 401 refresh');
                return retryWith(tokens.idToken);
              }),
            );
          }

          // Another request may have renewed the session while this one was on its way.
          const storedToken = authService.getAccessToken();
          if (storedToken && authReq.headers.get('Authorization') !== `Bearer ${storedToken}`) {
            return retryWith(storedToken);
          }

          // AuthService signs out when the server rejects the refresh token.
          return authService.refreshToken().pipe(
            // A refresh that never got an answer says nothing about the session, so callers must
            // see that failure and not the 401, which they would take for a rejected session.
            catchError((refreshError: unknown) =>
              throwError(() => (refreshError instanceof HttpErrorResponse && !isRejectedRefresh(refreshError) ? refreshError : error)),
            ),
            switchMap(() => retryWith(authService.getAccessToken())),
          );
        }),
      ),
    ),
  );
};
