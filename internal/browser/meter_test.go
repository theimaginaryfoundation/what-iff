package browser

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/browser/cdp"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// fakeMeter allows everything unless told not to, and keeps what it is told.
type fakeMeter struct {
	mu      sync.Mutex
	refuse  bool
	err     error
	checked []string
	uses    []metering.Usage
	settled []metering.Decision
}

func (m *fakeMeter) Check(_ context.Context, _ uuid.UUID, _, actionType string) metering.Decision {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.checked = append(m.checked, actionType)
	return metering.Decision{Allowed: !m.refuse && m.err == nil, Err: m.err, State: len(m.checked)}
}

func (m *fakeMeter) Record(_ context.Context, d metering.Decision, u metering.Usage) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.uses, m.settled = append(m.uses, u), append(m.settled, d)
}

func (m *fakeMeter) recorded() []metering.Usage {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]metering.Usage{}, m.uses...)
}

func (m *fakeMeter) set(refuse bool, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.refuse, m.err = refuse, err
}

// fakeHost opens browsers that aren't there.
type fakeHost struct {
	mu             sync.Mutex
	opened, closed int
}

func (h *fakeHost) Name() string { return "fake" }
func (h *fakeHost) Open(context.Context) (Remote, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.opened++
	return Remote{SessionID: "s", TargetID: "t"}, nil
}
func (h *fakeHost) Connect(context.Context, Remote) (*cdp.Conn, error) {
	return nil, errors.New("nothing to connect to")
}
func (h *fakeHost) Close(context.Context, Remote) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed++
	return nil
}

func meteredService(perUser int) (*Service, *memStore, *fakeHost, *fakeMeter) {
	store, host, meter := newMemStore(), &fakeHost{}, &fakeMeter{}
	return NewService(host, store, Limits{Idle: 10 * time.Minute, MaxDuration: time.Hour, PerUser: perUser, Total: 50}, meter, zap.NewNop()), store, host, meter
}

func TestMeter_RecordsEachBrowserOnce(t *testing.T) {
	s, store, _, meter := meteredService(2)
	ctx, user, chat := context.Background(), uuid.New(), uuid.New()
	session, err := s.Open(ctx, user, chat)
	require.NoError(t, err)
	_, err = s.Open(ctx, user, chat)
	require.NoError(t, err)
	assert.Equal(t, []string{models.ActionTypeSharedBrowser}, meter.checked, "a browser that is open already isn't asked about again")
	assert.Empty(t, meter.recorded())

	now := time.Now()
	store.mu.Lock()
	store.open[session.ID].CreatedAt, store.open[session.ID].LastUsedAt = now.Add(-20*time.Minute), now.Add(-time.Minute)
	store.mu.Unlock()
	meter.set(true, nil) // They have run out since: what was used is still recorded.
	var wg sync.WaitGroup
	for range 5 { // With the copies they each read when it was opened.
		wg.Add(1)
		go func() {
			defer wg.Done()
			assert.NoError(t, s.Close(ctx, session, ClosedByUser))
		}()
	}
	wg.Wait()
	uses := meter.recorded()
	require.Len(t, uses, 1)
	assert.Equal(t, user, uses[0].UserID)
	assert.Equal(t, chat.String(), uses[0].ChatID)
	assert.Equal(t, models.ActionTypeSharedBrowser, uses[0].ActionType)
	assert.Equal(t, "fake", uses[0].BrowserHost)
	assert.InDelta(t, 1200, uses[0].BrowserSeconds, 2)
	assert.Equal(t, map[string]interface{}{"browser_session_id": session.ID.String(), "close_reason": ClosedByUser}, uses[0].Metadata)
	assert.Equal(t, 2, meter.settled[0].State, "settled with a decision made at closing")
}

func TestMeter_CanRefuseABrowser(t *testing.T) {
	s, _, host, meter := meteredService(2)
	ctx, user, chat := context.Background(), uuid.New(), uuid.New()
	meter.set(true, nil)
	_, err := s.Open(ctx, user, chat)
	require.ErrorIs(t, err, ErrOutOfCredits)
	meter.set(false, errors.New("database down"))
	_, err = s.Open(ctx, user, chat)
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrOutOfCredits, "not being able to tell isn't running out")
	assert.Zero(t, host.opened)
	assert.Empty(t, meter.recorded())
}

func TestMeter_OneOverTheLimitIsNotCounted(t *testing.T) {
	s, store, host, meter := meteredService(1)
	ctx := context.Background()
	session, err := store.CreateBrowserSession(ctx, &models.BrowserSession{UserID: uuid.New(), ChatID: uuid.New(), Host: "fake"})
	require.NoError(t, err)
	require.NoError(t, s.Close(ctx, session, ClosedOverLimit))
	assert.Equal(t, 1, host.closed)
	assert.Empty(t, meter.recorded())
}

func TestService_OpenFor(t *testing.T) {
	s, _, _, _ := meteredService(2)
	now := time.Now()
	for name, tc := range map[string]struct {
		opened, used time.Duration // ago
		reason       string
		want         time.Duration
	}{
		"closed while in use":              {30 * time.Minute, 0, ClosedByUser, 30 * time.Minute},
		"left unused":                      {15 * time.Minute, 10 * time.Minute, ClosedIdle, 15 * time.Minute},
		"closed hours late":                {5 * time.Hour, 5*time.Hour - 5*time.Minute, ClosedIdle, 15 * time.Minute},
		"open for as long as it may be":    {61 * time.Minute, 0, ClosedTooLong, time.Hour},
		"lost: counted until its last use": {30 * time.Minute, 8 * time.Minute, ClosedLost, 22 * time.Minute},
		"clocks that disagree":             {-time.Second, -time.Second, ClosedByUser, 0},
	} {
		t.Run(name, func(t *testing.T) {
			got := s.openFor(&models.BrowserSession{CreatedAt: now.Add(-tc.opened), LastUsedAt: now.Add(-tc.used)}, tc.reason, now)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestService_ADeletedThreadsBrowserDoesNotCountAgainstTheLimit(t *testing.T) {
	t.Parallel()
	host, store, meter := &fakeHost{}, newMemStore(), &fakeMeter{}
	s := NewService(host, store, Limits{Idle: time.Hour, MaxDuration: time.Hour, PerUser: 1, Total: 5}, meter, zap.NewNop())
	ctx, user, chat := context.Background(), uuid.New(), uuid.New()
	first, err := s.Open(ctx, user, chat)
	require.NoError(t, err)
	_, err = s.Open(ctx, user, uuid.New())
	require.ErrorIs(t, err, ErrTooMany)

	store.mu.Lock()
	store.gone[chat] = true
	store.mu.Unlock()
	_, err = s.Open(ctx, user, uuid.New())
	require.NoError(t, err)
	assert.Equal(t, 1, host.closed)
	assert.Equal(t, ClosedThreadGone, store.reasons[first.ID])
	assert.Len(t, meter.recorded(), 1)
}
