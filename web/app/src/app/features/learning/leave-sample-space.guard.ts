import { CanActivateFn } from '@angular/router';

import { inSampleSpace, leaveSampleSpace } from './sample-space/visit';

/** The learning center shows a person's own progress, so opening it ends a visit to the sample space. */
export const leaveSampleSpaceGuard: CanActivateFn = (_route, state) => {
  if (!inSampleSpace()) return true;
  leaveSampleSpace(state.url);
  return false;
};
