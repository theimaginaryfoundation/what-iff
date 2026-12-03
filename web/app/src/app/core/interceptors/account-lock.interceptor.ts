import { HttpErrorResponse, HttpInterceptorFn } from '@angular/common/http';
import { inject } from '@angular/core';
import { Router } from '@angular/router';
import { catchError, throwError } from 'rxjs';

import { ACCOUNT_DELETION_ROUTE, ACCOUNT_PENDING_DELETION_CODE } from '../models/account-deletion.model';

/** Whether an error is the API refusing a request because the account is scheduled for deletion. */
export function isAccountPendingDeletionError(error: unknown): boolean {
  return (
    error instanceof HttpErrorResponse &&
    error.status === 403 &&
    (error.error as { code?: unknown } | null)?.code === ACCOUNT_PENDING_DELETION_CODE
  );
}

/**
 * Sends a locked account (scheduled for deletion) to the restore screen: once the deletion is
 * confirmed, every API call but the restore ones answers 403 account_pending_deletion, wherever
 * in the app it was made. The error still reaches the caller.
 */
export const accountLockInterceptor: HttpInterceptorFn = (req, next) => {
  const router = inject(Router);
  return next(req).pipe(
    catchError((error: unknown) => {
      if (isAccountPendingDeletionError(error) && !router.url.startsWith(ACCOUNT_DELETION_ROUTE)) {
        void router.navigateByUrl(ACCOUNT_DELETION_ROUTE);
      }
      return throwError(() => error);
    }),
  );
};
