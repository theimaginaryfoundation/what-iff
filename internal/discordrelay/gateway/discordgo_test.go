package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/bwmarrin/discordgo"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// discordgo reconnects a session whose heartbeat fails, also when it fails because the session was
// just closed. A closed bot must not come back that way.
func TestDiscordgoDialer_AClosedSessionDoesNotReconnect(t *testing.T) {
	t.Parallel()
	var connections atomic.Int32
	heartbeats := make(chan struct{}, 2) // one per connection; the next is 45 seconds away
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = ws.Close() }()
		connections.Add(1)
		_ = ws.WriteMessage(websocket.TextMessage, []byte(`{"op":10,"d":{"heartbeat_interval":45000}}`))
		_ = ws.WriteMessage(websocket.TextMessage, []byte(`{"op":0,"s":1,"t":"READY","d":{"session_id":"s","user":{"id":"1"}}}`))
		for {
			_, msg, err := ws.ReadMessage()
			if err != nil {
				return
			}
			if strings.Contains(string(msg), `"op":1,`) {
				heartbeats <- struct{}{}
			}
		}
	}))
	t.Cleanup(srv.Close)

	var session *discordgo.Session
	dial := DiscordgoDialer(zap.NewNop(), func(s *discordgo.Session) {
		session = s
		s.Client = &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
			body := `{"url":"ws` + strings.TrimPrefix(srv.URL, "http") + `"}`
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
	})
	conn, err := dial(context.Background(), Bot{Token: "t"}, Handlers{})
	require.NoError(t, err)
	require.EqualValues(t, 1, connections.Load())

	// Each close waits for the connection's first heartbeat: one still being sent makes discordgo
	// reconnect by itself, and its log line reads the session without a lock.
	<-heartbeats
	// A dropped connection still comes back: this is what discordgo's reconnect does.
	require.NoError(t, session.Close())
	require.NoError(t, session.Open())
	require.EqualValues(t, 2, connections.Load())
	<-heartbeats

	require.NoError(t, conn.Close())
	require.ErrorIs(t, session.Open(), discordgo.ErrWSAlreadyOpen, "the error that ends discordgo's reconnect loop")
	require.EqualValues(t, 2, connections.Load())
}
