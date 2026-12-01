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
  /** Days a confirmed deletion waits before the account is deleted. */
  grace_days: number;
  /** False when this account cannot delete itself here; reason says why. */
  self_service: boolean;
  reason?: string;
}

/** The error code every locked account's request gets (403), except the restore routes. */
export const ACCOUNT_PENDING_DELETION_CODE = 'account_pending_deletion';

/** The wrong / expired code error on confirm. */
export const ACCOUNT_DELETION_CODE_INVALID = 'account_deletion_code_invalid';

/** The route of the restore screen a locked account is sent to. */
export const ACCOUNT_DELETION_ROUTE = '/account-deletion';
