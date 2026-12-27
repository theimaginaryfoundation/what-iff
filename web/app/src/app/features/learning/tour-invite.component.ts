import { ChangeDetectionStrategy, Component, computed, effect, inject, input, signal, untracked } from '@angular/core';

import { AuthService } from '../../core/services/auth.service';
import { ButtonComponent } from '../../shared/ui/button/button.component';
import { GraduationCapIconComponent } from '../../shared/ui/icons/icons';
import { LearningService } from './learning.service';
import { inSampleSpace } from './sample-space/visit';

/** How long an account counts as new: long enough to come back to after a first look around. */
const NEW_ACCOUNT_DAYS = 30;
const DISMISSED_KEY_PREFIX = 'tourInviteDismissed:';

/**
 * Offers the first tour, for the places a newcomer lands (ADR 0x068). It shows for a new account
 * until that finishes a lesson or says "Not now", which is remembered in this browser.
 */
@Component({
  selector: 'app-tour-invite',
  standalone: true,
  imports: [ButtonComponent, GraduationCapIconComponent],
  template: `
    @if (shown()) {
      <section class="invite" aria-labelledby="tour-invite-title" data-testid="tour-invite">
        <ui-graduation-cap-icon class="invite__icon" [size]="22" aria-hidden="true" />
        <div class="invite__copy">
          <h3 id="tour-invite-title" class="invite__title">New here? Take the two-minute tour</h3>
          <p class="invite__body">
            See what WhatIff can do, with sample data you can click around in.
            @if (!always()) {
              It stays under the cap at the top of the sidebar.
            }
          </p>
        </div>
        <div class="invite__actions">
          <ui-button variant="primary" size="sm" data-testid="tour-invite-start" (activate)="start()">Show me around</ui-button>
          @if (!always()) {
            <button type="button" class="invite__dismiss" data-testid="tour-invite-dismiss" (click)="dismiss()">Not now</button>
          }
        </div>
      </section>
    }
  `,
  styles: `
    :host {
      display: block;
      container-type: inline-size;
    }

    /* The same night sky as the learning center, in both themes. */
    .invite {
      display: grid;
      grid-template-columns: auto minmax(0, 1fr) auto;
      gap: 0.5rem 0.875rem;
      align-items: center;
      max-width: 42rem;
      margin-inline: auto;
      padding: 0.875rem 1rem;
      border-radius: 0.75rem;
      background: linear-gradient(120deg, #14142e, #35306e);
      color: #fff;
      text-align: left;
    }

    .invite__icon {
      color: #ffe3a3;
    }

    .invite__title,
    .invite__body {
      margin: 0;
    }

    .invite__title {
      font-size: var(--text-base);
      font-weight: 600;
    }

    .invite__body {
      font-size: var(--text-sm);
      color: rgb(255 255 255 / 85%);
    }

    .invite__actions {
      display: flex;
      gap: 0.75rem;
      align-items: center;
    }

    .invite__dismiss {
      padding: 0.375rem 0.25rem;
      border: none;
      background: none;
      color: rgb(255 255 255 / 85%);
      font-size: var(--text-sm);
      cursor: pointer;
    }

    .invite__dismiss:hover {
      color: #fff;
      text-decoration: underline;
    }

    .invite__dismiss:focus-visible {
      border-radius: 0.25rem;
      outline: 2px solid #fff;
      outline-offset: 2px;
    }

    @container (max-width: 34rem) {
      .invite {
        grid-template-columns: auto minmax(0, 1fr);
      }

      .invite__actions {
        grid-column: 2;
      }
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class TourInviteComponent {
  /** For a page only a newcomer sees: show it whatever the account did, and leave out "Not now". */
  readonly always = input(false);

  private readonly learning = inject(LearningService);
  private readonly user = inject(AuthService).currentUser;
  private readonly touring = inSampleSpace();
  private readonly dismissedNow = signal(false);

  /** A new account that has not turned the invitation down. Whether it took a tour already is still to be asked. */
  private readonly candidate = computed(() => {
    const user = this.user();
    if (this.touring || !user || this.dismissedNow()) return false;
    const age = Date.now() - Date.parse(user.created_at);
    return age < NEW_ACCOUNT_DAYS * 24 * 60 * 60 * 1000 && !wasDismissed(user.id);
  });

  protected readonly shown = computed(() => {
    if (this.always()) return !this.touring;
    return this.candidate() && this.learning.loaded() && this.learning.completed().size === 0;
  });

  constructor() {
    effect(() => {
      if (this.always() || !this.candidate()) return;
      untracked(() => {
        if (!this.learning.loaded()) void this.learning.load();
      });
    });
  }

  protected start(): void {
    void this.learning.startFirst();
  }

  protected dismiss(): void {
    const user = this.user();
    this.dismissedNow.set(true);
    try {
      if (user) localStorage.setItem(DISMISSED_KEY_PREFIX + user.id, '1');
    } catch {
      // Without storage it stays away until the next page load.
    }
  }
}

function wasDismissed(userId: string): boolean {
  try {
    return localStorage.getItem(DISMISSED_KEY_PREFIX + userId) !== null;
  } catch {
    return false;
  }
}
