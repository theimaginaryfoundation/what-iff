import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';

import { GUIDE_LINKS } from '../../../core/constants/guides.constants';
import { SparkleIconComponent } from '../../../shared/ui/icons/icons';
import { TourInviteComponent } from '../../learning/tour-invite.component';

/** Copied threads waiting for a persona (see PersonalityWelcomeComponent.remoteSyncWaiting). */
export interface RemoteSyncWaiting {
  threads: number;
  personas: string[];
}

/**
 * First-run welcome shown on the personalities page when the user has none yet (where the
 * personality-setup guard sends brand-new accounts). Explains what WhatIff is before asking the
 * user to make their first personality, and offers the three ways to start.
 */
import { MarketplaceBrowseLinkComponent } from '../../../extensions/marketplace-browse-link.component';

@Component({
  selector: 'app-personality-welcome',
  standalone: true,
  imports: [SparkleIconComponent, MarketplaceBrowseLinkComponent, TourInviteComponent],
  templateUrl: './personality-welcome.component.html',
  styleUrl: './personality-welcome.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class PersonalityWelcomeComponent {
  /**
   * Shown from the personalities page's "add" card, for an account that already has personalities:
   * the same start options, framed as adding another, with a way back to the grid.
   */
  readonly adding = input(false);
  readonly backToPersonalities = output<void>();
  readonly generate = output<void>();
  readonly createManually = output<void>();
  readonly importData = output<void>();
  /** Offers the new-account starter chooser again (the account chose or skipped it earlier). */
  readonly canChooseStarter = input(false);
  readonly chooseStarter = output<void>();
  /** Offers remote sync (keeping a copy of whatiff.chat threads here) when the server runs it. */
  readonly remoteSyncAvailable = input(false);
  readonly openRemoteSync = output<void>();
  /**
   * Threads remote sync already copied here, and the remote persona names they were written with:
   * creating (or importing) a persona with one of those names gives it those threads.
   */
  readonly remoteSyncWaiting = input<RemoteSyncWaiting | null>(null);

  readonly gettingStartedHref = GUIDE_LINKS.gettingStarted;

  readonly highlights = [
    {
      title: 'Personality-first',
      body: 'Choose who you talk to: a voice, expertise and look of your own, not a generic assistant.',
    },
    {
      title: 'It remembers you',
      body: 'Memories and a scratchpad it updates as you chat, so it learns how you think and work over time.',
    },
    {
      title: 'Yours to see and change',
      body: 'Inspect and edit everything it knows, switch models whenever you like, and export your data.',
    },
  ] as const;
}
