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

/** Keeps an answer for this tab while the person signs in, so it isn't lost on the way. */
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
