import { CanActivateChildFn, Router } from '@angular/router';
import { inject } from '@angular/core';
import { catchError, map, of, switchMap } from 'rxjs';

import { StarterOnboardingService } from '../services/starter-onboarding.service';
import { PersonalityPresenceService } from '../services/personality-presence.service';

/** Routes reachable before the user has created their first personality. */
const EXEMPT_PATH_PREFIXES = [
  '/personality',
  '/personalities',
  '/profile',
  '/subscription',
  '/billing',
  '/usage',
  // Import/restore must be available before a user has a personality (fresh users
  // may want to restore an export or import history first). /experimental → /data.
  '/data',
  '/experimental',
  // Tools holds remote sync, the other way to bring history in: a fresh
  // self-hosted account may want its whatiff.chat threads before making anything.
  '/integrations',
  // The learning center shows what the app is, so it must open before there is anything in it.
  '/learn',
];

function isExemptPath(url: string | undefined | null): boolean {
  if (!url) {
    return false;
  }
  const path = url.split('?')[0].split('#')[0];
  return EXEMPT_PATH_PREFIXES.some(prefix => path === prefix || path.startsWith(`${prefix}/`));
}

/**
 * Ensures users with zero personalities get somewhere they can make or choose one before using
 * chat and other app features: the starter chooser (`/welcome`) while new-account onboarding is
 * pending (ADR 0x057), otherwise the personalities page in setup mode (the wizard). When
 * onboarding could not be read, the chooser too: it says so and offers a retry, the wizard and
 * signing out, where the wizard would quietly skip a brand-new account's chooser.
 */
export const personalitySetupGuard: CanActivateChildFn = (_route, state) => {
  if (isExemptPath(state.url ?? '')) {
    return true;
  }

  const presence = inject(PersonalityPresenceService);
  const onboarding = inject(StarterOnboardingService);
  const router = inject(Router);
  const wizard = () => router.createUrlTree(['/personality'], { queryParams: { setup: '1' } });

  // Answers synchronously once a personality is known to exist, so ordinary navigations
  // do not wait on the network (#348).
  return presence.hasPersonality().pipe(
    switchMap(has => {
      if (has) {
        return of(true);
      }
      // Only an account with no personality pays for this read.
      return onboarding
        .load()
        .pipe(
          map(o =>
            o.unreachable || (o.status === 'pending' && o.catalogue?.categories?.length) ? router.createUrlTree(['/welcome']) : wizard(),
          ),
        );
    }),
    catchError(err => {
      console.error('personalitySetupGuard: failed to load personalities', err);
      return of(wizard());
    }),
  );
};
