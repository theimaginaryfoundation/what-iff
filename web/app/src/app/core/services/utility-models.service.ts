import { HttpClient } from '@angular/common/http';
import { Injectable, inject } from '@angular/core';
import { Observable } from 'rxjs';

import { environment } from '../../../environments/environment';
import { Personality } from '../models/personality.model';
import { UtilityModelChoice, UtilityModels, UtilityRole } from '../models/utility-model.model';

/**
 * The models the account's background work runs on, one per utility role. Each
 * write answers with every role after it. Also the one model a personality's
 * background work can run on instead; those writes answer with the personality.
 */
@Injectable({ providedIn: 'root' })
export class UtilityModelsService {
  private readonly http = inject(HttpClient);
  private readonly baseUrl = `${environment.apiUrl}/utility-models`;

  get(): Observable<UtilityModels> {
    return this.http.get<UtilityModels>(this.baseUrl);
  }

  /** Chooses the account's model for a role, with how it's asked to work. */
  choose(role: UtilityRole, choice: UtilityModelChoice): Observable<UtilityModels> {
    return this.http.put<UtilityModels>(`${this.baseUrl}/${role}`, choice);
  }

  /** Switches a role off: its work stops until a model is chosen again. */
  switchOff(role: UtilityRole): Observable<UtilityModels> {
    return this.http.put<UtilityModels>(`${this.baseUrl}/${role}`, { off: true });
  }

  /** Takes the account's choice for a role back: the server's applies again. Refused where it has none. */
  clear(role: UtilityRole): Observable<UtilityModels> {
    return this.http.delete<UtilityModels>(`${this.baseUrl}/${role}`);
  }

  /** Runs a personality's background work on a model of its own; null follows the account's choices again. */
  setPersonalityModel(personalityId: string, modelId: string | null): Observable<Personality> {
    const url = `${environment.apiUrl}/personality/${personalityId}/background-model`;
    return modelId ? this.http.put<Personality>(url, { model_id: modelId }) : this.http.delete<Personality>(url);
  }
}
