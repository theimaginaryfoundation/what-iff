import { Injectable, inject } from '@angular/core';
import { HttpClient } from '@angular/common/http';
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
  providedIn: 'root'
})
export class ToolService {
  private http = inject(HttpClient);
  private apiUrl = `${environment.apiUrl}/tools`;

  listTools(): Observable<ToolMeta[]> {
    return this.http.get<ToolMeta[]>(this.apiUrl);
  }
}
