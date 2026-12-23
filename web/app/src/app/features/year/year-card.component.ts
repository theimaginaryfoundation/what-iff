import { ChangeDetectionStrategy, Component, computed, inject, signal } from '@angular/core';
import { RouterLink } from '@angular/router';

import { AuthService } from '../../core/services/auth.service';
import { IconButtonComponent } from '../../shared/ui';
import { XIconComponent } from '../../shared/ui/icons/icons';
import { yearOnOffer, yearToOpen } from './year-dates';

const DISMISSED_KEY = 'yearCardDismissed';

/**
 * Offers "Your year" around New Year (15 December to 31 January). Dismissing hides it for that year,
 * on this device. Accounts made after the year ended are not offered one they were not here for.
 */
@Component({
  selector: 'app-year-card',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [RouterLink, IconButtonComponent, XIconComponent],
  template: `
    @if (year(); as y) {
      <aside class="year-card" aria-label="Your year" data-testid="year-card">
        <p>
          <a [routerLink]="['/year', y]">Your {{ y }} is ready to look back on</a>
          <span>The days you talked, who with, and where it started.</span>
        </p>
        <ui-icon-button size="xs" ariaLabel="Hide this" (activate)="dismiss()"><ui-x-icon [size]="14" /></ui-icon-button>
      </aside>
    }
  `,
  styleUrl: './year-card.component.scss',
})
export class YearCardComponent {
  private readonly user = inject(AuthService).currentUser;
  private readonly dismissed = signal(readDismissed());

  protected readonly year = computed(() => {
    const year = yearOnOffer(new Date());
    if (!year || this.dismissed() === String(year)) return null;
    return yearToOpen(new Date(), this.user()?.created_at) === year ? year : null;
  });

  protected dismiss(): void {
    const year = String(this.year());
    this.dismissed.set(year);
    try {
      localStorage.setItem(DISMISSED_KEY, year);
    } catch {
      // Storage unavailable: it stays hidden for this visit.
    }
  }
}

function readDismissed(): string | null {
  try {
    return localStorage.getItem(DISMISSED_KEY);
  } catch {
    return null;
  }
}
