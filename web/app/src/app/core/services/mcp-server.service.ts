import { Injectable, inject } from '@angular/core';
import { HttpClient, HttpErrorResponse } from '@angular/common/http';
import { Observable, throwError } from 'rxjs';
import { catchError } from 'rxjs/operators';
import { environment } from '../../../environments/environment';
import { PaginatedResponse } from '../models/common.model';
import { apiErrorMessage } from '../utils/api-error.helpers';
import {
  MCPServer,
  MCPServerFilters,
  CreateMCPServerRequest,
  UpdateMCPServerRequest,
  TestMCPServerConnectionRequest,
  TestMCPServerConnectionResponse,
  StartMCPServerOAuthRequest,
  StartMCPServerOAuthResponse,
  MCPServerOAuthConfigResponse,
  MCPServerOAuthDiscovery,
  MCPServerSignInAnswer,
  FinishMCPServerOAuthResponse,
} from '../models/mcp-server.model';

@Injectable({
  providedIn: 'root',
})
export class MCPServerService {
  private http = inject(HttpClient);
  private apiUrl = `${environment.apiUrl}/mcp-servers`;

  listMCPServers(page: number = 1, limit: number = 20, filters?: MCPServerFilters): Observable<PaginatedResponse<MCPServer>> {
    const params: any = { page: page.toString(), limit: limit.toString() };
    if (filters?.search) {
      params.search = filters.search;
    }
    return this.http.get<PaginatedResponse<MCPServer>>(this.apiUrl, { params }).pipe(catchError(this.handleError));
  }

  getMCPServer(id: string): Observable<MCPServer> {
    return this.http.get<MCPServer>(`${this.apiUrl}/${id}`).pipe(catchError(this.handleError));
  }

  createMCPServer(request: CreateMCPServerRequest): Observable<MCPServer> {
    return this.http.post<MCPServer>(this.apiUrl, request).pipe(catchError(this.handleError));
  }

  updateMCPServer(id: string, request: UpdateMCPServerRequest): Observable<MCPServer> {
    return this.http.put<MCPServer>(`${this.apiUrl}/${id}`, request).pipe(catchError(this.handleError));
  }

  testMCPServerConnection(request: TestMCPServerConnectionRequest): Observable<TestMCPServerConnectionResponse> {
    return this.http.post<TestMCPServerConnectionResponse>(`${this.apiUrl}/test-connection`, request).pipe(catchError(this.handleError));
  }

  startOAuth(id: string, request?: StartMCPServerOAuthRequest): Observable<StartMCPServerOAuthResponse> {
    return this.http
      .post<StartMCPServerOAuthResponse>(`${this.apiUrl}/${id}/oauth/start`, request || {})
      .pipe(catchError(this.handleError));
  }

  /**
   * Finishes a connector sign-in; the server takes the answer only from the account that started it.
   * Errors are passed through as they came, so the caller can tell whether to try again.
   */
  finishOAuth(answer: MCPServerSignInAnswer): Observable<FinishMCPServerOAuthResponse> {
    return this.http.post<FinishMCPServerOAuthResponse>(`${this.apiUrl}/oauth/finish`, answer);
  }

  /**
   * Reads how to sign in to an MCP server from the server itself. Errors are passed through as
   * they came, so the caller can branch on their code (mcp_oauth_not_required and so on).
   */
  discoverOAuth(serverUrl: string): Observable<MCPServerOAuthDiscovery> {
    return this.http.post<MCPServerOAuthDiscovery>(`${this.apiUrl}/oauth/discover`, { server_url: serverUrl });
  }

  getOAuthConfig(): Observable<MCPServerOAuthConfigResponse> {
    return this.http.get<MCPServerOAuthConfigResponse>(`${this.apiUrl}/oauth/config`).pipe(catchError(this.handleError));
  }

  listActiveForChat(chatId: string): Observable<MCPServer[]> {
    return this.http.get<MCPServer[]>(`${environment.apiUrl}/chat/${chatId}/mcp-servers`).pipe(catchError(this.handleError));
  }

  listAvailableForChat(
    chatId: string,
    page: number = 1,
    limit: number = 10,
    filters?: MCPServerFilters,
  ): Observable<PaginatedResponse<MCPServer>> {
    const params: any = { page: page.toString(), limit: limit.toString() };
    if (filters?.search) {
      params.search = filters.search;
    }
    return this.http
      .get<PaginatedResponse<MCPServer>>(`${environment.apiUrl}/chat/${chatId}/available-mcp-servers`, { params })
      .pipe(catchError(this.handleError));
  }

  addToChat(chatId: string, mcpServerId: string): Observable<void> {
    return this.http.post<void>(`${environment.apiUrl}/chat/${chatId}/mcp-servers/${mcpServerId}`, {}).pipe(catchError(this.handleError));
  }

  removeFromChat(chatId: string, mcpServerId: string): Observable<void> {
    return this.http.delete<void>(`${environment.apiUrl}/chat/${chatId}/mcp-servers/${mcpServerId}`).pipe(catchError(this.handleError));
  }

  deleteMCPServer(id: string): Observable<void> {
    return this.http.delete<void>(`${this.apiUrl}/${id}`).pipe(catchError(this.handleError));
  }

  private handleError(error: HttpErrorResponse): Observable<never> {
    const errorMessage = apiErrorMessage(error, 'An error occurred');
    console.error('MCP Server Service Error:', errorMessage);
    return throwError(() => new Error(errorMessage));
  }
}
