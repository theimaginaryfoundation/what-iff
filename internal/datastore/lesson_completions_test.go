package datastore

import (
	"context"
	"database/sql"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLessonCompletions(t *testing.T) {
	ds, cleanup := newTestDatastore(t, createGeneratedTestSchema)
	defer cleanup()
	ctx, owner, other := context.Background(), uuid.New(), uuid.New()
	createTestUser(t, ds, owner)
	createTestUser(t, ds, other)

	// The older lesson sorts last by id, so the order can only come from the time.
	first, err := ds.dbClient.LessonCompletion.Create().
		SetUserID(owner).SetLessonID("zebra").SetCreatedAt(time.Now().Add(-time.Hour)).
		Save(ctx)
	require.NoError(t, err)
	require.NoError(t, ds.AddLessonCompletion(ctx, owner, "apple"))
	require.NoError(t, ds.AddLessonCompletion(ctx, other, "apple"))

	require.NoError(t, ds.AddLessonCompletion(ctx, owner, "zebra"), "a repeat is not an error")
	kept, err := ds.dbClient.LessonCompletion.Get(ctx, first.ID)
	require.NoError(t, err)
	assert.True(t, first.CreatedAt.Equal(kept.CreatedAt), "a repeat keeps the first completion's time, and so its place")

	ids, err := ds.ListLessonCompletions(ctx, owner)
	require.NoError(t, err)
	assert.Equal(t, []string{"zebra", "apple"}, ids)
	ids, err = ds.ListLessonCompletions(ctx, other)
	require.NoError(t, err)
	assert.Equal(t, []string{"apple"}, ids)
}

func TestAddLessonCompletionConcurrently(t *testing.T) {
	// SQLite's shared in-memory database refuses a second writer instead of waiting for it.
	oneConnection := func(_ *testing.T, db *sql.DB) { db.SetMaxOpenConns(1) }
	ds, cleanup := newTestDatastore(t, oneConnection, createGeneratedTestSchema)
	defer cleanup()
	ctx, owner := context.Background(), uuid.New()
	createTestUser(t, ds, owner)

	errs := make([]error, 8)
	var wg sync.WaitGroup
	for i := range errs {
		// WaitGroup.Go (Go 1.25) does its own Add and Done.
		wg.Go(func() { errs[i] = ds.AddLessonCompletion(ctx, owner, "first-look") })
	}
	wg.Wait()
	for _, err := range errs {
		assert.NoError(t, err)
	}
	ids, err := ds.ListLessonCompletions(ctx, owner)
	require.NoError(t, err)
	assert.Equal(t, []string{"first-look"}, ids)
}
