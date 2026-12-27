package accountdeletion

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/email"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// recordingSender keeps the codes it was asked to send.
type recordingSender struct {
	email.NoopSender
	codes     []string
	codeErr   error
	scheduled int
	cancelled int
}

func (s *recordingSender) SendAccountDeletionCode(_ context.Context, _ string, d email.AccountDeletionCodeData) error {
	s.codes = append(s.codes, d.Code)
	return s.codeErr
}

func (s *recordingSender) SendAccountDeletionScheduled(context.Context, string, email.AccountDeletionScheduledData) error {
	s.scheduled++
	return nil
}

func (s *recordingSender) SendAccountDeletionCancelled(context.Context, string, email.AccountDeletionCancelledData) error {
	s.cancelled++
	return nil
}

func TestCodeFlow(t *testing.T) {
	resetHooksForTest()
	t.Cleanup(resetHooksForTest)
	ctx := context.Background()
	client, ds := newPurgeTestDB(t)
	id := seedAccount(t, client, "careful")

	sender := &recordingSender{}
	svc := NewService(ds, sender, zap.NewNop(), 0)
	now := time.Now()
	svc.now = func() time.Time { return now }

	st, err := svc.Status(ctx, id)
	require.NoError(t, err)
	require.Equal(t, models.AccountDeletionNone, st.Status)
	require.Equal(t, 14, st.GraceDays)
	require.Equal(t, "c***@example.com", st.EmailHint)
	require.True(t, st.SelfService)

	_, err = svc.Confirm(ctx, id, "000000")
	require.ErrorIs(t, err, ErrCodeInvalid, "no code was sent")

	st, err = svc.SendCode(ctx, id)
	require.NoError(t, err)
	require.Equal(t, models.AccountDeletionAwaitingVerification, st.Status)
	require.Len(t, sender.codes, 1)
	code := sender.codes[0]
	require.Len(t, code, 6)

	var tooSoon *ResendTooSoonError
	_, err = svc.SendCode(ctx, id)
	require.ErrorAs(t, err, &tooSoon)

	_, err = svc.Confirm(ctx, id, wrongCode(code))
	require.ErrorIs(t, err, ErrCodeInvalid)
	st, err = svc.Status(ctx, id)
	require.NoError(t, err)
	require.Equal(t, models.AccountDeletionAwaitingVerification, st.Status, "a wrong code leaves the request open")

	// A resend replaces the code; the old one stops working.
	now = now.Add(ResendInterval + time.Second)
	_, err = svc.SendCode(ctx, id)
	require.NoError(t, err)
	require.Len(t, sender.codes, 2)
	if sender.codes[1] != code {
		_, err = svc.Confirm(ctx, id, code)
		require.ErrorIs(t, err, ErrCodeInvalid)
	}

	st, err = svc.Confirm(ctx, id, " "+sender.codes[1]+" ")
	require.NoError(t, err)
	require.Equal(t, models.AccountDeletionScheduled, st.Status)
	require.WithinDuration(t, now.Add(DefaultGracePeriod), *st.ScheduledFor, time.Second)
	require.Equal(t, 1, sender.scheduled)

	_, err = svc.SendCode(ctx, id)
	require.ErrorIs(t, err, ErrAlreadyScheduled)

	require.NoError(t, svc.Restore(ctx, id))
	require.Equal(t, 1, sender.cancelled)
}

// A code that could not be emailed neither works nor holds up the next request.
func TestUnsentCodeCanBeRequestedAgainAtOnce(t *testing.T) {
	ctx := context.Background()
	client, ds := newPurgeTestDB(t)
	id := seedAccount(t, client, "unmailed")
	sender := &recordingSender{codeErr: errors.New("mail server down")}
	svc := NewService(ds, sender, zap.NewNop(), 0)

	_, err := svc.SendCode(ctx, id)
	require.ErrorIs(t, err, sender.codeErr)
	st, err := svc.Status(ctx, id)
	require.NoError(t, err)
	require.Equal(t, models.AccountDeletionNone, st.Status)
	_, err = svc.Confirm(ctx, id, sender.codes[0])
	require.ErrorIs(t, err, ErrCodeInvalid)

	sender.codeErr = nil
	st, err = svc.SendCode(ctx, id)
	require.NoError(t, err)
	require.Equal(t, models.AccountDeletionAwaitingVerification, st.Status)
}

// hangUpStore cancels the request's context as a change commits, like a client that disconnects.
type hangUpStore struct {
	*datastore.Datastore
	hangUp context.CancelFunc
}

func (s *hangUpStore) ScheduleAccountDeletion(ctx context.Context, userID uuid.UUID, codeHash string, maxAttempts int, requestedAt, scheduledFor time.Time) (*models.AccountDeletionRecord, error) {
	defer s.hangUp()
	return s.Datastore.ScheduleAccountDeletion(ctx, userID, codeHash, maxAttempts, requestedAt, scheduledFor)
}

func (s *hangUpStore) ScheduleAccountDeletionDirect(ctx context.Context, userID uuid.UUID, emailHash string, requestedAt, scheduledFor time.Time, claimOwner string, claimUntil time.Time) (*models.AccountDeletionRecord, error) {
	defer s.hangUp()
	return s.Datastore.ScheduleAccountDeletionDirect(ctx, userID, emailHash, requestedAt, scheduledFor, claimOwner, claimUntil)
}

func (s *hangUpStore) RestoreAccountDeletion(ctx context.Context, userID uuid.UUID, now time.Time) (*models.AccountDeletionRecord, error) {
	defer s.hangUp()
	return s.Datastore.RestoreAccountDeletion(ctx, userID, now)
}

// The account is locked or unlocked once the change commits, so the hooks run even when the
// request is gone by then.
func TestHooksRunAfterTheRequestIsGone(t *testing.T) {
	resetHooksForTest()
	t.Cleanup(resetHooksForTest)
	client, ds := newPurgeTestDB(t)
	var ran []string
	RegisterHook(Hook{
		Name: "billing",
		OnSchedule: func(ctx context.Context, _ Event) (map[string]string, error) {
			ran = append(ran, "schedule")
			return map[string]string{"paused": "sub_1"}, ctx.Err()
		},
		OnRestore: func(ctx context.Context, ev Event) error {
			ran = append(ran, "restore "+ev.Refs["paused"])
			return ctx.Err()
		},
	})
	sender := &recordingSender{}
	store := &hangUpStore{Datastore: ds}
	svc := NewService(store, sender, zap.NewNop(), 0)
	// request runs fn as one request, which is cancelled as fn's change commits.
	request := func(fn func(ctx context.Context) error) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		store.hangUp = cancel
		require.NoError(t, fn(ctx))
		require.Error(t, ctx.Err())
	}

	owner := seedAccount(t, client, "leaver")
	_, err := svc.SendCode(context.Background(), owner)
	require.NoError(t, err)
	request(func(ctx context.Context) error {
		_, err := svc.Confirm(ctx, owner, sender.codes[0])
		return err
	})
	request(func(ctx context.Context) error { return svc.Restore(ctx, owner) })

	provisioned := seedAccount(t, client, "provisioned")
	request(func(ctx context.Context) error {
		_, err := svc.ScheduleWithoutCode(ctx, provisioned)
		return err
	})
	require.Equal(t, []string{"schedule", "restore sub_1", "schedule"}, ran)
	rec, err := ds.GetAccountDeletion(context.Background(), provisioned)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"paused": "sub_1"}, rec.Refs)
	require.Equal(t, 1, sender.scheduled)
	require.Equal(t, 1, sender.cancelled)
}

func TestTooManyWrongCodesVoidTheCode(t *testing.T) {
	ctx := context.Background()
	client, ds := newPurgeTestDB(t)
	id := seedAccount(t, client, "guesser")
	sender := &recordingSender{}
	svc := NewService(ds, sender, zap.NewNop(), 0)
	_, err := svc.SendCode(ctx, id)
	require.NoError(t, err)
	code := sender.codes[0]
	for i := 0; i < MaxCodeAttempts; i++ {
		_, err = svc.Confirm(ctx, id, wrongCode(code))
		require.ErrorIs(t, err, ErrCodeInvalid)
	}
	_, err = svc.Confirm(ctx, id, code)
	require.ErrorIs(t, err, ErrCodeInvalid, "the right code no longer works")
}

func TestExpiredCodeIsRefused(t *testing.T) {
	ctx := context.Background()
	client, ds := newPurgeTestDB(t)
	id := seedAccount(t, client, "slow")
	sender := &recordingSender{}
	svc := NewService(ds, sender, zap.NewNop(), 0)
	_, err := svc.SendCode(ctx, id)
	require.NoError(t, err)
	svc.now = func() time.Time { return time.Now().Add(CodeTTL + time.Minute) }
	_, err = svc.Confirm(ctx, id, sender.codes[0])
	require.ErrorIs(t, err, ErrCodeInvalid)
}

func TestHookCanRefuseSelfService(t *testing.T) {
	resetHooksForTest()
	t.Cleanup(resetHooksForTest)
	ctx := context.Background()
	client, ds := newPurgeTestDB(t)
	id := seedAccount(t, client, "managed")
	RegisterHook(Hook{
		Name: "tenant",
		SelfService: func(_ context.Context, userID uuid.UUID) (bool, string, error) {
			return false, "Your organisation manages this account", nil
		},
	})
	svc := NewService(ds, &recordingSender{}, zap.NewNop(), 0)
	st, err := svc.Status(ctx, id)
	require.NoError(t, err)
	require.False(t, st.SelfService)
	require.Equal(t, "Your organisation manages this account", st.Reason)

	var refused *NotSelfServiceError
	_, err = svc.SendCode(ctx, id)
	require.ErrorAs(t, err, &refused)
}

func TestParallelWrongCodesCannotExceedTheCap(t *testing.T) {
	ctx := context.Background()
	client, ds := newPurgeTestDB(t)
	id := seedAccount(t, client, "racer")
	sender := &recordingSender{}
	svc := NewService(ds, sender, zap.NewNop(), 0)
	_, err := svc.SendCode(ctx, id)
	require.NoError(t, err)
	code := sender.codes[0]

	const guesses = 4 * MaxCodeAttempts
	var wg sync.WaitGroup
	for i := 0; i < guesses; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := svc.Confirm(ctx, id, wrongCode(code))
			assert.ErrorIs(t, err, ErrCodeInvalid)
		}()
	}
	wg.Wait()

	rec, err := ds.GetAccountDeletion(ctx, id)
	require.NoError(t, err)
	require.Equal(t, MaxCodeAttempts, rec.CodeAttempts, "every guess spends an attempt, and none past the cap")
	_, err = svc.Confirm(ctx, id, code)
	require.ErrorIs(t, err, ErrCodeInvalid, "the right code no longer works")
}

func TestFailingSelfServiceHookDoesNotBreakStatus(t *testing.T) {
	resetHooksForTest()
	t.Cleanup(resetHooksForTest)
	ctx := context.Background()
	client, ds := newPurgeTestDB(t)
	id := seedAccount(t, client, "outage")
	hookErr := errors.New("partner API down")
	RegisterHook(Hook{
		Name: "tenant",
		SelfService: func(context.Context, uuid.UUID) (bool, string, error) {
			return false, "", hookErr
		},
	})
	svc := NewService(ds, &recordingSender{}, zap.NewNop(), 0)
	st, err := svc.Status(ctx, id)
	require.NoError(t, err, "the settings screen still loads")
	require.False(t, st.SelfService)
	require.Equal(t, msgSelfServiceUnavailable, st.Reason)

	_, err = svc.SendCode(ctx, id)
	require.ErrorIs(t, err, hookErr, "starting a deletion still refuses")
}

func wrongCode(code string) string {
	if code == "999999" {
		return "000000"
	}
	return "999999"
}

func TestEmailHashIsKeyed(t *testing.T) {
	a := NewService(nil, nil, zap.NewNop(), 0).WithEmailHashSecret("secret-a").emailKey
	b := NewService(nil, nil, zap.NewNop(), 0).WithEmailHashSecret("secret-b").emailKey
	require.NotEmpty(t, a)
	require.Equal(t, EmailHash(a, "Gori@Example.com "), EmailHash(a, "gori@example.com"), "normalised before hashing")
	require.NotEqual(t, EmailHash(a, "gori@example.com"), EmailHash(b, "gori@example.com"))
	require.NotEqual(t, EmailHash(a, "gori@example.com"), EmailHash(nil, "gori@example.com"),
		"a keyed hash is not the plain sha256 anyone could compute")
}

func TestResendWaitRoundsUp(t *testing.T) {
	require.Equal(t, 1, (&ResendTooSoonError{RetryAfter: 10 * time.Millisecond}).Seconds())
	require.Equal(t, 30, (&ResendTooSoonError{RetryAfter: 30 * time.Second}).Seconds())
}
