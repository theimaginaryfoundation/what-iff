/** Where the account is in self-service deletion (GET /account/deletion). */
export type AccountDeletionState = 'none' | 'awaiting_verification' | 'scheduled' | 'purged';

export interface AccountDeletionStatus {
  status: AccountDeletionState;
  /** When the account will be deleted; set while scheduled. */
  scheduled_for?: string;
  /** When the deletion was confirmed; set while scheduled. */
  requested_at?: string;
  /** When the emailed code stops working; set while awaiting verification. */
  code_expires_at?: string;
  /** The masked address the code goes to, e.g. "g***@example.com". */
  email_hint?: string;
  /** Whole days a confirmed deletion waits before the account is deleted (0 under a day). */
  grace_days: number;
  /** The grace period exactly, in seconds; word it with formatGracePeriod. */
  grace_seconds: number;
  /** False when this account cannot delete itself here; reason says why. */
  self_service: boolean;
  reason?: string;
}

/** The error code every locked account's request gets (403), except the restore routes. */
export const ACCOUNT_PENDING_DELETION_CODE = 'account_pending_deletion';

/** The wrong / expired code error on confirm. */
export const ACCOUNT_DELETION_CODE_INVALID = 'account_deletion_code_invalid';

/**
 * Words a grace period: "14 days", "1 day", "3 hours", "5 minutes". Deployments testing the purge
 * run it in minutes, so a whole-day count alone would read "0 days".
 */
export function formatGracePeriod(seconds: number): string {
  const units: [number, string][] = [
    [86400, 'day'],
    [3600, 'hour'],
    [60, 'minute'],
  ];
  for (const [size, name] of units) {
    if (seconds >= size) {
      const n = Math.floor(seconds / size);
      return `${n} ${name}${n === 1 ? '' : 's'}`;
    }
  }
  const n = Math.max(1, Math.floor(seconds));
  return `${n} second${n === 1 ? '' : 's'}`;
}

/** The route of the restore screen a locked account is sent to. */
export const ACCOUNT_DELETION_ROUTE = '/account-deletion';
