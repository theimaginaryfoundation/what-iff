import { HttpErrorResponse } from '@angular/common/http';

import { MCPServerSignInAnswer } from '../models/mcp-server.model';

/** The page a connector's provider sends people back to, through the API's callback. */
export const CONNECTOR_SIGN_IN_PATH = '/connector-sign-in';

const STORAGE_KEY = 'connector_sign_in_answer';
/** The server takes an answer for ten minutes after the sign-in began. */
const MAX_AGE_MS = 10 * 60 * 1000;

/** Reads the answer from the page's fragment: base64url of its JSON (mcpoauth.SignInPageURL). */
export function parseSignInAnswer(fragment: string | null): MCPServerSignInAnswer | null {
  if (!fragment) return null;
  try {
    const bytes = Uint8Array.from(atob(fragment.replace(/-/g, '+').replace(/_/g, '/')), c => c.charCodeAt(0));
    const answer = JSON.parse(new TextDecoder().decode(bytes));
    return typeof answer?.state === 'string' && answer.state ? answer : null;
  } catch {
    return null;
  }
}

/**
 * Whether the same answer may still be taken after this error. The server turns a sign-in down for good
 * with a 400 or a 403; anything else (no network, a server that is restarting, an ended session, a 409
 * while an earlier request is finishing it) says nothing about it. Asked again, the server tells how a
 * sign-in went whose first answer was lost.
 */
export function mayFinishLater(error: unknown): boolean {
  return error instanceof HttpErrorResponse && error.status !== 400 && error.status !== 403;
}

/** Keeps an answer for this tab until it is used, so it isn't lost while the person signs in or tries again. */
export function keepSignInAnswer(answer: MCPServerSignInAnswer): void {
  try {
    sessionStorage.setItem(STORAGE_KEY, JSON.stringify({ answer, at: Date.now() }));
  } catch {
    // Without storage the sign-in has to be started again after signing in.
  }
}

export function keptSignInAnswer(): MCPServerSignInAnswer | null {
  try {
    const kept = JSON.parse(sessionStorage.getItem(STORAGE_KEY) ?? 'null');
    return kept && Date.now() - kept.at < MAX_AGE_MS ? kept.answer : null;
  } catch {
    return null;
  }
}

export function dropSignInAnswer(): void {
  try {
    sessionStorage.removeItem(STORAGE_KEY);
  } catch {
    // Nothing was kept.
  }
}
