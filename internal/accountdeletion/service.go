// Package accountdeletion is self-service account deletion, Google-style: the owner asks, proves
// it with a code emailed to the account's address, and the account is locked for a grace period
// (14 days by default) during which signing in offers only to restore it. After that the purge
// runner deletes every row and stored object the account owns and leaves a tombstone with no
// content (internal/datastore account_deletions).
//
// The mechanism is all here. A build attaches its own side effects (billing, an external identity
// provider) with RegisterHook, and adds its own tables to the purge through the swap point in
// inventory_ext.go. CheckInventory, run by this package's tests, fails when a table in the schema
// is left out of the purge.
package accountdeletion

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/email"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/utils"
	"go.uber.org/zap"
)

const (
	// DefaultGracePeriod is how long a confirmed deletion waits before the purge.
	DefaultGracePeriod = 14 * 24 * time.Hour
	// CodeTTL is how long an emailed code works.
	CodeTTL = 15 * time.Minute
	// MaxCodeAttempts is how many wrong codes void the current one.
	MaxCodeAttempts = 5
	// ResendInterval is the shortest gap between two codes.
	ResendInterval = time.Minute
	// afterCommitTimeout bounds the hooks, notice and status read that follow a committed change.
	afterCommitTimeout = time.Minute
)

var (
	// ErrCodeInvalid: the code is wrong, expired, used up, or none was sent.
	ErrCodeInvalid = errors.New("the code is wrong or has expired")
	// ErrAlreadyScheduled: the account is already scheduled for deletion.
	ErrAlreadyScheduled = errors.New("the account is already scheduled for deletion")
	// ErrNothingToRestore: no deletion is scheduled.
	ErrNothingToRestore = errors.New("no deletion is scheduled for this account")
	// ErrTooLateToRestore: the purge has started (or is due), so the account cannot be restored.
	ErrTooLateToRestore = errors.New("the account's deletion has already started")
)

// NotSelfServiceError refuses a deletion the account cannot ask for here.
type NotSelfServiceError struct{ Reason string }

func (e *NotSelfServiceError) Error() string {
	return "account deletion is not self-service: " + e.Reason
}

// ResendTooSoonError refuses a new code requested within ResendInterval of the last.
type ResendTooSoonError struct{ RetryAfter time.Duration }

func (e *ResendTooSoonError) Error() string {
	return fmt.Sprintf("a code was just sent; try again in %d seconds", e.Seconds())
}

// Seconds is the wait in whole seconds, rounded up, so a client retrying after it is never early.
// The Retry-After header and the message both use it.
func (e *ResendTooSoonError) Seconds() int {
	return int((e.RetryAfter + time.Second - 1) / time.Second)
}

// Store is the storage the flow needs (internal/datastore).
type Store interface {
	GetUserByID(ctx context.Context, userID uuid.UUID) (*models.UserResponse, error)
	GetAccountDeletion(ctx context.Context, userID uuid.UUID) (*models.AccountDeletionRecord, error)
	StoreAccountDeletionCode(ctx context.Context, userID uuid.UUID, emailHash, codeHash string, sentAt, expiresAt time.Time) error
	DiscardAccountDeletionCode(ctx context.Context, userID uuid.UUID, codeHash string) error
	TakeAccountDeletionCodeAttempt(ctx context.Context, userID uuid.UUID, maxAttempts int, now time.Time) error
	ScheduleAccountDeletion(ctx context.Context, userID uuid.UUID, codeHash string, maxAttempts int, requestedAt, scheduledFor time.Time) (*models.AccountDeletionRecord, error)
	MergeAccountDeletionRefs(ctx context.Context, userID uuid.UUID, refs map[string]string) error
	RestoreAccountDeletion(ctx context.Context, userID uuid.UUID, now time.Time) (*models.AccountDeletionRecord, error)
	ScheduleAccountDeletionDirect(ctx context.Context, userID uuid.UUID, emailHash string, requestedAt, scheduledFor time.Time, claimOwner string, claimUntil time.Time) (*models.AccountDeletionRecord, error)
	FinishAccountDeletionPurge(ctx context.Context, id uuid.UUID, owner string, purgedAt time.Time) error
	AuditAccountDeletion(ctx context.Context, userID uuid.UUID, action, message string, metadata map[string]any)
}

// Service runs the owner-facing flow: status, code, confirm, restore.
type Service struct {
	store  Store
	sender email.Sender
	logger *zap.Logger
	grace  time.Duration
	now    func() time.Time
	// newCode makes a verification code; tests replace it.
	newCode func() (string, error)
	// emailKey keys the tombstone's email hash (WithEmailHashSecret).
	emailKey []byte
}

// NewService builds the flow. A nil sender logs instead of emailing (email.NoopSender); grace <= 0
// means DefaultGracePeriod.
func NewService(store Store, sender email.Sender, logger *zap.Logger, grace time.Duration) *Service {
	if logger == nil {
		logger = zap.NewNop()
	}
	if sender == nil {
		sender = email.NoopSender{Logger: logger}
	}
	if grace <= 0 {
		grace = DefaultGracePeriod
	}
	return &Service{store: store, sender: sender, logger: logger, grace: grace, now: time.Now, newCode: newSixDigitCode}
}

// WithEmailHashSecret keys the tombstone's email hash with a key derived from secret (the server
// uses JWT_SECRET, as share links do), so a stored hash cannot be checked against guessed
// addresses without it. Changing the secret changes the hashes of later deletions only.
func (s *Service) WithEmailHashSecret(secret string) *Service {
	if secret != "" {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte("what-iff account deletion email v1"))
		s.emailKey = mac.Sum(nil)
	}
	return s
}

// msgSelfServiceUnavailable is the reason Status gives when a self-service hook fails.
const msgSelfServiceUnavailable = "Account deletion is unavailable right now. Please try again later."

// GracePeriod is how long a confirmed deletion waits.
func (s *Service) GracePeriod() time.Duration { return s.grace }

// Status reports where the account is in the flow.
func (s *Service) Status(ctx context.Context, userID uuid.UUID) (*models.AccountDeletionStatusResponse, error) {
	u, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := &models.AccountDeletionStatusResponse{
		Status:       models.AccountDeletionNone,
		GraceDays:    int(s.grace / (24 * time.Hour)),
		GraceSeconds: int64(s.grace / time.Second),
		EmailHint:    maskEmail(u.Email),
		SelfService:  true,
	}
	// A failing hook (a partner or billing outage) must not break the settings screen: it shows
	// deletion as unavailable for now. SendCode and Confirm still refuse on the error.
	if allowed, reason, err := s.selfService(ctx, userID); err != nil {
		s.logger.Warn("account deletion: self-service check failed; showing deletion as unavailable",
			zap.String("user_id", userID.String()), zap.Error(err))
		out.SelfService, out.Reason = false, msgSelfServiceUnavailable
	} else if !allowed {
		out.SelfService, out.Reason = false, reason
	}
	rec, err := s.store.GetAccountDeletion(ctx, userID)
	if errors.Is(err, datastore.ErrAccountDeletionNotFound) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	switch rec.Status {
	case models.AccountDeletionScheduled:
		out.Status = models.AccountDeletionScheduled
		out.ScheduledFor = rec.ScheduledFor
		out.RequestedAt = rec.RequestedAt
	case models.AccountDeletionAwaitingVerification:
		if rec.CodeExpiresAt != nil && rec.CodeExpiresAt.After(s.now()) && rec.CodeAttempts < MaxCodeAttempts {
			out.Status = models.AccountDeletionAwaitingVerification
			out.CodeExpiresAt = rec.CodeExpiresAt
		}
	}
	return out, nil
}

// SendCode emails a fresh verification code to the account's address.
func (s *Service) SendCode(ctx context.Context, userID uuid.UUID) (*models.AccountDeletionStatusResponse, error) {
	if allowed, reason, err := s.selfService(ctx, userID); err != nil {
		return nil, err
	} else if !allowed {
		return nil, &NotSelfServiceError{Reason: reason}
	}
	u, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	now := s.now()
	rec, err := s.store.GetAccountDeletion(ctx, userID)
	switch {
	case errors.Is(err, datastore.ErrAccountDeletionNotFound):
	case err != nil:
		return nil, err
	case rec.Status != models.AccountDeletionAwaitingVerification:
		return nil, ErrAlreadyScheduled
	case rec.CodeSentAt != nil && now.Sub(*rec.CodeSentAt) < ResendInterval:
		return nil, &ResendTooSoonError{RetryAfter: ResendInterval - now.Sub(*rec.CodeSentAt)}
	}

	code, err := s.newCode()
	if err != nil {
		return nil, err
	}
	expires := now.Add(CodeTTL)
	hash := codeHash(userID, code)
	if err := s.store.StoreAccountDeletionCode(ctx, userID, EmailHash(s.emailKey, u.Email), hash, now, expires); err != nil {
		if errors.Is(err, datastore.ErrAccountPendingDeletion) {
			return nil, ErrAlreadyScheduled
		}
		return nil, err
	}
	if err := s.sender.SendAccountDeletionCode(ctx, u.Email, email.AccountDeletionCodeData{
		Username:  u.Username,
		Code:      code,
		ExpiresAt: expires,
		GraceDays: int(s.grace / (24 * time.Hour)),
	}); err != nil {
		// The owner never got this code, so it must not make them wait for the next one.
		discardCtx, cancel := afterCommit(ctx)
		defer cancel()
		if derr := s.store.DiscardAccountDeletionCode(discardCtx, userID, hash); derr != nil {
			s.logger.Warn("account deletion: unsent code not discarded", zap.String("user_id", userID.String()), zap.Error(derr))
		}
		return nil, fmt.Errorf("send account-deletion code: %w", err)
	}
	return s.Status(ctx, userID)
}

// Confirm checks the code and schedules the deletion: the account is locked from here on and
// the schedule hooks run.
func (s *Service) Confirm(ctx context.Context, userID uuid.UUID, code string) (*models.AccountDeletionStatusResponse, error) {
	code = strings.TrimSpace(code)
	if allowed, reason, err := s.selfService(ctx, userID); err != nil {
		return nil, err
	} else if !allowed {
		return nil, &NotSelfServiceError{Reason: reason}
	}
	rec, err := s.store.GetAccountDeletion(ctx, userID)
	if errors.Is(err, datastore.ErrAccountDeletionNotFound) {
		return nil, ErrCodeInvalid
	}
	if err != nil {
		return nil, err
	}
	if rec.Status == models.AccountDeletionScheduled {
		return nil, ErrAlreadyScheduled
	}
	now := s.now()
	if rec.Status != models.AccountDeletionAwaitingVerification || rec.CodeHash == "" ||
		rec.CodeExpiresAt == nil || !rec.CodeExpiresAt.After(now) || rec.CodeAttempts >= MaxCodeAttempts {
		return nil, ErrCodeInvalid
	}
	// Spend an attempt before comparing, in one conditional update, so parallel guesses can't all
	// pass the check above: each needs its own attempt, and none is left after MaxCodeAttempts.
	if err := s.store.TakeAccountDeletionCodeAttempt(ctx, userID, MaxCodeAttempts, now); err != nil {
		if errors.Is(err, datastore.ErrAccountDeletionNotFound) {
			return nil, ErrCodeInvalid
		}
		return nil, err
	}
	want := codeHash(userID, code)
	if code == "" || subtle.ConstantTimeCompare([]byte(want), []byte(rec.CodeHash)) != 1 {
		return nil, ErrCodeInvalid
	}

	// Read before the commit: nothing after it may stop the hooks from running.
	u, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	scheduledFor := now.Add(s.grace).UTC()
	scheduled, err := s.store.ScheduleAccountDeletion(ctx, userID, want, MaxCodeAttempts, now.UTC(), scheduledFor)
	if err != nil {
		if errors.Is(err, datastore.ErrAccountDeletionNotFound) {
			return nil, ErrCodeInvalid
		}
		return nil, err
	}
	s.logger.Info("account deletion scheduled",
		zap.String("user_id", userID.String()), zap.Time("scheduled_for", scheduledFor))

	ctx, cancel := afterCommit(ctx)
	defer cancel()
	ev := Event{UserID: userID, Email: u.Email, RequestedAt: now.UTC(), ScheduledFor: scheduledFor, Refs: scheduled.Refs}
	s.runScheduleHooks(ctx, ev)
	if err := s.sender.SendAccountDeletionScheduled(ctx, u.Email, email.AccountDeletionScheduledData{
		Username:     u.Username,
		ScheduledFor: scheduledFor,
	}); err != nil {
		// The deletion stands; the owner saw the date on screen.
		s.logger.Warn("account deletion: scheduled notice not sent", zap.String("user_id", userID.String()), zap.Error(err))
	}
	return s.Status(ctx, userID)
}

// Restore cancels a scheduled deletion and unlocks the account.
func (s *Service) Restore(ctx context.Context, userID uuid.UUID) error {
	// Read before the commit: the request row and its refs are gone after it, so the hooks get no
	// second chance.
	u, err := s.store.GetUserByID(ctx, userID)
	if errors.Is(err, datastore.ErrUserNotFound) {
		return ErrNothingToRestore
	}
	if err != nil {
		return err
	}
	rec, err := s.store.RestoreAccountDeletion(ctx, userID, s.now())
	switch {
	case errors.Is(err, datastore.ErrAccountDeletionNotFound):
		return ErrNothingToRestore
	case errors.Is(err, datastore.ErrAccountDeletionClaimLost):
		return ErrTooLateToRestore
	case err != nil:
		return err
	}
	s.logger.Info("account deletion cancelled", zap.String("user_id", userID.String()))

	ctx, cancel := afterCommit(ctx)
	defer cancel()
	ev := Event{UserID: userID, Email: u.Email, Refs: rec.Refs}
	if rec.RequestedAt != nil {
		ev.RequestedAt = *rec.RequestedAt
	}
	if rec.ScheduledFor != nil {
		ev.ScheduledFor = *rec.ScheduledFor
	}
	for _, h := range registeredHooks() {
		if h.OnRestore == nil {
			continue
		}
		if err := h.OnRestore(ctx, ev); err != nil {
			// The restore stands either way: an owner must always be able to get their account
			// back. The row it would be recorded on is gone, so the audit log keeps the trail.
			s.logger.Error("account deletion: restore hook failed",
				zap.String("hook", h.Name), zap.String("user_id", userID.String()), zap.Error(err))
			s.store.AuditAccountDeletion(ctx, userID, "restore_hook_failed",
				"A restore hook failed after the account was restored",
				map[string]any{"hook": h.Name, "error": shortError(err)})
		}
	}
	if err := s.sender.SendAccountDeletionCancelled(ctx, u.Email, email.AccountDeletionCancelledData{Username: u.Username}); err != nil {
		s.logger.Warn("account deletion: cancellation notice not sent", zap.String("user_id", userID.String()), zap.Error(err))
	}
	return nil
}

// afterCommit is the context for what follows a committed change. The change stands whether or not
// the request that made it is still there, so its hooks must not be cancelled with the request.
func afterCommit(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), afterCommitTimeout)
}

func (s *Service) runScheduleHooks(ctx context.Context, ev Event) {
	for _, h := range registeredHooks() {
		if h.OnSchedule == nil {
			continue
		}
		refs, err := h.OnSchedule(ctx, ev)
		if err != nil {
			// The schedule stands; the failure is kept on the request, where an admin view of
			// pending deletions can show it, and OnPurge does what it needs on its own.
			s.logger.Error("account deletion: schedule hook failed",
				zap.String("hook", h.Name), zap.String("user_id", ev.UserID.String()), zap.Error(err))
			if refs == nil {
				refs = map[string]string{}
			}
			refs[ScheduleHookFailedRef(h.Name)] = shortError(err)
		}
		if len(refs) > 0 {
			if err := s.store.MergeAccountDeletionRefs(ctx, ev.UserID, refs); err != nil {
				s.logger.Error("account deletion: schedule hook refs not saved",
					zap.String("hook", h.Name), zap.String("user_id", ev.UserID.String()), zap.Error(err))
			}
		}
	}
}

// selfService asks every hook whether the account may delete itself here.
func (s *Service) selfService(ctx context.Context, userID uuid.UUID) (bool, string, error) {
	for _, h := range registeredHooks() {
		if h.SelfService == nil {
			continue
		}
		allowed, reason, err := h.SelfService(ctx, userID)
		if err != nil {
			return false, "", err
		}
		if !allowed {
			return false, reason, nil
		}
	}
	return true, "", nil
}

// EmailHash is the tombstone's stand-in for an address: HMAC-SHA256 under key of the trimmed,
// lower-cased email. It answers "was the account for this address deleted?" for someone holding
// the key, without keeping the address, and without the key a stored hash cannot be checked
// against guessed addresses. A nil key (tests, a build without a secret) falls back to plain
// sha256.
func EmailHash(key []byte, addr string) string {
	norm := []byte(strings.ToLower(strings.TrimSpace(addr)))
	if len(key) == 0 {
		sum := sha256.Sum256(norm)
		return hex.EncodeToString(sum[:])
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(norm)
	return hex.EncodeToString(mac.Sum(nil))
}

// ScheduleHookFailedRef is the ref an OnSchedule failure is recorded under.
func ScheduleHookFailedRef(hook string) string { return "schedule_hook_failed:" + hook }

// shortError is an error's text for a ref or an audit row: short, and text the database takes.
func shortError(err error) string {
	return utils.TruncateBytes(utils.StorableText(err.Error()), 200)
}

// codeHash binds the code to the account, so a stored hash says nothing on its own.
func codeHash(userID uuid.UUID, code string) string {
	sum := sha256.Sum256([]byte(userID.String() + ":" + code))
	return hex.EncodeToString(sum[:])
}

func newSixDigitCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

// maskEmail shows enough of an address to recognise it: "g***@example.com".
func maskEmail(addr string) string {
	at := strings.LastIndex(addr, "@")
	if at <= 0 {
		return ""
	}
	return addr[:1] + "***" + addr[at:]
}
