import { Observable } from 'rxjs';

import { Personality } from '../models/personality.model';
import type { PersonalityService } from '../services/personality.service';
import { loadAllPages } from './load-all-pages';

/** Every personality the user has, for pickers and lookups, where one left out could not be found. */
export function listAllPersonalities(service: Pick<PersonalityService, 'listPersonalities'>): Observable<Personality[]> {
  return loadAllPages((page, limit) => service.listPersonalities(page, limit));
}
