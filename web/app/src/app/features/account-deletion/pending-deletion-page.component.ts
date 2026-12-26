import { DatePipe } from '@angular/common';
import { ChangeDetectionStrategy, Component, OnInit, inject, signal } from '@angular/core';
import { Router } from '@angular/router';
import { firstValueFrom } from 'rxjs';

import { AccountDeletionStatus } from '../../core/models/account-deletion.model';
import { AccountDeletionService } from '../../core/services/account-deletion.service';
import { AccountExportService } from '../../core/services/account-export.service';
import { AuthService } from '../../core/services/auth.service';
import { ButtonComponent } from '../../shared/ui/button/button.component';

/**
 * The only screen a locked account (scheduled for deletion) sees: when it will be deleted, and
 * the choice to restore it or sign out. Every other API call answers account_pending_deletion,
 * which the account-lock interceptor routes here.
 */
@Component({
  selector: 'app-pending-deletion-page',
  standalone: true,
  imports: [ButtonComponent, DatePipe],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <main class="pending-deletion" data-testid="pending-deletion-page">
      <section class="pending-deletion__card" aria-labelledby="pending-deletion-title">
        @if (loading()) {
          <p class="pending-deletion__muted">Loading…</p>
        } @else if (status()?.status === 'scheduled') {
          <h1 id="pending-deletion-title">Your account is scheduled for deletion</h1>
          <p>
            It will be deleted on
            <strong data-testid="pending-deletion-date">{{ status()!.scheduled_for | date: 'fullDate' }}</strong>
            at {{ status()!.scheduled_for | date: 'shortTime' }}. Until then nothing runs for it: no replies, scheduled jobs, webhooks or
            notifications.
          </p>
          <p class="pending-deletion__muted">
            After that date all of your conversations, memories, personalities and files are permanently deleted. This can't be undone. You
            can still download a copy of your data until then.
          </p>
          <div class="pending-deletion__actions">
            <ui-button variant="primary" data-testid="pending-deletion-restore" [loading]="busy()" (activate)="restore()">
              Restore my account
            </ui-button>
            <ui-button
              variant="secondary"
              data-testid="pending-deletion-export"
              [loading]="exporting()"
              [disabled]="busy() || exportRequested()"
              (activate)="exportData()"
            >
              Download my data
            </ui-button>
            <ui-button variant="ghost" [disabled]="busy()" (activate)="signOut()">Sign out</ui-button>
          </div>
          @if (exportRequested()) {
            <p class="pending-deletion__muted" role="status" data-testid="pending-deletion-export-sent">
              We're preparing your export and will email you a download link.
            </p>
          }
        } @else if (!status()) {
          <h1 id="pending-deletion-title">We couldn't check your account</h1>
          <div class="pending-deletion__actions">
            <ui-button variant="primary" data-testid="pending-deletion-retry" (activate)="load()">Try again</ui-button>
            <ui-button variant="ghost" (activate)="signOut()">Sign out</ui-button>
          </div>
        } @else {
          <h1 id="pending-deletion-title">Your account is not scheduled for deletion</h1>
          <div class="pending-deletion__actions">
            <ui-button variant="primary" (activate)="goHome()">Continue</ui-button>
          </div>
        }
        @if (error()) {
          <p class="pending-deletion__error" role="alert">{{ error() }}</p>
        }
      </section>
    </main>
  `,
  styles: `
    .pending-deletion {
      align-items: center;
      background: var(--bg-base);
      display: flex;
      justify-content: center;
      min-height: 100dvh;
      padding: 1.5rem 1rem;
    }
    .pending-deletion__card {
      background: var(--bg-card);
      border: 1px solid var(--border);
      border-radius: 0.9rem;
      color: var(--text-primary);
      display: flex;
      flex-direction: column;
      gap: 0.85rem;
      max-width: 32rem;
      padding: 1.75rem;
      width: 100%;
    }
    h1 {
      font-size: 1.25rem;
      font-weight: 600;
      margin: 0;
    }
    p {
      line-height: 1.5;
      margin: 0;
    }
    .pending-deletion__muted {
      color: var(--text-secondary);
      font-size: 0.9rem;
    }
    .pending-deletion__actions {
      display: flex;
      flex-wrap: wrap;
      gap: 0.5rem;
      margin-top: 0.5rem;
    }
    .pending-deletion__error {
      color: var(--color-danger);
      font-size: 0.875rem;
    }
  `,
})
export class PendingDeletionPageComponent implements OnInit {
  private readonly deletion = inject(AccountDeletionService);
  private readonly exports = inject(AccountExportService);
  private readonly auth = inject(AuthService);
  private readonly router = inject(Router);

  readonly status = signal<AccountDeletionStatus | null>(null);
  readonly loading = signal(true);
  readonly busy = signal(false);
  readonly error = signal<string | null>(null);
  readonly exporting = signal(false);
  readonly exportRequested = signal(false);

  async ngOnInit(): Promise<void> {
    await this.load();
  }

  async load(): Promise<void> {
    this.loading.set(true);
    this.error.set(null);
    try {
      this.status.set(await firstValueFrom(this.deletion.status()));
    } catch {
      this.error.set('Could not load your account’s status. Please try again.');
    } finally {
      this.loading.set(false);
    }
  }

  async restore(): Promise<void> {
    this.busy.set(true);
    this.error.set(null);
    try {
      await firstValueFrom(this.deletion.restore());
      // Reload the profile, so nothing still thinks the account is locked.
      this.auth.checkAuthState();
      await this.router.navigateByUrl('/');
    } catch (err: unknown) {
      const status = (err as { status?: number })?.status;
      this.error.set(
        status === 410
          ? 'Your account’s deletion has already started and can no longer be undone.'
          : 'Could not restore your account. Please try again.',
      );
    } finally {
      this.busy.set(false);
    }
  }

  /** Starts an account export; the link arrives by email, as from the data page. */
  async exportData(): Promise<void> {
    this.exporting.set(true);
    this.error.set(null);
    try {
      await firstValueFrom(this.exports.enqueue());
      this.exportRequested.set(true);
    } catch (err: unknown) {
      // The export service passes the server's message on (e.g. "requested recently").
      this.error.set(err instanceof Error && err.message ? err.message : 'Could not start the export. Please try again.');
    } finally {
      this.exporting.set(false);
    }
  }

  signOut(): void {
    void this.auth.logoutPreferred();
  }

  goHome(): void {
    void this.router.navigateByUrl('/');
  }
}
