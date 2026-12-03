import { HttpClient } from '@angular/common/http';
import { Injectable, inject } from '@angular/core';
import { Observable } from 'rxjs';

import { environment } from '../../../environments/environment';
import { ChatExpressionRun } from '../models/personality-media-job.model';

/** An agent's expression runs in a chat, for the chat's candidates cards. */
@Injectable({ providedIn: 'root' })
export class ExpressionRunsService {
  private readonly http = inject(HttpClient);

  list(chatId: string): Observable<ChatExpressionRun[]> {
    return this.http.get<ChatExpressionRun[]>(`${environment.apiUrl}/chat/${chatId}/expression-runs`);
  }
}
