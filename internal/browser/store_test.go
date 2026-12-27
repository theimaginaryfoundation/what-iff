package browser

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// memStore is a Store in memory.
type memStore struct {
	mu      sync.Mutex
	open    map[uuid.UUID]*models.BrowserSession
	tickets map[string]uuid.UUID
	reasons map[uuid.UUID]string
	gone    map[uuid.UUID]bool // deleted threads
	sites   map[uuid.UUID][]string
}

func newMemStore() *memStore {
	return &memStore{open: map[uuid.UUID]*models.BrowserSession{}, tickets: map[string]uuid.UUID{}, reasons: map[uuid.UUID]string{}, gone: map[uuid.UUID]bool{}, sites: map[uuid.UUID][]string{}}
}

func (m *memStore) CreateBrowserSession(_ context.Context, s *models.BrowserSession) (*models.BrowserSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, o := range m.open {
		if o.ChatID == s.ChatID {
			return nil, datastore.ErrBrowserSessionExists
		}
	}
	row := *s
	row.ID, row.Control, row.CreatedAt, row.LastUsedAt = uuid.New(), models.BrowserControlAgent, time.Now(), time.Now()
	row.ApprovedSites = m.sites[row.UserID]
	m.open[row.ID] = &row
	out := row
	return &out, nil
}

func (m *memStore) GetOpenBrowserSession(_ context.Context, userID, chatID uuid.UUID) (*models.BrowserSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, o := range m.open {
		if o.ChatID == chatID && o.UserID == userID {
			out := *o
			return &out, nil
		}
	}
	return nil, datastore.ErrBrowserSessionNotFound
}

func (m *memStore) GetBrowserSession(_ context.Context, id uuid.UUID) (*models.BrowserSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if o := m.open[id]; o != nil {
		out := *o
		return &out, nil
	}
	return nil, datastore.ErrBrowserSessionNotFound
}

func (m *memStore) CountOpenBrowserSessions(_ context.Context, userID uuid.UUID) (own, all int, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, o := range m.open {
		if o.UserID == userID {
			own++
		}
	}
	return own, len(m.open), nil
}

func (m *memStore) UpdateBrowserSession(_ context.Context, id uuid.UUID, u datastore.BrowserSessionUpdate) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	o := m.open[id]
	if o == nil {
		return datastore.ErrBrowserSessionNotFound
	}
	o.LastUsedAt = time.Now()
	if u.TargetID != nil {
		o.TargetID = *u.TargetID
	}
	if u.DocumentID != nil {
		o.DocumentID = *u.DocumentID
	}
	if u.Control != nil {
		o.Control = *u.Control
	}
	if u.ApprovedSites != nil {
		o.ApprovedSites, m.sites[o.UserID] = u.ApprovedSites, u.ApprovedSites
	}
	if u.Activity != nil {
		o.Activity = u.Activity
	}
	return nil
}

func (m *memStore) ForgetBrowserSite(_ context.Context, userID uuid.UUID, site string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	left := slices.DeleteFunc(slices.Clone(m.sites[userID]), func(s string) bool { return s == site })
	m.sites[userID] = left
	for _, o := range m.open {
		if o.UserID == userID {
			o.ApprovedSites = left
		}
	}
	return nil
}

func (m *memStore) SetBrowserTicket(_ context.Context, id uuid.UUID, hash string, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tickets[hash] = id
	return nil
}

func (m *memStore) RedeemBrowserTicket(ctx context.Context, hash string) (*models.BrowserSession, error) {
	m.mu.Lock()
	id, ok := m.tickets[hash]
	delete(m.tickets, hash)
	m.mu.Unlock()
	if !ok {
		return nil, datastore.ErrBrowserSessionNotFound
	}
	return m.GetBrowserSession(ctx, id)
}

func (m *memStore) CloseBrowserSession(_ context.Context, id uuid.UUID, reason string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.open[id] == nil {
		return false, nil
	}
	delete(m.open, id)
	m.reasons[id] = reason
	return true, nil
}

func (m *memStore) ListExpiredBrowserSessions(_ context.Context, idleSince, openedBefore time.Time) ([]*models.BrowserSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*models.BrowserSession
	for _, o := range m.open {
		if o.LastUsedAt.Before(idleSince) || o.CreatedAt.Before(openedBefore) || m.gone[o.ChatID] {
			row := *o
			out = append(out, &row)
		}
	}
	return out, nil
}
