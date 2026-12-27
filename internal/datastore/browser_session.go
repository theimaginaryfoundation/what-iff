package datastore

import (
	"context"
	"errors"
	"slices"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"

	"github.com/theimaginaryfoundation/what-iff/ent"
	entbrowser "github.com/theimaginaryfoundation/what-iff/ent/browsersession"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Shared browsers (ADR 0x066). Every write is conditional on the browser still being open, so a
// late one from another instance cannot touch a closed browser.

var (
	// ErrBrowserSessionNotFound: no open browser matches (for this account).
	ErrBrowserSessionNotFound = errors.New("no browser is open in this thread")
	// ErrBrowserSessionExists: the thread already has an open browser.
	ErrBrowserSessionExists = errors.New("this thread already has an open browser")
)

// CreateBrowserSession records a browser that was just opened. The sites its person let agents act
// on in earlier browsers count in it too.
func (d *Datastore) CreateBrowserSession(ctx context.Context, s *models.BrowserSession) (*models.BrowserSession, error) {
	sites, err := d.approvedBrowserSites(ctx, s.UserID)
	if err != nil {
		return nil, err
	}
	row, err := d.dbClient.BrowserSession.Create().
		SetApprovedSites(sites).
		SetUserID(s.UserID).
		SetChatID(s.ChatID).
		SetHost(s.Host).
		SetHostSessionID(s.HostSessionID).
		SetContextID(s.ContextID).
		SetTargetID(s.TargetID).
		Save(ctx)
	if ent.IsConstraintError(err) {
		return nil, ErrBrowserSessionExists
	}
	if err != nil {
		return nil, err
	}
	return browserSessionFromEnt(row), nil
}

// approvedBrowserSites are the sites approved in the person's recent browsers. Each new browser
// starts with those of the ones before it, so the recent ones have them all.
func (d *Datastore) approvedBrowserSites(ctx context.Context, userID uuid.UUID) ([]string, error) {
	rows, err := d.dbClient.BrowserSession.Query().
		Where(entbrowser.UserID(userID), entbrowser.ApprovedSitesNotNil()).
		Order(ent.Desc(entbrowser.FieldCreatedAt)).
		Limit(50).
		Select(entbrowser.FieldApprovedSites).
		All(ctx)
	if err != nil {
		return nil, err
	}
	sites := []string{}
	for _, row := range rows {
		sites = append(sites, row.ApprovedSites...)
	}
	slices.Sort(sites)
	return slices.Compact(sites), nil
}

// ForgetBrowserSite takes back the person's approval of a site, in every browser of theirs.
func (d *Datastore) ForgetBrowserSite(ctx context.Context, userID uuid.UUID, site string) error {
	rows, err := d.dbClient.BrowserSession.Query().
		Where(entbrowser.UserID(userID), entbrowser.ApprovedSitesNotNil()).
		Select(entbrowser.FieldID, entbrowser.FieldApprovedSites).
		All(ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if !slices.Contains(row.ApprovedSites, site) {
			continue
		}
		left := slices.DeleteFunc(slices.Clone(row.ApprovedSites), func(s string) bool { return s == site })
		if err := d.dbClient.BrowserSession.UpdateOneID(row.ID).SetApprovedSites(left).Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

// GetOpenBrowserSession returns the thread's open browser.
func (d *Datastore) GetOpenBrowserSession(ctx context.Context, userID, chatID uuid.UUID) (*models.BrowserSession, error) {
	return browserSessionResult(d.dbClient.BrowserSession.Query().
		Where(entbrowser.UserID(userID), entbrowser.ChatID(chatID), entbrowser.StatusEQ(entbrowser.StatusOpen)).
		Only(ctx))
}

// GetBrowserSession returns an open browser by id.
func (d *Datastore) GetBrowserSession(ctx context.Context, id uuid.UUID) (*models.BrowserSession, error) {
	return browserSessionResult(d.dbClient.BrowserSession.Query().
		Where(entbrowser.ID(id), entbrowser.StatusEQ(entbrowser.StatusOpen)).
		Only(ctx))
}

// CountOpenBrowserSessions counts the open browsers of the account and of the deployment.
func (d *Datastore) CountOpenBrowserSessions(ctx context.Context, userID uuid.UUID) (own, all int, err error) {
	open := entbrowser.StatusEQ(entbrowser.StatusOpen)
	if own, err = d.dbClient.BrowserSession.Query().Where(open, entbrowser.UserID(userID)).Count(ctx); err != nil {
		return 0, 0, err
	}
	all, err = d.dbClient.BrowserSession.Query().Where(open).Count(ctx)
	return own, all, err
}

// BrowserSessionUpdate changes the fields that are set. Every update counts as use.
type BrowserSessionUpdate struct {
	TargetID      *string
	DocumentID    *string
	Control       *string
	ApprovedSites []string
	Activity      *models.BrowserActivity
}

// UpdateBrowserSession applies u to an open browser.
func (d *Datastore) UpdateBrowserSession(ctx context.Context, id uuid.UUID, u BrowserSessionUpdate) error {
	update := d.dbClient.BrowserSession.Update().
		Where(entbrowser.ID(id), entbrowser.StatusEQ(entbrowser.StatusOpen)).
		SetLastUsedAt(time.Now())
	if u.TargetID != nil {
		update.SetTargetID(*u.TargetID)
	}
	if u.DocumentID != nil {
		update.SetDocumentID(*u.DocumentID)
	}
	if u.Control != nil {
		update.SetControl(entbrowser.Control(*u.Control))
	}
	if u.ApprovedSites != nil {
		update.SetApprovedSites(u.ApprovedSites)
	}
	if u.Activity != nil {
		update.SetActivity(u.Activity)
	}
	n, err := update.Save(ctx)
	if err == nil && n == 0 {
		return ErrBrowserSessionNotFound
	}
	return err
}

// SetBrowserTicket stores the hash of a live view ticket, replacing an unused one.
func (d *Datastore) SetBrowserTicket(ctx context.Context, id uuid.UUID, hash string, expires time.Time) error {
	n, err := d.dbClient.BrowserSession.Update().
		Where(entbrowser.ID(id), entbrowser.StatusEQ(entbrowser.StatusOpen)).
		SetTicketHash(hash).
		SetTicketExpiresAt(expires).
		Save(ctx)
	if err == nil && n == 0 {
		return ErrBrowserSessionNotFound
	}
	return err
}

// RedeemBrowserTicket returns the open browser a ticket belongs to and spends the ticket: the
// update is conditional, so of two connections racing with one ticket only one gets in.
func (d *Datastore) RedeemBrowserTicket(ctx context.Context, hash string) (*models.BrowserSession, error) {
	row, err := d.dbClient.BrowserSession.Query().
		Where(entbrowser.TicketHash(hash), entbrowser.TicketExpiresAtGT(time.Now()), entbrowser.StatusEQ(entbrowser.StatusOpen)).
		Only(ctx)
	if err != nil {
		return browserSessionResult(row, err)
	}
	n, err := d.dbClient.BrowserSession.Update().
		Where(entbrowser.ID(row.ID), entbrowser.TicketHash(hash), entbrowser.StatusEQ(entbrowser.StatusOpen)).
		ClearTicketHash().
		ClearTicketExpiresAt().
		Save(ctx)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, ErrBrowserSessionNotFound
	}
	return browserSessionFromEnt(row), nil
}

// CloseBrowserSession marks an open browser closed and reports whether this call did it, so only
// one caller goes on to end the browser itself.
func (d *Datastore) CloseBrowserSession(ctx context.Context, id uuid.UUID, reason string) (bool, error) {
	n, err := d.dbClient.BrowserSession.Update().
		Where(entbrowser.ID(id), entbrowser.StatusEQ(entbrowser.StatusOpen)).
		SetStatus(entbrowser.StatusClosed).
		SetClosedAt(time.Now()).
		SetCloseReason(reason).
		ClearTicketHash().
		ClearActivity().
		Save(ctx)
	return n > 0, err
}

// ListExpiredBrowserSessions lists open browsers nobody has used since idleSince, that were opened
// before openedBefore, or whose thread is gone. Threads are deleted from many places, so this is
// the one that notices.
func (d *Datastore) ListExpiredBrowserSessions(ctx context.Context, idleSince, openedBefore time.Time) ([]*models.BrowserSession, error) {
	rows, err := d.dbClient.BrowserSession.Query().
		Where(
			entbrowser.StatusEQ(entbrowser.StatusOpen),
			entbrowser.Or(entbrowser.LastUsedAtLT(idleSince), entbrowser.CreatedAtLT(openedBefore), browserThreadGone),
		).
		Limit(100).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*models.BrowserSession, 0, len(rows))
	for _, row := range rows {
		out = append(out, browserSessionFromEnt(row))
	}
	return out, nil
}

func browserThreadGone(s *sql.Selector) {
	chats := sql.Table(entchat.Table)
	s.Where(sql.NotExists(sql.Select(chats.C(entchat.FieldID)).From(chats).
		Where(sql.ColumnsEQ(chats.C(entchat.FieldID), s.C(entbrowser.FieldChatID)))))
}

func browserSessionResult(row *ent.BrowserSession, err error) (*models.BrowserSession, error) {
	if ent.IsNotFound(err) {
		return nil, ErrBrowserSessionNotFound
	}
	if err != nil {
		return nil, err
	}
	return browserSessionFromEnt(row), nil
}

func browserSessionFromEnt(row *ent.BrowserSession) *models.BrowserSession {
	return &models.BrowserSession{
		ID:            row.ID,
		UserID:        row.UserID,
		ChatID:        row.ChatID,
		Host:          row.Host,
		HostSessionID: row.HostSessionID,
		ContextID:     row.ContextID,
		TargetID:      row.TargetID,
		DocumentID:    row.DocumentID,
		Control:       string(row.Control),
		ApprovedSites: row.ApprovedSites,
		Activity:      row.Activity,
		CreatedAt:     row.CreatedAt,
		LastUsedAt:    row.LastUsedAt,
	}
}
