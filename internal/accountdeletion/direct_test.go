package accountdeletion

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
	"go.uber.org/zap"
)

// The immediate deletion purges at once and still leaves the tombstone, with the hooks' refs.
func TestDeleteNowPurgesAndLeavesATombstone(t *testing.T) {
	resetHooksForTest()
	t.Cleanup(resetHooksForTest)
	ctx := context.Background()
	client, ds := newPurgeTestDB(t)
	t.Setenv("LOCAL_FILE_STORE_DIR", t.TempDir())
	files, err := storage.NewFileStore(ctx, "", "", zap.NewNop())
	require.NoError(t, err)

	gone := seedAccount(t, client, "hasty")
	kept := seedAccount(t, client, "patient")
	before := countRows(t, client, kept)
	RegisterHook(Hook{Name: "billing", OnPurge: func(context.Context, Event) (map[string]string, error) {
		return map[string]string{"stripe_customer_id": "cus_9"}, nil
	}})

	svc := NewService(ds, nil, zap.NewNop(), 0).WithEmailHashSecret("s")
	require.NoError(t, svc.DeleteNow(ctx, gone, NewPurger(ds, files, zap.NewNop())))

	require.Equal(t, rowCounts{}, countRows(t, client, gone))
	require.Equal(t, before, countRows(t, client, kept))
	tomb, err := ds.GetAccountDeletion(ctx, gone)
	require.NoError(t, err)
	require.Equal(t, models.AccountDeletionPurged, tomb.Status)
	require.Equal(t, EmailHash(svc.emailKey, "hasty@example.com"), tomb.EmailHash)
	require.Equal(t, "cus_9", tomb.Refs["stripe_customer_id"])
	require.Empty(t, tomb.ClaimedBy)
}

// A partner's deletion locks the account without a code and can be restored like any other.
func TestScheduleWithoutCodeLocksAndRestores(t *testing.T) {
	resetHooksForTest()
	t.Cleanup(resetHooksForTest)
	ctx := context.Background()
	client, ds := newPurgeTestDB(t)
	id := seedAccount(t, client, "provisioned")

	svc := NewService(ds, nil, zap.NewNop(), time.Hour)
	when, err := svc.ScheduleWithoutCode(ctx, id)
	require.NoError(t, err)
	require.WithinDuration(t, time.Now().Add(time.Hour), when, time.Minute)
	require.ErrorIs(t, ds.RefuseIfAccountPendingDeletion(ctx, id), datastore.ErrAccountPendingDeletion)

	_, err = svc.ScheduleWithoutCode(ctx, id)
	require.ErrorIs(t, err, ErrAlreadyScheduled)

	require.NoError(t, svc.Restore(ctx, id))
	require.NoError(t, ds.RefuseIfAccountPendingDeletion(ctx, id))
}

// A failing schedule hook leaves the deletion scheduled and is recorded on the request, where an
// admin view can show it.
func TestScheduleHookFailureIsRecorded(t *testing.T) {
	resetHooksForTest()
	t.Cleanup(resetHooksForTest)
	ctx := context.Background()
	client, ds := newPurgeTestDB(t)
	id := seedAccount(t, client, "unlucky")
	RegisterHook(Hook{Name: "billing", OnSchedule: func(context.Context, Event) (map[string]string, error) {
		return nil, errors.New("stripe is down")
	}})

	svc := NewService(ds, nil, zap.NewNop(), time.Hour)
	_, err := svc.ScheduleWithoutCode(ctx, id)
	require.NoError(t, err)
	rec, err := ds.GetAccountDeletion(ctx, id)
	require.NoError(t, err)
	require.Equal(t, models.AccountDeletionScheduled, rec.Status)
	require.Equal(t, "stripe is down", rec.Refs[ScheduleHookFailedRef("billing")])
}

// An error can quote another service's answer. What is kept of it has to be text the database takes.
func TestShortErrorIsStorableText(t *testing.T) {
	require.Equal(t, strings.Repeat("a", 199), shortError(errors.New(strings.Repeat("a", 199)+"é and more")), "no half character at the cut")
	require.Equal(t, "bad \uFFFD byte", shortError(errors.New("bad \x00\xff byte")))
}

func TestDeleteNowOfAMissingAccount(t *testing.T) {
	ctx := context.Background()
	_, ds := newPurgeTestDB(t)
	svc := NewService(ds, nil, zap.NewNop(), 0)
	err := svc.DeleteNow(ctx, uuid.New(), NewPurger(ds, nil, zap.NewNop()))
	require.ErrorIs(t, err, datastore.ErrUserNotFound)
}
