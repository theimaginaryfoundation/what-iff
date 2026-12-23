import { Injectable, inject } from '@angular/core';
import { HttpClient, HttpParams } from '@angular/common/http';
import { Observable } from 'rxjs';
import { environment } from '@environments/environment';

export interface ToolMeta {
  name: string;
  description: string;
  /** What the tool can do and which options it takes; shown as its tooltip. */
  guide?: string;
  /** The Tools tab section it is listed under (see TOOL_GROUPS); missing means "Other". */
  group?: string;
}

@Injectable({
  providedIn: 'root',
})
export class ToolService {
  private http = inject(HttpClient);
  private apiUrl = `${environment.apiUrl}/tools`;

  /** The tools a thread can switch off. With a chat id, also those only some threads have (posting to a connected channel). */
  listTools(chatId?: string): Observable<ToolMeta[]> {
    return this.http.get<ToolMeta[]>(this.apiUrl, chatId ? { params: new HttpParams().set('chat_id', chatId) } : {});
  }
}
