package browser

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/browser/cdp"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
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
	ForgetBrowserSite(ctx context.Context, userID uuid.UUID, site string) error
	SetBrowserTicket(ctx context.Context, id uuid.UUID, hash string, expires time.Time) error
	RedeemBrowserTicket(ctx context.Context, hash string) (*models.BrowserSession, error)
	CloseBrowserSession(ctx context.Context, id uuid.UUID, reason string) (bool, error)
	ListExpiredBrowserSessions(ctx context.Context, idleSince, openedBefore time.Time) ([]*models.BrowserSession, error)
}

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
	// ClosedThreadGone: the thread it belonged to was deleted.
	ClosedThreadGone = "thread_deleted"
	// ClosedOverLimit is one that opened at the same moment as another and was one too many.
	ClosedOverLimit = "over_limit"
)

var (
	// ErrTooMany: the account or the deployment has as many browsers open as it may.
	ErrTooMany = errors.New("too many browsers are open")
	// ErrOutOfCredits: the meter refused the account another browser.
	ErrOutOfCredits = errors.New("out of credits for the shared browser")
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
	meter  metering.Meter
	logger *zap.Logger
	// opening holds one lock for each account that is opening a browser on this instance.
	opening keyedLocks
	seen    seenPages
}

// keyedLocks is a lock for each key in use.
type keyedLocks struct {
	mu    sync.Mutex
	locks map[uuid.UUID]*keyedLock
}

type keyedLock struct {
	mu   sync.Mutex
	uses int
}

func (k *keyedLocks) lock(key uuid.UUID) (unlock func()) {
	k.mu.Lock()
	if k.locks == nil {
		k.locks = map[uuid.UUID]*keyedLock{}
	}
	l := k.locks[key]
	if l == nil {
		l = &keyedLock{}
		k.locks[key] = l
	}
	l.uses++
	k.mu.Unlock()
	l.mu.Lock()
	return func() {
		l.mu.Unlock()
		k.mu.Lock()
		if l.uses--; l.uses == 0 {
			delete(k.locks, key)
		}
		k.mu.Unlock()
	}
}

// NewService returns a Service on host. A nil meter allows every browser and records none.
func NewService(host Host, store Store, limits Limits, meter metering.Meter, logger *zap.Logger) *Service {
	logger = logger.Named("browser")
	if meter == nil {
		meter = metering.NoopMeter{Logger: logger}
	}
	return &Service{host: host, store: store, limits: limits, meter: meter, logger: logger}
}

// Get returns the thread's open browser, or ErrNotOpen.
func (s *Service) Get(ctx context.Context, userID, chatID uuid.UUID) (*models.BrowserSession, error) {
	return s.store.GetOpenBrowserSession(ctx, userID, chatID)
}

// Open returns the thread's browser, starting one if none is open. The caller has checked that the
// chat is the account's.
func (s *Service) Open(ctx context.Context, userID, chatID uuid.UUID) (*models.BrowserSession, error) {
	defer s.opening.lock(userID)()
	session, err := s.Get(ctx, userID, chatID)
	if err == nil || !errors.Is(err, ErrNotOpen) {
		return session, err
	}
	err = s.checkLimits(ctx, userID, 1)
	if errors.Is(err, ErrTooMany) { // One that is due to close must not stand in the way.
		s.closeExpired(ctx)
		err = s.checkLimits(ctx, userID, 1)
	}
	if err != nil {
		return nil, err
	}
	if d := s.checkMeter(ctx, userID); d.Err != nil {
		s.logger.Error("could not check whether an account may open a browser", zap.Error(d.Err))
		return nil, errors.New("the browser couldn't be started")
	} else if !d.Allowed {
		return nil, ErrOutOfCredits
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
	// Others may have opened some meanwhile, here or on another instance.
	if err := s.checkLimits(ctx, userID, 0); err != nil {
		_ = s.Close(ctx, session, ClosedOverLimit)
		return nil, err
	}
	s.logger.Info("browser opened", zap.String("browser_id", session.ID.String()), zap.String("host", session.Host))
	return session, nil
}

// checkLimits reports whether more browsers may be open on top of those that are.
func (s *Service) checkLimits(ctx context.Context, userID uuid.UUID, more int) error {
	own, all, err := s.store.CountOpenBrowserSessions(ctx, userID)
	if err != nil {
		return err
	}
	if own+more > s.limits.PerUser {
		return fmt.Errorf("%w: close the browser in another thread first (up to %d at a time)", ErrTooMany, s.limits.PerUser)
	}
	if all+more > s.limits.Total {
		return fmt.Errorf("%w right now; try again in a few minutes", ErrTooMany)
	}
	return nil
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
	// The caller may have read it a while ago, and when it was last used decides what is metered.
	session, err := s.store.GetBrowserSession(ctx, session.ID)
	if errors.Is(err, ErrNotOpen) {
		return nil
	}
	if err != nil {
		return err
	}
	s.seen.forget(session.ID)
	first, err := s.store.CloseBrowserSession(ctx, session.ID, reason)
	if err != nil || !first {
		return err
	}
	if session.Host == s.host.Name() {
		s.closeRemote(ctx, remoteOf(session))
	}
	open := s.openFor(session, reason, time.Now())
	s.logger.Info("browser closed", zap.String("browser_id", session.ID.String()), zap.String("reason", reason), zap.Duration("open", open))
	if reason != ClosedOverLimit { // They never got to use that one.
		s.record(ctx, session, reason, open)
	}
	return nil
}

// openFor is how long a browser that closes now counts as open. The pass that closes unused ones
// may come late, after an outage say, and a lost browser ended at some moment nobody saw: neither
// is the account's to pay for.
func (s *Service) openFor(session *models.BrowserSession, reason string, now time.Time) time.Duration {
	end := now
	if latest := session.LastUsedAt.Add(s.limits.Idle); end.After(latest) {
		end = latest
	}
	if reason == ClosedLost && end.After(session.LastUsedAt) {
		end = session.LastUsedAt
	}
	return max(0, min(end.Sub(session.CreatedAt), s.limits.MaxDuration))
}

func (s *Service) checkMeter(ctx context.Context, userID uuid.UUID) metering.Decision {
	return s.meter.Check(metering.WithTurnSource(ctx, metering.TurnSourceApp), userID, "", models.ActionTypeSharedBrowser)
}

// record tells the meter about a closed browser. Only the caller whose close took effect gets
// here, so each browser is recorded once.
func (s *Service) record(ctx context.Context, session *models.BrowserSession, reason string, open time.Duration) {
	// The decision from opening it is gone: another instance may have made it. One from now also
	// has the account's current settings. Refused or not, the browser was used.
	d := s.checkMeter(ctx, session.UserID)
	if d.Err != nil {
		s.logger.Error("recording a browser's use without the account's current state", zap.String("browser_id", session.ID.String()), zap.Error(d.Err))
	}
	s.meter.Record(ctx, d, metering.Usage{
		UserID: session.UserID, ChatID: session.ChatID.String(), ActionType: models.ActionTypeSharedBrowser,
		BrowserSeconds: open.Seconds(), BrowserHost: session.Host, Source: metering.TurnSourceApp,
		Metadata: map[string]interface{}{"browser_session_id": session.ID.String(), "close_reason": reason},
	})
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
	if errors.Is(err, errStuck) {
		if page, err = s.reopenTab(ctx, conn, session); err == nil {
			return page, nil
		}
	}
	var refused *cdp.Error
	if errors.As(err, &refused) || errors.Is(err, errNotOurs) {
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

// reopenTab replaces a tab that doesn't respond with one at the same address.
func (s *Service) reopenTab(ctx context.Context, conn *cdp.Conn, session *models.BrowserSession) (*Page, error) {
	tabs, err := listTabs(ctx, conn, session.ContextID)
	if err != nil {
		return nil, err
	}
	address := ""
	for _, tab := range tabs {
		if a, err := CheckURL(tab.URL); tab.ID == session.TargetID && err == nil {
			address = a
		}
	}
	stuck := session.TargetID
	if session.TargetID, err = newTab(ctx, conn, session.ContextID, false); err != nil {
		return nil, err
	}
	if err := conn.Call(ctx, "", "Target.closeTarget", map[string]any{"targetId": stuck}, nil); err != nil {
		s.logger.Warn("could not close a tab that doesn't respond", zap.String("browser_id", session.ID.String()), zap.Error(err))
	}
	page, err := attach(ctx, conn, remoteOf(session))
	if err != nil {
		return nil, err
	}
	page.reopened = true
	if address != "" {
		// What got it stuck may well come up again as it loads.
		stop := page.answerDialogs(ctx)
		if err := page.call(ctx, "Page.navigate", map[string]any{"url": address}, nil); err != nil {
			stop()
			return nil, err
		}
		page.settle(ctx)
		stop()
	}
	return page, s.store.UpdateBrowserSession(ctx, session.ID, datastore.BrowserSessionUpdate{TargetID: &session.TargetID})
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

// Run closes browsers nobody uses, or whose thread was deleted, until ctx ends.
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
		reason := ClosedThreadGone
		if session.CreatedAt.Before(oldest) {
			reason = ClosedTooLong
		} else if session.LastUsedAt.Before(now.Add(-s.limits.Idle)) {
			reason = ClosedIdle
		}
		if err := s.Close(ctx, session, reason); err != nil {
			s.logger.Error("could not close an expired browser", zap.String("browser_id", session.ID.String()), zap.Error(err))
		}
	}
}
