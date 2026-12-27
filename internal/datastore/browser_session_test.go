package datastore

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/schema"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/ent/migrate"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// createBrowserSessionTestSchema makes the table from the ent schema, so its partial unique index
// is the real one.
func createBrowserSessionTestSchema(t *testing.T, db *sql.DB) {
	t.Helper()
	m, err := schema.NewMigrate(entsql.OpenDB(dialect.SQLite, db), schema.WithForeignKeys(false))
	require.NoError(t, err)
	require.NoError(t, m.Create(context.Background(), migrate.BrowserSessionsTable))
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS chats (id uuid PRIMARY KEY)`)
	require.NoError(t, err)
}

func openTestBrowser(t *testing.T, ds *Datastore, userID, chatID uuid.UUID) *models.BrowserSession {
	t.Helper()
	s, err := ds.CreateBrowserSession(context.Background(), &models.BrowserSession{
		UserID: userID, ChatID: chatID, Host: "chromium", ContextID: "ctx", TargetID: "tab",
	})
	require.NoError(t, err)
	return s
}

func TestBrowserSession_OneOpenForEachThread(t *testing.T) {
	ds, cleanup := newTestDatastore(t, createBrowserSessionTestSchema)
	defer cleanup()
	ctx, user, chat := context.Background(), uuid.New(), uuid.New()

	_, err := ds.GetOpenBrowserSession(ctx, user, chat)
	require.ErrorIs(t, err, ErrBrowserSessionNotFound)
	first := openTestBrowser(t, ds, user, chat)
	require.Equal(t, models.BrowserControlAgent, first.Control)
	_, err = ds.CreateBrowserSession(ctx, &models.BrowserSession{UserID: user, ChatID: chat, Host: "chromium"})
	require.ErrorIs(t, err, ErrBrowserSessionExists)

	_, err = ds.GetOpenBrowserSession(ctx, uuid.New(), chat)
	require.ErrorIs(t, err, ErrBrowserSessionNotFound, "another account's browser")

	closed, err := ds.CloseBrowserSession(ctx, first.ID, "closed")
	require.NoError(t, err)
	require.True(t, closed)
	closed, err = ds.CloseBrowserSession(ctx, first.ID, "idle")
	require.NoError(t, err)
	require.False(t, closed, "only the first caller goes on to end the browser")
	require.ErrorIs(t, ds.UpdateBrowserSession(ctx, first.ID, BrowserSessionUpdate{}), ErrBrowserSessionNotFound)

	second := openTestBrowser(t, ds, user, chat)
	require.NotEqual(t, first.ID, second.ID, "a closed one doesn't stand in the way")
	openTestBrowser(t, ds, uuid.New(), uuid.New())
	own, all, err := ds.CountOpenBrowserSessions(ctx, user)
	require.NoError(t, err)
	require.Equal(t, 1, own)
	require.Equal(t, 2, all)
}

func TestBrowserSession_UpdateChangesOnlyWhatIsSet(t *testing.T) {
	ds, cleanup := newTestDatastore(t, createBrowserSessionTestSchema)
	defer cleanup()
	ctx := context.Background()
	s := openTestBrowser(t, ds, uuid.New(), uuid.New())

	control, tab, doc := models.BrowserControlUser, "tab2", "doc"
	require.NoError(t, ds.UpdateBrowserSession(ctx, s.ID, BrowserSessionUpdate{Control: &control, TargetID: &tab}))
	require.NoError(t, ds.UpdateBrowserSession(ctx, s.ID, BrowserSessionUpdate{DocumentID: &doc, ApprovedSites: []string{"shop.test"}}))
	got, err := ds.GetBrowserSession(ctx, s.ID)
	require.NoError(t, err)
	require.Equal(t, models.BrowserControlUser, got.Control)
	require.Equal(t, "tab2", got.TargetID)
	require.Equal(t, "doc", got.DocumentID)
	require.True(t, got.SiteApproved("shop.test"))
	require.False(t, got.SiteApproved("other.test"))
	require.False(t, got.LastUsedAt.Before(s.LastUsedAt))
}

func TestBrowserSession_ATicketWorksOnce(t *testing.T) {
	ds, cleanup := newTestDatastore(t, createBrowserSessionTestSchema)
	defer cleanup()
	ctx := context.Background()
	s := openTestBrowser(t, ds, uuid.New(), uuid.New())

	require.NoError(t, ds.SetBrowserTicket(ctx, s.ID, "old", time.Now().Add(time.Minute)))
	require.NoError(t, ds.SetBrowserTicket(ctx, s.ID, "new", time.Now().Add(time.Minute)))
	_, err := ds.RedeemBrowserTicket(ctx, "old")
	require.ErrorIs(t, err, ErrBrowserSessionNotFound, "a new ticket replaces the old one")
	got, err := ds.RedeemBrowserTicket(ctx, "new")
	require.NoError(t, err)
	require.Equal(t, s.ID, got.ID)
	_, err = ds.RedeemBrowserTicket(ctx, "new")
	require.ErrorIs(t, err, ErrBrowserSessionNotFound)

	require.NoError(t, ds.SetBrowserTicket(ctx, s.ID, "late", time.Now().Add(-time.Second)))
	_, err = ds.RedeemBrowserTicket(ctx, "late")
	require.ErrorIs(t, err, ErrBrowserSessionNotFound)

	require.NoError(t, ds.SetBrowserTicket(ctx, s.ID, "closed", time.Now().Add(time.Minute)))
	_, err = ds.CloseBrowserSession(ctx, s.ID, "closed")
	require.NoError(t, err)
	_, err = ds.RedeemBrowserTicket(ctx, "closed")
	require.ErrorIs(t, err, ErrBrowserSessionNotFound)
}

func TestBrowserSession_ListExpired(t *testing.T) {
	var db *sql.DB
	ds, cleanup := newTestDatastore(t, func(t *testing.T, d *sql.DB) { db = d; createBrowserSessionTestSchema(t, d) })
	defer cleanup()
	ctx, now, chatID := context.Background(), time.Now(), uuid.New()
	_, err := db.Exec(`INSERT INTO chats (id) VALUES (?)`, chatID)
	require.NoError(t, err)
	s := openTestBrowser(t, ds, uuid.New(), chatID)
	for name, tc := range map[string]struct {
		idleSince, openedBefore time.Time
		want                    int
	}{
		"in use":        {now.Add(-time.Hour), now.Add(-time.Hour), 0},
		"idle":          {now.Add(time.Hour), now.Add(-time.Hour), 1},
		"open too long": {now.Add(-time.Hour), now.Add(time.Hour), 1},
	} {
		got, err := ds.ListExpiredBrowserSessions(ctx, tc.idleSince, tc.openedBefore)
		require.NoError(t, err)
		require.Len(t, got, tc.want, name)
	}
	_, err = db.Exec(`DELETE FROM chats`)
	require.NoError(t, err)
	got, err := ds.ListExpiredBrowserSessions(ctx, now.Add(-time.Hour), now.Add(-time.Hour))
	require.NoError(t, err)
	require.Len(t, got, 1, "the thread is gone")

	_, err = ds.CloseBrowserSession(ctx, s.ID, "idle")
	require.NoError(t, err)
	got, err = ds.ListExpiredBrowserSessions(ctx, now.Add(time.Hour), now.Add(time.Hour))
	require.NoError(t, err)
	require.Empty(t, got)
}

func TestBrowserSession_ApprovedSitesAreRememberedUntilForgotten(t *testing.T) {
	ds, cleanup := newTestDatastore(t, createBrowserSessionTestSchema)
	defer cleanup()
	ctx, user := context.Background(), uuid.New()
	first := openTestBrowser(t, ds, user, uuid.New())
	require.Empty(t, first.ApprovedSites)
	require.NoError(t, ds.UpdateBrowserSession(ctx, first.ID, BrowserSessionUpdate{ApprovedSites: []string{"a.test", "b.test"}}))
	_, err := ds.CloseBrowserSession(ctx, first.ID, "closed")
	require.NoError(t, err)

	second := openTestBrowser(t, ds, user, uuid.New())
	require.Equal(t, []string{"a.test", "b.test"}, second.ApprovedSites)
	require.Empty(t, openTestBrowser(t, ds, uuid.New(), uuid.New()).ApprovedSites, "they are one person's")

	require.NoError(t, ds.ForgetBrowserSite(ctx, uuid.New(), "a.test"))
	require.NoError(t, ds.ForgetBrowserSite(ctx, user, "a.test"))
	now, err := ds.GetBrowserSession(ctx, second.ID)
	require.NoError(t, err)
	require.Equal(t, []string{"b.test"}, now.ApprovedSites, "in the open one as well")
	require.Equal(t, []string{"b.test"}, openTestBrowser(t, ds, user, uuid.New()).ApprovedSites)
}
