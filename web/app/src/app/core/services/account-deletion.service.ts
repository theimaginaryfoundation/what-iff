import { HttpClient } from '@angular/common/http';
import { Injectable, inject } from '@angular/core';
import { Observable } from 'rxjs';

import { environment } from '../../../environments/environment';
import { AccountDeletionStatus } from '../models/account-deletion.model';

/**
 * Self-service account deletion: an emailed code confirms it, the account is then locked for the
 * grace period (restorable), and deleted after it.
 */
@Injectable({ providedIn: 'root' })
export class AccountDeletionService {
  private readonly http = inject(HttpClient);
  private readonly apiUrl = `${environment.apiUrl}/account/deletion`;

  status(): Observable<AccountDeletionStatus> {
    return this.http.get<AccountDeletionStatus>(this.apiUrl);
  }

  /** Emails a code to the account's address. */
  sendCode(): Observable<AccountDeletionStatus> {
    return this.http.post<AccountDeletionStatus>(`${this.apiUrl}/code`, {});
  }

  /** Confirms with the emailed code; the account is locked from then on. */
  confirm(code: string): Observable<AccountDeletionStatus> {
    return this.http.post<AccountDeletionStatus>(this.apiUrl, { code });
  }

  /** Cancels a scheduled deletion. */
  restore(): Observable<AccountDeletionStatus> {
    return this.http.post<AccountDeletionStatus>(`${this.apiUrl}/restore`, {});
  }
}
