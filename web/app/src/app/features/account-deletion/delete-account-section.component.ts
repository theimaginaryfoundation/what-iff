import { DatePipe } from '@angular/common';
import { HttpErrorResponse } from '@angular/common/http';
import { ChangeDetectionStrategy, Component, inject, output, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { Router } from '@angular/router';
import { firstValueFrom } from 'rxjs';

import {
  ACCOUNT_DELETION_CODE_INVALID,
  ACCOUNT_DELETION_ROUTE,
  AccountDeletionStatus,
  formatGracePeriod,
} from '../../core/models/account-deletion.model';
import { AccountDeletionService } from '../../core/services/account-deletion.service';
import { ButtonComponent } from '../../shared/ui/button/button.component';

type Step = 'closed' | 'explain' | 'code';

/**
 * "Delete account" in Profile & Settings: explains what happens, emails a code, and schedules the
 * deletion once the code is entered. The account is then locked and the app moves to the restore
 * screen. Self-contained so any build's settings modal can place it (the hosted build's modal is
 * its own template).
 */
@Component({
  selector: 'app-delete-account-section',
  standalone: true,
  imports: [ButtonComponent, DatePipe, FormsModule],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <section class="delete-account" data-testid="delete-account-section" aria-labelledby="delete-account-title">
      <div class="delete-account__row">
        <strong id="delete-account-title">Delete account</strong>
        @if (step() === 'closed') {
          <ui-button variant="danger" size="sm" data-testid="delete-account-start" (activate)="start()">Delete account</ui-button>
        }
      </div>

      @if (step() !== 'closed') {
        <div class="delete-account__panel">
          @if (status(); as st) {
            @if (!st.self_service) {
              <p data-testid="delete-account-not-self-service">{{ st.reason || 'This account cannot be deleted here.' }}</p>
              <div class="delete-account__actions">
                <ui-button variant="ghost" size="sm" (activate)="cancel()">Close</ui-button>
              </div>
            } @else if (step() === 'explain') {
              <p>
                Deleting your account locks it straight away and deletes it for good after {{ grace(st) }}: every conversation, memory,
                personality, file and connection. Until then you can sign in and restore it, or export your data.
              </p>
              <p class="delete-account__muted">
                You may want to
                <button type="button" class="delete-account__link" (click)="exportFirst.emit()">export your data</button> first.
              </p>
              <p class="delete-account__muted" data-testid="delete-account-why-code">
                To confirm, we'll email a code to {{ st.email_hint || 'your address' }}. This protects you: it makes sure nobody can delete
                your account with just a signed-in session.
              </p>
              <div class="delete-account__actions">
                <ui-button variant="danger" size="sm" data-testid="delete-account-send-code" [loading]="busy()" (activate)="sendCode()">
                  Email me a code
                </ui-button>
                <ui-button variant="ghost" size="sm" [disabled]="busy()" (activate)="cancel()">Cancel</ui-button>
              </div>
            } @else {
              <p>
                Enter the code we sent to {{ st.email_hint || 'your address' }}.
                @if (st.code_expires_at) {
                  It works until {{ st.code_expires_at | date: 'shortTime' }}.
                }
              </p>
              <label class="delete-account__field">
                <span>Code</span>
                <input
                  type="text"
                  inputmode="numeric"
                  autocomplete="one-time-code"
                  maxlength="6"
                  data-testid="delete-account-code"
                  [(ngModel)]="code"
                  (keydown.enter)="confirm()"
                />
              </label>
              <div class="delete-account__actions">
                <ui-button
                  variant="danger"
                  size="sm"
                  data-testid="delete-account-confirm"
                  [loading]="busy()"
                  [disabled]="code.trim().length !== 6"
                  (activate)="confirm()"
                >
                  Delete my account
                </ui-button>
                <ui-button variant="ghost" size="sm" [disabled]="busy()" (activate)="sendCode()">Send a new code</ui-button>
                <ui-button variant="ghost" size="sm" [disabled]="busy()" (activate)="cancel()">Cancel</ui-button>
              </div>
            }
          } @else if (!error()) {
            <p class="delete-account__muted">Loading…</p>
          }
          @if (error()) {
            <p class="delete-account__error" role="alert" data-testid="delete-account-error">{{ error() }}</p>
            @if (!status()) {
              <div class="delete-account__actions">
                <ui-button variant="secondary" size="sm" data-testid="delete-account-retry" (activate)="start()">Try again</ui-button>
                <ui-button variant="ghost" size="sm" data-testid="delete-account-close" (activate)="cancel()">Close</ui-button>
              </div>
            }
          }
        </div>
      }
    </section>
  `,
  styles: `
    .delete-account {
      border: 1px solid var(--border);
      border-radius: 0.6rem;
      display: flex;
      flex-direction: column;
      gap: 0.75rem;
      padding: 0.75rem 1rem;
    }
    .delete-account__row {
      align-items: center;
      display: flex;
      gap: 0.75rem;
      justify-content: space-between;
    }
    .delete-account__panel {
      display: flex;
      flex-direction: column;
      gap: 0.6rem;
    }
    p {
      color: var(--text-primary);
      font-size: 0.875rem;
      line-height: 1.5;
      margin: 0;
    }
    .delete-account__muted {
      color: var(--text-secondary);
    }
    .delete-account__link {
      background: none;
      border: 0;
      color: var(--text-link, var(--cta));
      cursor: pointer;
      font: inherit;
      padding: 0;
      text-decoration: underline;
    }
    .delete-account__field {
      display: flex;
      flex-direction: column;
      gap: 0.25rem;
      max-width: 12rem;
    }
    .delete-account__field span {
      color: var(--text-secondary);
      font-size: 0.78rem;
    }
    .delete-account__field input {
      background: var(--bg-input);
      border: 1px solid var(--border);
      border-radius: 0.45rem;
      color: var(--text-primary);
      font-size: 1rem;
      letter-spacing: 0.2em;
      padding: 0.4rem 0.6rem;
    }
    .delete-account__actions {
      display: flex;
      flex-wrap: wrap;
      gap: 0.5rem;
    }
    .delete-account__error {
      color: var(--color-danger);
    }
  `,
})
export class DeleteAccountSectionComponent {
  private readonly deletion = inject(AccountDeletionService);
  private readonly router = inject(Router);

  /** Asked to export first; the host closes itself and opens the data page. */
  readonly exportFirst = output<void>();
  /** The deletion was scheduled; the host should close (the app moves to the restore screen). */
  readonly scheduled = output<void>();

  readonly step = signal<Step>('closed');
  readonly status = signal<AccountDeletionStatus | null>(null);
  readonly busy = signal(false);
  readonly error = signal<string | null>(null);
  code = '';

  async start(): Promise<void> {
    this.step.set('explain');
    this.error.set(null);
    try {
      const st = await firstValueFrom(this.deletion.status());
      this.status.set(st);
      if (st.status === 'awaiting_verification') {
        this.step.set('code');
      }
    } catch {
      this.error.set('Could not load your account’s status. Please try again.');
    }
  }

  async sendCode(): Promise<void> {
    this.busy.set(true);
    this.error.set(null);
    try {
      this.status.set(await firstValueFrom(this.deletion.sendCode()));
      this.code = '';
      this.step.set('code');
    } catch (err: unknown) {
      this.error.set(messageOf(err, 'Could not send the code. Please try again.'));
    } finally {
      this.busy.set(false);
    }
  }

  async confirm(): Promise<void> {
    const code = this.code.trim();
    if (code.length !== 6 || this.busy()) return;
    this.busy.set(true);
    this.error.set(null);
    try {
      await firstValueFrom(this.deletion.confirm(code));
      this.scheduled.emit();
      await this.router.navigateByUrl(ACCOUNT_DELETION_ROUTE);
    } catch (err: unknown) {
      const invalid = err instanceof HttpErrorResponse && (err.error as { code?: string } | null)?.code === ACCOUNT_DELETION_CODE_INVALID;
      this.error.set(
        invalid
          ? 'That code is wrong or has expired. Check it, or send a new one.'
          : messageOf(err, 'Could not delete the account. Please try again.'),
      );
    } finally {
      this.busy.set(false);
    }
  }

  grace(st: AccountDeletionStatus): string {
    return formatGracePeriod(st.grace_seconds ?? st.grace_days * 86400);
  }

  cancel(): void {
    this.step.set('closed');
    this.error.set(null);
    this.code = '';
  }
}

function messageOf(err: unknown, fallback: string): string {
  if (err instanceof HttpErrorResponse) {
    const message = (err.error as { message?: unknown } | null)?.message;
    if (typeof message === 'string' && message) return message;
  }
  return fallback;
}
