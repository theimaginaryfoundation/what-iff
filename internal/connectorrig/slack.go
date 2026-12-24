package connectorrig

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// Slack is a Slack workspace on loopback: the Web API, Socket Mode and the file host, over TLS as
// the real ones are. It answers with Slack's error codes for what Slack refuses, and fails the
// scenario on a request Slack documents no method or argument for. Payload shapes follow
// https://docs.slack.dev (Events API "message", Socket Mode envelopes, the Web API methods).
type Slack struct {
	t      testing.TB
	srv    *httptest.Server
	closed chan struct{}

	mu       sync.Mutex
	serial   int
	apps     []*SlackApp
	users    map[string]string // id -> display name
	channels map[string]*slackChannel
	files    map[string]slackFile
	tickets  map[string]*SlackApp // Socket Mode URLs not used yet
	uploads  map[string]*slackUpload
	faults   map[string][]Fault
	limited  map[string]time.Time // methods that refuse every call until then
	calls    []string
}

// SlackApp is an app installed in the workspace. Its fields are what its owner pastes and what
// Slack says about it.
type SlackApp struct {
	Name, ID, BotUserID, BotID string
	BotToken, AppToken         string

	scopes, events []string
	revoked        bool
	socketRevoked  bool
	sockets        []*slackSocket
	// pending are envelopes the app has not acknowledged. Slack tries a delivery that failed three
	// more times: about at once, after a minute and after five. The rig does not wait: what is still
	// pending goes out on the app's next connection, which stands for the retry that comes then.
	pending []*slackEnvelope
}

type slackChannel struct {
	id, name string
	private  bool
	archived bool
	members  map[string]bool
	messages []*SlackMessage
}

// SlackMessage is a message in a channel.
type SlackMessage struct {
	TS, ThreadTS, User, BotID, AppID, Text, Subtype string
	Files                                           []slackFile
	Reactions                                       []string

	metadata json.RawMessage
}

type slackFile struct {
	ID, Name, Type string
	Data           []byte
}

type slackUpload struct {
	file slackFile
	size int
	sent bool
}

type slackEnvelope struct {
	id      string
	ts      string // the message it tells of
	payload map[string]any
	tries   int
}

// slackTries is how often Slack tries to deliver an event before it drops it.
const slackTries = 4

type slackSocket struct {
	ws      *websocket.Conn
	writeMu sync.Mutex
	// quiet: the network dropped the connection without closing it. Nothing arrives either way.
	quiet bool
}

// SlackTeam is the workspace's id.
const SlackTeam = "T0RIG"

// NewSlack starts an empty workspace.
func NewSlack(t testing.TB) *Slack {
	s := &Slack{t: t, closed: make(chan struct{}), users: map[string]string{}, channels: map[string]*slackChannel{},
		files: map[string]slackFile{}, tickets: map[string]*SlackApp{}, uploads: map[string]*slackUpload{}, faults: map[string][]Fault{}, limited: map[string]time.Time{}}
	s.srv = httptest.NewTLSServer(http.HandlerFunc(s.serve))
	t.Cleanup(func() {
		close(s.closed)
		s.srv.CloseClientConnections()
		s.srv.Close()
	})
	return s
}

// APIBase is the Web API's address, and Host the host files live on.
func (s *Slack) APIBase() string { return s.srv.URL + "/api/" }

// Host is the fake's host name, which also serves files.
func (s *Slack) Host() string { return "127.0.0.1" }

// Transport reaches the fake and trusts its certificate.
func (s *Slack) Transport() http.RoundTripper { return s.srv.Client().Transport }

// TLS trusts the fake's certificate.
func (s *Slack) TLS() *tls.Config { return s.srv.Client().Transport.(*http.Transport).TLSClientConfig }

func (s *Slack) id(prefix string) string {
	s.serial++
	return fmt.Sprintf("%s0RIG%04d", prefix, s.serial)
}

// slackEvents are the events an app can subscribe to and the scope each needs ("" for none): Slack
// sends an app nothing its token may not read.
var slackEvents = map[string]string{
	"message.channels": "channels:history", "message.groups": "groups:history",
	"channel_rename": "channels:read", "group_rename": "groups:read",
	"channel_left": "channels:read", "group_left": "groups:read",
	"app_uninstalled": "", "tokens_revoked": "",
}

// InstallApp installs an app with the scopes and event subscriptions of its manifest.
func (s *Slack) InstallApp(name string, scopes, events []string) *SlackApp {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range events {
		if _, ok := slackEvents[e]; !ok {
			s.t.Errorf("slack: the manifest subscribes to %q, which the rig does not know", e)
		}
	}
	app := &SlackApp{Name: name, ID: s.id("A"), BotUserID: s.id("U"), BotID: s.id("B"), scopes: scopes, events: events}
	app.BotToken, app.AppToken = "xoxb-"+app.ID, "xapp-1-"+app.ID
	s.apps = append(s.apps, app)
	s.users[app.BotUserID] = name
	return app
}

// AddPerson adds a member to the workspace.
func (s *Slack) AddPerson(name string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.id("U")
	s.users[id] = name
	return id
}

func (app *SlackApp) has(scope string) bool { return scope == "" || slices.Contains(app.scopes, scope) }

// AddChannel creates a public channel with members (people's ids and apps' bot users).
func (s *Slack) AddChannel(name string, members ...string) string {
	return s.addChannel(name, false, members)
}

// AddPrivateChannel creates a private channel: apps see it only as members, and need the groups:*
// scopes and events for it.
func (s *Slack) AddPrivateChannel(name string, members ...string) string {
	return s.addChannel(name, true, members)
}

func (s *Slack) addChannel(name string, private bool, members []string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := &slackChannel{id: s.id("C"), name: name, private: private, members: map[string]bool{}}
	for _, m := range members {
		ch.members[m] = true
	}
	s.channels[ch.id] = ch
	return ch.id
}

// Archive closes a channel.
func (s *Slack) Archive(channel string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.channels[channel].archived = true
}

// Rename renames a channel and tells the apps in it.
func (s *Slack) Rename(channel, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := s.channels[channel]
	ch.name = name
	event := ch.kind("channel_rename", "group_rename")
	for _, app := range s.apps {
		if ch.members[app.BotUserID] {
			s.deliver(app, event, map[string]any{"type": event, "event_ts": "1.1",
				"channel": map[string]any{"id": ch.id, "name": name, "is_channel": !ch.private, "created": 1}})
		}
	}
}

// kind is what Slack calls something for this channel: one name for public channels and one for
// private ones.
func (ch *slackChannel) kind(public, private string) string {
	if ch.private {
		return private
	}
	return public
}

// historyScope is the scope an app needs to read the channel's messages.
func (ch *slackChannel) historyScope() string { return ch.kind("channels:history", "groups:history") }

// SlackPost is something said in a channel.
type SlackPost struct {
	User, Text, Thread string
	// Through is the app whose user token posted it: Slack marks such a message with the app and
	// adds a "Sent using" footer naming its bot, but the author is the person.
	Through *SlackApp
	// Files are the names and contents posted with it.
	Files map[string][]byte
}

// Say posts to a channel and tells every app in it, as Slack does. It returns the message's ts.
func (s *Slack) Say(channel string, p SlackPost) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := &SlackMessage{User: p.User, Text: p.Text, ThreadTS: p.Thread}
	if p.Through != nil {
		m.AppID = p.Through.ID
		m.Text += "\n*Sent using* <@" + p.Through.BotUserID + ">"
	}
	for name, data := range p.Files {
		f := slackFile{ID: s.id("F"), Name: name, Type: http.DetectContentType(data), Data: data}
		s.files[f.ID] = f
		m.Files = append(m.Files, f)
		m.Subtype = "file_share"
	}
	return s.publish(channel, m)
}

// SayAsApp posts with an app's bot token from outside What Iff.
func (s *Slack) SayAsApp(app *SlackApp, channel, text string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.publish(channel, &SlackMessage{User: app.BotUserID, BotID: app.BotID, AppID: app.ID, Text: text})
}

// Redeliver sends a message's event again under a new envelope, as Slack does when it did not see
// the acknowledgement in time.
func (s *Slack) Redeliver(channel, ts string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range s.channels[channel].messages {
		if m.TS == ts {
			s.announce(s.channels[channel], m)
		}
	}
}

// publish stores a message and queues its event. s.mu is held.
func (s *Slack) publish(channel string, m *SlackMessage) string {
	ch := s.channels[channel]
	s.serial++
	m.TS = fmt.Sprintf("%d.%06d", time.Now().Unix(), s.serial)
	ch.messages = append(ch.messages, m)
	s.announce(ch, m)
	return m.TS
}

func (s *Slack) announce(ch *slackChannel, m *SlackMessage) {
	event := s.messageJSON(ch, m, false)
	event["channel"], event["channel_type"], event["event_ts"] = ch.id, ch.kind("channel", "group"), m.TS
	for _, app := range s.apps {
		if ch.members[app.BotUserID] {
			s.deliver(app, ch.kind("message.channels", "message.groups"), event)
		}
	}
}

// deliver queues an event for an app that subscribed to it and may read it, and sends it if a
// socket is open.
func (s *Slack) deliver(app *SlackApp, subscription string, event map[string]any) {
	if !slices.Contains(app.events, subscription) || !app.has(slackEvents[subscription]) {
		return
	}
	ts, _ := event["ts"].(string)
	env := &slackEnvelope{id: s.id("Env"), ts: ts, payload: map[string]any{
		"token": "verification", "team_id": SlackTeam, "api_app_id": app.ID, "type": "event_callback",
		"event": event, "event_id": s.id("Ev"), "event_time": time.Now().Unix(),
		"authorizations":        []any{map[string]any{"team_id": SlackTeam, "user_id": app.BotUserID, "is_bot": true}},
		"is_ext_shared_channel": false, "event_context": "4-rig",
	}}
	app.pending = append(app.pending, env)
	if n := len(app.sockets); n > 0 {
		s.send(app.sockets[n-1], env)
	} else {
		env.tries = 2 // the first try and the retry at once find nobody
	}
}

// WaitAcknowledged returns once app has acknowledged every event of message ts. Slack wants that
// within three seconds, sends the event again until it comes, and may stop sending events to an app
// that does not answer.
func (s *Slack) WaitAcknowledged(app *SlackApp, ts string) {
	s.t.Helper()
	within(s.t, 10*time.Second, "the app to acknowledge message "+ts, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return !slices.ContainsFunc(app.pending, func(e *slackEnvelope) bool { return e.ts == ts })
	})
}

func (s *Slack) send(sock *slackSocket, env *slackEnvelope) {
	reason := ""
	if env.tries > 0 {
		reason = "timeout"
	}
	msg := map[string]any{"envelope_id": env.id, "type": "events_api", "accepts_response_payload": false,
		"retry_attempt": env.tries, "retry_reason": reason, "payload": env.payload}
	env.tries++
	if !sock.quiet {
		sock.write(msg)
	}
}

func (sock *slackSocket) write(v any) {
	sock.writeMu.Lock()
	defer sock.writeMu.Unlock()
	_ = sock.ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_ = sock.ws.WriteJSON(v)
}

// messageJSON is a message as the Events API and the history methods show it. s.mu is held.
func (s *Slack) messageJSON(_ *slackChannel, m *SlackMessage, metadata bool) map[string]any {
	out := map[string]any{"type": "message", "text": m.Text, "ts": m.TS, "team": SlackTeam}
	if m.User != "" {
		out["user"] = m.User
	}
	if m.ThreadTS != "" {
		out["thread_ts"] = m.ThreadTS
	}
	if m.Subtype != "" {
		out["subtype"] = m.Subtype
	}
	if m.AppID != "" {
		out["app_id"] = m.AppID
	}
	if m.BotID != "" {
		out["bot_id"] = m.BotID
		out["bot_profile"] = map[string]any{"id": m.BotID, "app_id": m.AppID, "name": s.users[m.User], "team_id": SlackTeam}
	}
	if metadata && m.metadata != nil {
		out["metadata"] = m.metadata
	}
	if len(m.Files) > 0 {
		files := []any{}
		for _, f := range m.Files {
			at := s.srv.URL + "/files-pri/" + SlackTeam + "-" + f.ID + "/"
			files = append(files, map[string]any{"id": f.ID, "name": f.Name, "title": f.Name, "mimetype": f.Type,
				"mode": "hosted", "size": len(f.Data), "url_private": at + f.Name, "url_private_download": at + "download/" + f.Name})
		}
		out["files"] = files
	}
	return out
}

// Posts are the messages an app posted to a channel, oldest first.
func (s *Slack) Posts(app *SlackApp, channel string) []SlackMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []SlackMessage
	for _, m := range s.channels[channel].messages {
		if m.BotID == app.BotID {
			out = append(out, *m)
		}
	}
	return out
}

// Reactions are the emoji on a message.
func (s *Slack) Reactions(channel, ts string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m := s.message(channel, ts); m != nil {
		return slices.Clone(m.Reactions)
	}
	return nil
}

// Connections is how many working sockets an app holds.
func (s *Slack) Connections(app *SlackApp) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, sock := range app.sockets {
		if !sock.quiet {
			n++
		}
	}
	return n
}

// Calls is how often a Web API method was called.
func (s *Slack) Calls(method string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, c := range s.calls {
		if c == method {
			n++
		}
	}
	return n
}

// Fail makes the next calls of a method go wrong, one fault each.
func (s *Slack) Fail(method string, faults ...Fault) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.faults[method] = append(s.faults[method], faults...)
}

// Uninstall removes an app from the workspace, which ends its bot token. Its socket stays up:
// app-level tokens outlive it. Slack tells the app with app_uninstalled and tokens_revoked, in
// either order; tell names those that arrive.
func (s *Slack) Uninstall(app *SlackApp, tell ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	app.revoked = true
	for _, event := range tell {
		body := map[string]any{"type": event, "event_ts": "1.1"}
		if event == "tokens_revoked" {
			body["tokens"] = map[string]any{"oauth": []string{}, "bot": []string{app.BotUserID}}
		}
		s.deliver(app, event, body)
	}
}

// RevokeAppToken ends the app-level token. A connection already open lasts until it is recycled.
func (s *Slack) RevokeAppToken(app *SlackApp) {
	s.mu.Lock()
	defer s.mu.Unlock()
	app.socketRevoked = true
}

// Remove takes an app out of a channel and tells it so.
func (s *Slack) Remove(app *SlackApp, channel string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := s.channels[channel]
	delete(ch.members, app.BotUserID)
	event := ch.kind("channel_left", "group_left")
	s.deliver(app, event, map[string]any{"type": event, "channel": channel, "actor_id": "U0ADMIN1", "event_ts": "1.1"})
}

// AskToReconnect sends the disconnect message Slack sends when it recycles a connection, and
// closes it.
func (s *Slack) AskToReconnect(app *SlackApp) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sock := range app.sockets {
		sock.write(map[string]any{"type": "disconnect", "reason": "refresh_requested", "debug_info": map[string]any{"host": "applink-rig"}})
	}
	app.sockets = nil
}

// GoQuiet leaves the app's connections open and silent: no events, no pings, no answers. This is
// what a dropped network path looks like from the server's side.
func (s *Slack) GoQuiet(app *SlackApp) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sock := range app.sockets {
		sock.quiet = true
	}
}

func (s *Slack) message(channel, ts string) *SlackMessage {
	ch := s.channels[channel]
	if ch == nil {
		return nil
	}
	for _, m := range ch.messages {
		if m.TS == ts {
			return m
		}
	}
	return nil
}

func (s *Slack) serve(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasPrefix(r.URL.Path, "/api/"):
		s.serveAPI(w, r, strings.TrimPrefix(r.URL.Path, "/api/"))
	case r.URL.Path == "/link/":
		s.serveSocket(w, r)
	case strings.HasPrefix(r.URL.Path, "/files-pri/"):
		s.serveFile(w, r)
	case strings.HasPrefix(r.URL.Path, "/upload/"):
		s.serveUpload(w, r)
	default:
		s.t.Errorf("slack: request for %s, which Slack does not serve", r.URL.Path)
		http.NotFound(w, r)
	}
}

// slackMethod is a Web API method: the scopes of which it needs one, its arguments, and what it
// does. It answers with fields, or a Slack error code.
type slackMethod struct {
	scopes []string
	args   []string
	appTok bool
	do     func(s *Slack, app *SlackApp, form url.Values) (map[string]any, string)
}

var slackMethods map[string]slackMethod

func init() {
	history := []string{"channels:history", "groups:history"}
	read := []string{"channels:read", "groups:read"}
	slackMethods = map[string]slackMethod{
		"auth.test":             {do: (*Slack).authTest},
		"bots.info":             {scopes: []string{"users:read"}, args: []string{"bot"}, do: (*Slack).botsInfo},
		"users.info":            {scopes: []string{"users:read"}, args: []string{"user"}, do: (*Slack).usersInfo},
		"apps.connections.open": {appTok: true, do: (*Slack).connectionsOpen},
		"chat.postMessage": {scopes: []string{"chat:write"},
			args: []string{"channel", "text", "thread_ts", "link_names", "metadata"}, do: (*Slack).postMessage},
		"conversations.history": {scopes: history, args: []string{"channel", "limit", "oldest", "include_all_metadata"}, do: (*Slack).history},
		"conversations.replies": {scopes: history, args: []string{"channel", "ts", "limit", "oldest", "include_all_metadata"}, do: (*Slack).replies},
		"conversations.list":    {scopes: read, args: []string{"types", "exclude_archived", "limit", "cursor"}, do: (*Slack).conversationsList},
		"conversations.join":    {scopes: []string{"channels:join"}, args: []string{"channel"}, do: (*Slack).conversationsJoin},
		"reactions.add":         {scopes: []string{"reactions:write"}, args: []string{"channel", "timestamp", "name"}, do: (*Slack).reactionsAdd},
		"reactions.remove":      {scopes: []string{"reactions:write"}, args: []string{"channel", "timestamp", "name"}, do: (*Slack).reactionsRemove},
		"files.getUploadURLExternal": {scopes: []string{"files:write"}, args: []string{"filename", "length"},
			do: (*Slack).uploadURL},
		"files.completeUploadExternal": {scopes: []string{"files:write"}, args: []string{"files", "channel_id", "thread_ts"},
			do: (*Slack).completeUpload},
	}
}

func (s *Slack) serveAPI(w http.ResponseWriter, r *http.Request, name string) {
	method, ok := slackMethods[name]
	if !ok {
		s.t.Errorf("slack: unknown method %s", name)
		answerSlack(w, nil, "unknown_method")
		return
	}
	if err := r.ParseForm(); err != nil || r.Method != http.MethodPost {
		answerSlack(w, nil, "invalid_form_data")
		return
	}
	for arg := range r.PostForm {
		if !slices.Contains(method.args, arg) {
			s.t.Errorf("slack: %s has no argument %q", name, arg)
		}
	}

	s.mu.Lock()
	s.calls = append(s.calls, name)
	fault := NoFault
	if time.Now().Before(s.limited[name]) {
		fault = RateLimited
	} else if f := s.faults[name]; len(f) > 0 {
		fault, s.faults[name] = f[0], f[1:]
		if fault == RateLimited {
			s.limited[name] = time.Now().Add(rateLimit)
		}
	}
	var fields map[string]any
	app, code := s.authorize(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), method)
	if code == "" && fault != ServerError && fault != RateLimited {
		fields, code = method.do(s, app, r.PostForm)
	}
	s.mu.Unlock()

	switch fault {
	case ServerError:
		w.WriteHeader(http.StatusServiceUnavailable)
	case RateLimited:
		w.Header().Set("Retry-After", strconv.Itoa(int(rateLimit.Seconds())))
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"ok":false,"error":"ratelimited"}`)
	case AnswerLost:
		panic(http.ErrAbortHandler) // drops the connection without an answer
	default:
		answerSlack(w, fields, code)
	}
}

func answerSlack(w http.ResponseWriter, fields map[string]any, code string) {
	out := map[string]any{"ok": code == ""}
	for k, v := range fields {
		out[k] = v
	}
	if code != "" {
		out["error"] = code
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(out)
}

// authorize finds the app a token belongs to, or the code Slack refuses it with. s.mu is held.
func (s *Slack) authorize(token string, m slackMethod) (*SlackApp, string) {
	if token == "" {
		return nil, "not_authed"
	}
	for _, app := range s.apps {
		switch token {
		case app.BotToken:
			switch {
			case app.revoked:
				return nil, "token_revoked"
			case m.appTok:
				return nil, "not_allowed_token_type"
			case len(m.scopes) > 0 && !slices.ContainsFunc(m.scopes, app.has):
				return nil, "missing_scope"
			}
			return app, ""
		case app.AppToken:
			if !m.appTok {
				return nil, "not_allowed_token_type"
			}
			if app.socketRevoked {
				return nil, "token_revoked"
			}
			return app, ""
		}
	}
	return nil, "invalid_auth"
}

func (s *Slack) authTest(app *SlackApp, _ url.Values) (map[string]any, string) {
	return map[string]any{"url": "https://rig.slack.com/", "team": "Rig", "team_id": SlackTeam,
		"user": strings.ToLower(app.Name), "user_id": app.BotUserID, "bot_id": app.BotID, "is_enterprise_install": false}, ""
}

func (s *Slack) botsInfo(_ *SlackApp, form url.Values) (map[string]any, string) {
	for _, a := range s.apps {
		if a.BotID == form.Get("bot") {
			return map[string]any{"bot": map[string]any{"id": a.BotID, "app_id": a.ID, "user_id": a.BotUserID, "name": a.Name, "deleted": false}}, ""
		}
	}
	return nil, "bot_not_found"
}

func (s *Slack) usersInfo(_ *SlackApp, form url.Values) (map[string]any, string) {
	id := form.Get("user")
	name, ok := s.users[id]
	if !ok {
		return nil, "user_not_found"
	}
	bot := slices.ContainsFunc(s.apps, func(a *SlackApp) bool { return a.BotUserID == id })
	return map[string]any{"user": map[string]any{"id": id, "team_id": SlackTeam, "name": strings.ToLower(name), "deleted": false,
		"real_name": name, "is_bot": bot, "profile": map[string]any{"real_name": name, "display_name": strings.ToLower(name)}}}, ""
}

func (s *Slack) connectionsOpen(app *SlackApp, _ url.Values) (map[string]any, string) {
	ticket := s.id("tick")
	s.tickets[ticket] = app
	return map[string]any{"url": "wss" + strings.TrimPrefix(s.srv.URL, "https") + "/link/?ticket=" + ticket + "&app_id=" + app.ID}, ""
}

// member is the channel when app may act in it, or the code Slack refuses with.
func (s *Slack) member(app *SlackApp, id string) (*slackChannel, string) {
	ch := s.channels[id]
	switch {
	case ch == nil:
		return nil, "channel_not_found"
	case !ch.members[app.BotUserID]:
		return nil, "not_in_channel"
	}
	return ch, ""
}

func (s *Slack) postMessage(app *SlackApp, form url.Values) (map[string]any, string) {
	ch, code := s.member(app, form.Get("channel"))
	thread, text := form.Get("thread_ts"), form.Get("text")
	switch {
	case code != "":
		return nil, code
	case ch.archived:
		return nil, "is_archived"
	case strings.TrimSpace(text) == "":
		return nil, "no_text"
	case len([]rune(text)) > 4000:
		// Slack cuts longer texts into several messages where it likes, so a caller must not rely
		// on it.
		s.t.Errorf("slack: a message of %d characters; Slack shows at most 4000", len([]rune(text)))
	case thread != "" && s.message(ch.id, thread) == nil:
		return nil, "thread_not_found"
	}
	m := &SlackMessage{User: app.BotUserID, BotID: app.BotID, AppID: app.ID, Text: text, ThreadTS: thread}
	if raw := form.Get("metadata"); raw != "" {
		var meta struct {
			EventType    string         `json:"event_type"`
			EventPayload map[string]any `json:"event_payload"`
		}
		if json.Unmarshal([]byte(raw), &meta) != nil || meta.EventType == "" || meta.EventPayload == nil {
			return nil, "invalid_metadata_format"
		}
		m.metadata = json.RawMessage(raw)
	}
	ts := s.publish(ch.id, m)
	return map[string]any{"channel": ch.id, "ts": ts, "message": s.messageJSON(ch, m, true)}, ""
}

// page picks the messages of a history call: at most limit, not older than oldest.
func (s *Slack) page(ch *slackChannel, form url.Values, keep func(*SlackMessage) bool) []any {
	limit, err := strconv.Atoi(form.Get("limit"))
	if err != nil || limit <= 0 {
		limit = 100
	}
	oldest, _ := strconv.ParseFloat(form.Get("oldest"), 64)
	out := []any{}
	for _, m := range ch.messages {
		at, _ := strconv.ParseFloat(m.TS, 64)
		// A thread's first message comes back whatever its age.
		if keep(m) && (at > oldest || m.TS == form.Get("ts")) && len(out) < limit {
			out = append(out, s.messageJSON(ch, m, form.Get("include_all_metadata") == "true"))
		}
	}
	return out
}

func (s *Slack) history(app *SlackApp, form url.Values) (map[string]any, string) {
	ch, code := s.member(app, form.Get("channel"))
	if code == "" && !app.has(ch.historyScope()) {
		code = "missing_scope"
	}
	if code != "" {
		return nil, code
	}
	// The channel's own messages only; a thread's replies are in conversations.replies.
	msgs := s.page(ch, form, func(m *SlackMessage) bool { return m.ThreadTS == "" || m.ThreadTS == m.TS })
	slices.Reverse(msgs)
	return map[string]any{"messages": msgs, "has_more": false}, ""
}

func (s *Slack) replies(app *SlackApp, form url.Values) (map[string]any, string) {
	ch, code := s.member(app, form.Get("channel"))
	if code == "" && !app.has(ch.historyScope()) {
		code = "missing_scope"
	}
	if code != "" {
		return nil, code
	}
	root := form.Get("ts")
	if s.message(ch.id, root) == nil {
		return nil, "thread_not_found"
	}
	return map[string]any{"has_more": false,
		"messages": s.page(ch, form, func(m *SlackMessage) bool { return m.TS == root || m.ThreadTS == root })}, ""
}

func (s *Slack) channelJSON(app *SlackApp, ch *slackChannel) map[string]any {
	return map[string]any{"id": ch.id, "name": ch.name, "is_channel": true, "is_private": ch.private,
		"is_archived": ch.archived, "is_member": ch.members[app.BotUserID], "num_members": len(ch.members)}
}

func (s *Slack) conversationsList(app *SlackApp, form url.Values) (map[string]any, string) {
	types := []string{"public_channel"}
	if form.Get("types") != "" {
		types = strings.Split(form.Get("types"), ",")
	}
	for _, kind := range types {
		scope, ok := map[string]string{"public_channel": "channels:read", "private_channel": "groups:read"}[kind]
		if !ok {
			return nil, "invalid_types"
		}
		if !app.has(scope) {
			return nil, "missing_scope"
		}
	}
	list := []any{}
	for _, ch := range s.channels {
		hidden := ch.private && !ch.members[app.BotUserID] || ch.archived && form.Get("exclude_archived") == "true"
		if slices.Contains(types, ch.kind("public_channel", "private_channel")) && !hidden {
			list = append(list, s.channelJSON(app, ch))
		}
	}
	return map[string]any{"channels": list, "response_metadata": map[string]any{"next_cursor": ""}}, ""
}

func (s *Slack) conversationsJoin(app *SlackApp, form url.Values) (map[string]any, string) {
	ch := s.channels[form.Get("channel")]
	switch {
	case ch == nil || ch.private && !ch.members[app.BotUserID]:
		return nil, "channel_not_found"
	case ch.private:
		return nil, "method_not_supported_for_channel_type"
	case ch.archived:
		return nil, "is_archived"
	}
	ch.members[app.BotUserID] = true
	return map[string]any{"channel": s.channelJSON(app, ch)}, ""
}

func (s *Slack) reactionsAdd(app *SlackApp, form url.Values) (map[string]any, string) {
	m := s.message(form.Get("channel"), form.Get("timestamp"))
	switch {
	case m == nil:
		return nil, "message_not_found"
	case slices.Contains(m.Reactions, form.Get("name")):
		return nil, "already_reacted"
	}
	m.Reactions = append(m.Reactions, form.Get("name"))
	return nil, ""
}

func (s *Slack) reactionsRemove(app *SlackApp, form url.Values) (map[string]any, string) {
	m := s.message(form.Get("channel"), form.Get("timestamp"))
	if m == nil {
		return nil, "message_not_found"
	}
	i := slices.Index(m.Reactions, form.Get("name"))
	if i < 0 {
		return nil, "no_reaction"
	}
	m.Reactions = slices.Delete(m.Reactions, i, i+1)
	return nil, ""
}

func (s *Slack) uploadURL(_ *SlackApp, form url.Values) (map[string]any, string) {
	size, err := strconv.Atoi(form.Get("length"))
	if err != nil || size <= 0 || form.Get("filename") == "" {
		return nil, "invalid_arguments"
	}
	id := s.id("F")
	s.uploads[id] = &slackUpload{file: slackFile{ID: id, Name: form.Get("filename")}, size: size}
	return map[string]any{"upload_url": s.srv.URL + "/upload/" + id, "file_id": id}, ""
}

func (s *Slack) completeUpload(app *SlackApp, form url.Values) (map[string]any, string) {
	ch, code := s.member(app, form.Get("channel_id"))
	if code != "" {
		return nil, code
	}
	var files []struct {
		ID    string `json:"id"`
		Title string `json:"title"`
	}
	if json.Unmarshal([]byte(form.Get("files")), &files) != nil || len(files) == 0 {
		return nil, "invalid_arguments"
	}
	m := &SlackMessage{User: app.BotUserID, BotID: app.BotID, AppID: app.ID, Subtype: "file_share", ThreadTS: form.Get("thread_ts")}
	for _, f := range files {
		up := s.uploads[f.ID]
		if up == nil || !up.sent {
			return nil, "file_not_found"
		}
		m.Files = append(m.Files, up.file)
	}
	s.publish(ch.id, m)
	return map[string]any{"files": files}, ""
}

func (s *Slack) serveUpload(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	up := s.uploads[strings.TrimPrefix(r.URL.Path, "/upload/")]
	s.mu.Unlock()
	file, _, err := r.FormFile("file")
	if up == nil || err != nil {
		refuseSlack(w, http.StatusBadRequest, "no such upload")
		return
	}
	data, _ := io.ReadAll(file)
	if len(data) != up.size {
		refuseSlack(w, http.StatusBadRequest, "size mismatch")
		return
	}
	s.mu.Lock()
	up.file.Data, up.sent = data, true
	s.mu.Unlock()
	fmt.Fprintf(w, "OK - %d", len(data))
}

// refuseSlack answers in plain text, as Slack does outside the Web API.
func refuseSlack(w http.ResponseWriter, status int, why string) {
	w.WriteHeader(status)
	_, _ = io.WriteString(w, why)
}

func (s *Slack) serveFile(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, id, _ := strings.Cut(strings.Split(r.URL.Path, "/")[2], "-")
	if _, code := s.authorize(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), slackMethod{scopes: []string{"files:read"}}); code != "" {
		// Slack sends whoever may not read a file to its sign-in page.
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<!DOCTYPE html><title>Sign in | Slack</title>")
		return
	}
	f, ok := s.files[id]
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", f.Type)
	_, _ = w.Write(f.Data)
}

func (s *Slack) serveSocket(w http.ResponseWriter, r *http.Request) {
	ticket := r.URL.Query().Get("ticket")
	s.mu.Lock()
	app := s.tickets[ticket]
	delete(s.tickets, ticket) // each URL opens one connection
	s.mu.Unlock()
	if app == nil {
		refuseSlack(w, http.StatusForbidden, "invalid ticket")
		return
	}
	ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	sock := &slackSocket{ws: ws}
	ws.SetPingHandler(func(data string) error {
		s.mu.Lock()
		quiet := sock.quiet
		s.mu.Unlock()
		if quiet {
			return nil
		}
		return ws.WriteControl(websocket.PongMessage, []byte(data), time.Now().Add(5*time.Second))
	})

	s.mu.Lock()
	sock.write(map[string]any{"type": "hello", "num_connections": len(app.sockets) + 1,
		"debug_info":      map[string]any{"host": "applink-rig", "build_number": 1, "approximate_connection_time": 18060},
		"connection_info": map[string]any{"app_id": app.ID}})
	app.sockets = append(app.sockets, sock)
	app.pending = slices.DeleteFunc(app.pending, func(e *slackEnvelope) bool { return e.tries >= slackTries })
	for _, env := range app.pending {
		s.send(sock, env)
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		app.sockets = slices.DeleteFunc(app.sockets, func(x *slackSocket) bool { return x == sock })
		s.mu.Unlock()
	}()

	for {
		_, raw, err := ws.ReadMessage()
		if err != nil {
			return
		}
		var ack map[string]json.RawMessage
		var id string
		if json.Unmarshal(raw, &ack) != nil || json.Unmarshal(ack["envelope_id"], &id) != nil || len(ack) != 1 {
			s.t.Errorf("slack: not an acknowledgement: %s", raw)
			continue
		}
		s.mu.Lock()
		if !sock.quiet {
			app.pending = slices.DeleteFunc(app.pending, func(e *slackEnvelope) bool { return e.id == id })
		}
		s.mu.Unlock()
	}
}
