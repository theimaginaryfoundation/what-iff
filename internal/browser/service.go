package browser

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/browser/cdp"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// Store is the storage a Service needs. *datastore.Datastore satisfies it.
type Store interface {
	CreateBrowserSession(ctx context.Context, s *models.BrowserSession) (*models.BrowserSession, error)
	GetOpenBrowserSession(ctx context.Context, userID, chatID uuid.UUID) (*models.BrowserSession, error)
	GetBrowserSession(ctx context.Context, id uuid.UUID) (*models.BrowserSession, error)
	CountOpenBrowserSessions(ctx context.Context, userID uuid.UUID) (own, all int, err error)
	UpdateBrowserSession(ctx context.Context, id uuid.UUID, u datastore.BrowserSessionUpdate) error
	SetBrowserTicket(ctx context.Context, id uuid.UUID, hash string, expires time.Time) error
	RedeemBrowserTicket(ctx context.Context, hash string) (*models.BrowserSession, error)
	CloseBrowserSession(ctx context.Context, id uuid.UUID, reason string) (bool, error)
	ListExpiredBrowserSessions(ctx context.Context, idleSince, openedBefore time.Time) ([]*models.BrowserSession, error)
}

// Ended is a browser that was closed.
type Ended struct {
	UserID, ChatID uuid.UUID
	Host           string
	Duration       time.Duration
	Reason         string
}

// SessionEnded, when a build sets it in init, hears of every closed browser, to meter them. It is
// called once for each.
var SessionEnded func(ctx context.Context, e Ended)

// Limits bound how many browsers are open and for how long.
type Limits struct {
	Idle        time.Duration
	MaxDuration time.Duration
	PerUser     int
	Total       int
}

// Why a browser closed.
const (
	ClosedByUser  = "closed"
	ClosedByAgent = "closed_by_agent"
	ClosedIdle    = "idle"
	ClosedTooLong = "max_duration"
	ClosedLost    = "lost"
)

var (
	// ErrTooMany: the account or the deployment has as many browsers open as it may.
	ErrTooMany = errors.New("too many browsers are open")
	// ErrNotOpen: the thread has no open browser.
	ErrNotOpen = datastore.ErrBrowserSessionNotFound
	// ErrBadAddress is what an address OpenAt can't open matches; the error itself says why.
	ErrBadAddress = errors.New("not an address that can be opened")
)

type addressError struct{ error }

func (addressError) Is(target error) bool { return target == ErrBadAddress }

// Service owns the shared browsers of a deployment. Any number of instances may run over the same
// store and host.
type Service struct {
	host   Host
	store  Store
	limits Limits
	logger *zap.Logger
}

// NewService returns a Service on host.
func NewService(host Host, store Store, limits Limits, logger *zap.Logger) *Service {
	return &Service{host: host, store: store, limits: limits, logger: logger.Named("browser")}
}

// Get returns the thread's open browser, or ErrNotOpen.
func (s *Service) Get(ctx context.Context, userID, chatID uuid.UUID) (*models.BrowserSession, error) {
	return s.store.GetOpenBrowserSession(ctx, userID, chatID)
}

// Open returns the thread's browser, starting one if none is open. The caller has checked that the
// chat is the account's.
func (s *Service) Open(ctx context.Context, userID, chatID uuid.UUID) (*models.BrowserSession, error) {
	session, err := s.Get(ctx, userID, chatID)
	if err == nil || !errors.Is(err, ErrNotOpen) {
		return session, err
	}
	own, all, err := s.store.CountOpenBrowserSessions(ctx, userID)
	if err != nil {
		return nil, err
	}
	if own >= s.limits.PerUser {
		return nil, fmt.Errorf("%w: close the browser in another thread first (up to %d at a time)", ErrTooMany, s.limits.PerUser)
	}
	if all >= s.limits.Total {
		return nil, fmt.Errorf("%w right now; try again in a few minutes", ErrTooMany)
	}
	remote, err := s.host.Open(ctx)
	if err != nil {
		s.logger.Error("could not open a browser", zap.String("host", s.host.Name()), zap.Error(err))
		return nil, errors.New("the browser couldn't be started")
	}
	session, err = s.store.CreateBrowserSession(ctx, &models.BrowserSession{
		UserID: userID, ChatID: chatID, Host: s.host.Name(),
		HostSessionID: remote.SessionID, ContextID: remote.ContextID, TargetID: remote.TargetID,
	})
	if err != nil {
		s.closeRemote(ctx, remote)
		if errors.Is(err, datastore.ErrBrowserSessionExists) { // Another instance was faster.
			return s.Get(ctx, userID, chatID)
		}
		return nil, err
	}
	s.logger.Info("browser opened", zap.String("browser_id", session.ID.String()), zap.String("host", session.Host))
	return session, nil
}

// OpenAt is Open for a person, who may also have said where to go: an address, or words to search
// for. The browser opens even if the page doesn't load; the pane then shows the browser's own error.
func (s *Service) OpenAt(ctx context.Context, userID, chatID uuid.UUID, address string) (*models.BrowserSession, error) {
	if address != "" {
		var err error
		if address, err = AddressOrSearch(address); err != nil {
			return nil, addressError{err}
		}
	}
	session, err := s.Open(ctx, userID, chatID)
	if err != nil || address == "" {
		return session, err
	}
	page, err := s.connect(ctx, session)
	if err != nil {
		return nil, err
	}
	defer page.Close()
	if err := page.navigate(ctx, address); err != nil {
		s.logger.Info("a person's page didn't load", zap.String("browser_id", session.ID.String()), zap.Error(err))
	}
	return session, nil
}

// Close ends a browser and deletes what it held.
func (s *Service) Close(ctx context.Context, session *models.BrowserSession, reason string) error {
	ctx = context.WithoutCancel(ctx)
	first, err := s.store.CloseBrowserSession(ctx, session.ID, reason)
	if err != nil || !first {
		return err
	}
	if session.Host == s.host.Name() {
		s.closeRemote(ctx, remoteOf(session))
	}
	duration := time.Since(session.CreatedAt)
	s.logger.Info("browser closed", zap.String("browser_id", session.ID.String()), zap.String("reason", reason), zap.Duration("duration", duration))
	if SessionEnded != nil {
		SessionEnded(ctx, Ended{UserID: session.UserID, ChatID: session.ChatID, Host: session.Host, Duration: duration, Reason: reason})
	}
	return nil
}

func (s *Service) closeRemote(ctx context.Context, r Remote) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	if err := s.host.Close(ctx, r); err != nil {
		s.logger.Error("could not close a browser on its host", zap.String("host", s.host.Name()), zap.Error(err))
	}
}

func remoteOf(session *models.BrowserSession) Remote {
	return Remote{SessionID: session.HostSessionID, ContextID: session.ContextID, TargetID: session.TargetID}
}

// SetControl gives the browser to the person (the agent may not even look) or back to both.
func (s *Service) SetControl(ctx context.Context, session *models.BrowserSession, control string) error {
	if control != models.BrowserControlAgent && control != models.BrowserControlUser {
		return fmt.Errorf("unknown control %q", control)
	}
	return s.store.UpdateBrowserSession(ctx, session.ID, datastore.BrowserSessionUpdate{Control: &control})
}

// connect attaches to the tab in front. If that tab was closed it moves to another, and if the
// browser itself is gone it closes the session.
func (s *Service) connect(ctx context.Context, session *models.BrowserSession) (*Page, error) {
	if session.Host != s.host.Name() {
		_ = s.Close(ctx, session, ClosedLost)
		return nil, ErrGone
	}
	conn, err := s.host.Connect(ctx, remoteOf(session))
	if errors.Is(err, ErrGone) {
		_ = s.Close(ctx, session, ClosedLost)
		return nil, err
	}
	if err != nil {
		s.logger.Error("could not connect to a browser", zap.String("browser_id", session.ID.String()), zap.Error(err))
		return nil, errors.New("the browser couldn't be reached; try again")
	}
	page, err := attach(ctx, conn, remoteOf(session))
	if err == nil {
		return page, nil
	}
	var refused *cdp.Error
	if errors.As(err, &refused) {
		tabs, listErr := listTabs(ctx, conn, session.ContextID)
		if listErr == nil && len(tabs) > 0 {
			session.TargetID = tabs[len(tabs)-1].ID
			if page, err = attach(ctx, conn, remoteOf(session)); err == nil {
				return page, s.store.UpdateBrowserSession(ctx, session.ID, datastore.BrowserSessionUpdate{TargetID: &session.TargetID})
			}
		} else if listErr == nil {
			_ = s.Close(ctx, session, ClosedLost)
			err = ErrGone
		}
	}
	conn.Close()
	return nil, err
}

const ticketLife = time.Minute

// Ticket returns a single-use ticket for the browser's live view.
func (s *Service) Ticket(ctx context.Context, session *models.BrowserSession) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	ticket := hex.EncodeToString(raw)
	return ticket, s.store.SetBrowserTicket(ctx, session.ID, hashTicket(ticket), time.Now().Add(ticketLife))
}

func hashTicket(ticket string) string {
	sum := sha256.Sum256([]byte(ticket))
	return hex.EncodeToString(sum[:])
}

// Run closes browsers nobody uses until ctx ends.
func (s *Service) Run(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		s.closeExpired(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (s *Service) closeExpired(ctx context.Context) {
	now := time.Now()
	oldest := now.Add(-s.limits.MaxDuration)
	expired, err := s.store.ListExpiredBrowserSessions(ctx, now.Add(-s.limits.Idle), oldest)
	if err != nil {
		if ctx.Err() == nil {
			s.logger.Error("could not list expired browsers", zap.Error(err))
		}
		return
	}
	for _, session := range expired {
		reason := ClosedIdle
		if session.CreatedAt.Before(oldest) {
			reason = ClosedTooLong
		}
		if err := s.Close(ctx, session, reason); err != nil {
			s.logger.Error("could not close an expired browser", zap.String("browser_id", session.ID.String()), zap.Error(err))
		}
	}
}
