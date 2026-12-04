package models

import (
	"time"

	"github.com/google/uuid"
)

// AccountDeletionState is where an account is in self-service deletion.
type AccountDeletionState string

const (
	// AccountDeletionNone: no deletion requested (or the last one expired unconfirmed).
	AccountDeletionNone AccountDeletionState = "none"
	// AccountDeletionAwaitingVerification: a code was emailed and has not been entered yet.
	AccountDeletionAwaitingVerification AccountDeletionState = "awaiting_verification"
	// AccountDeletionScheduled: confirmed; the account is locked until it is purged or restored.
	AccountDeletionScheduled AccountDeletionState = "scheduled"
	// AccountDeletionPurged: the account's data is gone; only the tombstone remains.
	AccountDeletionPurged AccountDeletionState = "purged"
)

// AccountDeletionRecord is the stored account_deletions row (datastore <-> accountdeletion).
type AccountDeletionRecord struct {
	ID            uuid.UUID
	UserID        uuid.UUID
	Status        AccountDeletionState
	EmailHash     string
	CodeHash      string
	CodeExpiresAt *time.Time
	CodeAttempts  int
	CodeSentAt    *time.Time
	RequestedAt   *time.Time
	ScheduledFor  *time.Time
	PurgedAt      *time.Time
	Refs          map[string]string
	ClaimedBy     string
	ClaimedUntil  *time.Time
	PurgeAttempts int
	LastError     string
	CreatedAt     time.Time
}

// AccountDeletionStatusResponse is GET /account/deletion.
type AccountDeletionStatusResponse struct {
	Status AccountDeletionState `json:"status"`
	// ScheduledFor is when the account will be deleted; set while scheduled.
	ScheduledFor *time.Time `json:"scheduled_for,omitempty"`
	// RequestedAt is when the deletion was confirmed; set while scheduled.
	RequestedAt *time.Time `json:"requested_at,omitempty"`
	// CodeExpiresAt is when the emailed code stops working; set while awaiting verification.
	CodeExpiresAt *time.Time `json:"code_expires_at,omitempty"`
	// EmailHint is the masked address the code goes to, e.g. "g***@example.com".
	EmailHint string `json:"email_hint,omitempty"`
	// GraceDays is how long a confirmed deletion waits before the account is purged, in whole days
	// (0 for a grace period under a day, as on a dev deployment testing the purge).
	GraceDays int `json:"grace_days"`
	// GraceSeconds is the same period exactly; clients word it from this.
	GraceSeconds int64 `json:"grace_seconds"`
	// SelfService is false when this account cannot delete itself here (for example an account
	// a partner provisioned, whose deletion the partner manages); Reason says why.
	SelfService bool   `json:"self_service"`
	Reason      string `json:"reason,omitempty"`
}

// ConfirmAccountDeletionRequest is POST /account/deletion.
type ConfirmAccountDeletionRequest struct {
	Code string `json:"code"`
}
