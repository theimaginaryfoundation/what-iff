package connectorrig

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/buzzrelay/nostr"
)

// Buzz is a Buzz community on loopback: a Nostr relay with its HTTP bridge and media store. Reading
// and posting are for members, every event's id and signature are checked, and it fails the scenario
// on a request a Buzz relay has no meaning for. The wire format follows the NIPs: 01 (events,
// subscriptions), 11 (relay document), 29 (channels), 42 (socket sign-in), 98 (HTTP sign-in), 92
// (files), and BUD-11 (media sign-in).
type Buzz struct {
	t    testing.TB
	srv  *httptest.Server
	keys *nostr.Keys

	mu       sync.Mutex
	members  map[string]bool
	channels map[string]*buzzChannel
	events   []nostr.Event
	media    map[string][]byte // digest -> file
	used     map[string]bool   // ids of HTTP sign-in events, which count once
	sockets  []*buzzSocket
	faults   []Fault
	tries    int
}

// BuzzPerson is someone in the community, with their own Nostr keys.
type BuzzPerson struct {
	Name string
	keys *nostr.Keys
}

// PubKey is the person's public key.
func (p *BuzzPerson) PubKey() string { return p.keys.PublicKey() }

// BuzzPost is a message to post.
type BuzzPost struct {
	Text string
	// Mentions are the public keys the message tags.
	Mentions []string
	// Root and Parent place a reply: the thread's first message, and the one replied to.
	Root, Parent string
	// Files are attached by name.
	Files map[string][]byte
}

type buzzChannel struct{ members map[string]bool }

type buzzSocket struct {
	ws     *websocket.Conn
	pubkey string // "" until signed in
	subs   map[string]buzzFilter
	// quiet: the network dropped the connection without closing it. Nothing arrives either way.
	quiet bool
}

func (s *buzzSocket) write(v ...any) {
	_ = s.ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_ = s.ws.WriteJSON(v)
}

const (
	buzzKindProfile  = 0
	buzzKindMessage  = 9
	buzzKindTyping   = 20002
	buzzKindSignIn   = 22242
	buzzKindMedia    = 24242
	buzzKindHTTPAuth = 27235
	buzzKindChannel  = 39000
	// buzzMaxMessage is the longest message, in bytes.
	buzzMaxMessage = 64 * 1024
	buzzNotMember  = "restricted: not a member of this community"
)

// NewBuzz starts an empty community.
func NewBuzz(t testing.TB) *Buzz {
	keys, err := nostr.GenerateKeys()
	require.NoError(t, err)
	b := &Buzz{t: t, keys: keys, members: map[string]bool{}, channels: map[string]*buzzChannel{}, media: map[string][]byte{}, used: map[string]bool{}}
	b.srv = httptest.NewServer(http.HandlerFunc(b.serve))
	t.Cleanup(func() {
		b.mu.Lock()
		for _, s := range b.sockets {
			_ = s.ws.Close()
		}
		b.mu.Unlock()
		b.srv.Close()
	})
	return b
}

// URL is the community's address. It is plain http on loopback, which the relay takes only with
// BUZZ_ALLOW_PRIVATE_RELAYS, its setting for local development.
func (b *Buzz) URL() string { return b.srv.URL }

func (b *Buzz) wsURL() string { return "ws" + strings.TrimPrefix(b.srv.URL, "http") }

// AddPerson adds a member with a profile.
func (b *Buzz) AddPerson(name string) *BuzzPerson {
	keys, err := nostr.GenerateKeys()
	require.NoError(b.t, err)
	p := &BuzzPerson{Name: name, keys: keys}
	b.AddMember(p.PubKey())
	raw, _ := json.Marshal(map[string]any{"name": strings.ToLower(name), "display_name": name})
	b.publish(p.keys, buzzKindProfile, nil, string(raw))
	return p
}

// AddMember lets a public key into the community, as its admin does.
func (b *Buzz) AddMember(pubkey string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.members[pubkey] = true
}

// AddChannel adds a channel and returns its id.
func (b *Buzz) AddChannel(name string, members ...string) string {
	id := uuid.NewString()
	ch := &buzzChannel{members: map[string]bool{}}
	for _, m := range members {
		ch.members[m] = true
	}
	b.mu.Lock()
	b.channels[id] = ch
	b.mu.Unlock()
	b.publish(b.keys, buzzKindChannel, nostr.Tags{{"d", id}, {"name", name}, {"t", "stream"}, {"private"}}, "")
	return id
}

// Say posts a message as someone and returns its id.
func (b *Buzz) Say(from *BuzzPerson, channel string, p BuzzPost) string {
	return b.SayAs(from.keys, channel, p)
}

// SayAs posts a message signed with keys.
func (b *Buzz) SayAs(keys *nostr.Keys, channel string, p BuzzPost) string {
	tags := nostr.Tags{{"h", channel}}
	if p.Root != "" && p.Root != p.Parent {
		tags = append(tags, []string{"e", p.Root, "", "root"})
	}
	if p.Parent != "" {
		tags = append(tags, []string{"e", p.Parent, "", "reply"})
	}
	for _, m := range p.Mentions {
		tags = append(tags, []string{"p", m})
	}
	for name, data := range p.Files {
		sum := sha256.Sum256(data)
		digest := hex.EncodeToString(sum[:])
		b.mu.Lock()
		b.media[digest] = data
		b.mu.Unlock()
		tags = append(tags, []string{"imeta", "url " + b.URL() + "/media/" + digest + ".bin", "m " + http.DetectContentType(data),
			"x " + digest, "size " + strconv.Itoa(len(data)), "filename " + name})
	}
	return b.publish(keys, buzzKindMessage, tags, p.Text)
}

// publish signs an event and has the community take it, which must work.
func (b *Buzz) publish(keys *nostr.Keys, kind int, tags nostr.Tags, content string) string {
	ev := nostr.Event{CreatedAt: time.Now().Unix(), Kind: kind, Tags: tags, Content: content}
	if ev.Tags == nil {
		ev.Tags = nostr.Tags{}
	}
	require.NoError(b.t, ev.Sign(keys))
	b.mu.Lock()
	defer b.mu.Unlock()
	accepted, reason := b.take(ev)
	require.True(b.t, accepted && reason == "", "buzz: the scenario's own event was refused: %s", reason)
	return ev.ID
}

// Redeliver sends message id to its subscribers once more.
func (b *Buzz) Redeliver(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.deliver(*b.event(id))
}

// Posts are the messages in a channel signed by pubkey, oldest first.
func (b *Buzz) Posts(pubkey, channel string) []BuzzMessage {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []BuzzMessage
	for _, ev := range b.events {
		if ev.Kind == buzzKindMessage && ev.PubKey == pubkey && ev.Tags.Value("h") == channel {
			m := BuzzMessage{ID: ev.ID, Text: ev.Content, Mentions: ev.Tags.Values("p")}
			for _, tag := range ev.Tags {
				if tag[0] == "e" && tag[3] == "reply" {
					m.Parent = tag[1]
				}
			}
			out = append(out, m)
		}
	}
	return out
}

// BuzzMessage is a message in a channel.
type BuzzMessage struct {
	ID, Text string
	// Parent is the message it replies to.
	Parent   string
	Mentions []string
}

// Connections counts pubkey's live, signed-in connections.
func (b *Buzz) Connections(pubkey string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, s := range b.sockets {
		if s.pubkey == pubkey && !s.quiet && len(s.subs) > 0 {
			n++
		}
	}
	return n
}

// Hangup closes everybody's connections, as a relay that restarts does.
func (b *Buzz) Hangup() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.hangup(func(*buzzSocket) bool { return true })
}

func (b *Buzz) hangup(which func(*buzzSocket) bool) {
	b.sockets = slices.DeleteFunc(b.sockets, func(s *buzzSocket) bool {
		if !which(s) {
			return false
		}
		_ = s.ws.Close()
		return true
	})
}

// GoQuiet cuts the network path of everybody's connections without closing them.
func (b *Buzz) GoQuiet() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, s := range b.sockets {
		s.quiet = true
	}
}

// RemoveMember takes a public key out of the community, which ends its connections.
func (b *Buzz) RemoveMember(pubkey string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.members, pubkey)
	b.hangup(func(s *buzzSocket) bool { return s.pubkey == pubkey })
}

// RemoveFromChannel takes a public key out of a channel, which ends its subscriptions there.
func (b *Buzz) RemoveFromChannel(pubkey, channel string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.channels[channel].members, pubkey)
	for _, s := range b.sockets {
		for id, f := range s.subs {
			if s.pubkey == pubkey && slices.Contains(f.Channels, channel) {
				delete(s.subs, id)
				s.write("CLOSED", id, "restricted: not a member of this channel")
			}
		}
	}
}

// Fail makes the next messages posted over HTTP go wrong, one fault each.
func (b *Buzz) Fail(faults ...Fault) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.faults = append(b.faults, faults...)
}

// PostCalls is how often a message was posted over HTTP, whatever came of it.
func (b *Buzz) PostCalls() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.tries
}

func (b *Buzz) event(id string) *nostr.Event {
	i := slices.IndexFunc(b.events, func(ev nostr.Event) bool { return ev.ID == id })
	if i < 0 {
		return nil
	}
	return &b.events[i]
}

// take judges an event as the relay does, stores it and hands it to the subscribers. A refused
// event comes back with the reason; one it already has is accepted again and not sent on. b.mu is held.
func (b *Buzz) take(ev nostr.Event) (bool, string) {
	switch {
	case ev.Verify() != nil:
		return false, "invalid: bad event id or signature"
	case time.Since(time.Unix(ev.CreatedAt, 0)).Abs() > 15*time.Minute:
		return false, "invalid: created_at is too far from now"
	case ev.PubKey != b.keys.PublicKey() && !b.members[ev.PubKey]:
		return false, buzzNotMember
	case b.event(ev.ID) != nil:
		return true, "duplicate: already have this event"
	}
	if ev.Kind == buzzKindMessage || ev.Kind == buzzKindTyping {
		ch := b.channels[ev.Tags.Value("h")]
		if ch == nil || !ch.members[ev.PubKey] {
			return false, "restricted: not a member of this channel"
		}
		if len(ev.Content) > buzzMaxMessage {
			return false, "invalid: content is too long"
		}
		for _, tag := range ev.Tags {
			switch tag[0] {
			case "e":
				if parent := b.event(tag[1]); len(tag) != 4 || (tag[3] != "root" && tag[3] != "reply") || parent == nil || parent.Tags.Value("h") != ev.Tags.Value("h") {
					return false, "invalid: a reply must name a message in its channel, marked root or reply"
				}
			case "p":
				if _, err := nostr.NormalizePubKey(tag[1]); err != nil {
					return false, "invalid: bad p tag"
				}
			}
		}
	}
	if ev.Kind != buzzKindTyping { // ephemeral
		b.events = append(b.events, ev)
	}
	b.deliver(ev)
	return true, ""
}

func (b *Buzz) deliver(ev nostr.Event) {
	for _, s := range b.sockets {
		for id, f := range s.subs {
			if !s.quiet && f.matches(ev) {
				s.write("EVENT", id, ev)
			}
		}
	}
}

// buzzFilter is a NIP-01 filter, with the fields the community answers to.
type buzzFilter struct {
	IDs      []string `json:"ids"`
	Kinds    []int    `json:"kinds"`
	Authors  []string `json:"authors"`
	Channels []string `json:"#h"`
	Names    []string `json:"#d"`
	Mentions []string `json:"#p"`
	Since    *int64   `json:"since"`
	Limit    *int     `json:"limit"`
}

func (f buzzFilter) matches(ev nostr.Event) bool {
	tagged := func(want []string, name string) bool {
		return want == nil || slices.ContainsFunc(want, func(v string) bool { return ev.Tags.Has(name, v) })
	}
	return (f.IDs == nil || slices.Contains(f.IDs, ev.ID)) &&
		(f.Kinds == nil || slices.Contains(f.Kinds, ev.Kind)) &&
		(f.Authors == nil || slices.Contains(f.Authors, ev.PubKey)) &&
		tagged(f.Channels, "h") && tagged(f.Names, "d") && tagged(f.Mentions, "p") &&
		(f.Since == nil || ev.CreatedAt >= *f.Since)
}

// strict decodes JSON and fails the scenario on a field the relay does not know.
func (b *Buzz) strict(raw []byte, into any) bool {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		b.t.Errorf("buzz: cannot read %.300s: %v", raw, err)
		return false
	}
	return true
}

func (b *Buzz) serve(w http.ResponseWriter, r *http.Request) {
	digest, isMedia := strings.CutPrefix(r.URL.Path, "/media/")
	switch {
	case r.URL.Path == "/" && websocket.IsWebSocketUpgrade(r):
		b.socket(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/" && r.Header.Get("Accept") == "application/nostr+json":
		answerBuzz(w, http.StatusOK, map[string]any{"name": "Rig Community", "self": b.keys.PublicKey(),
			"software": "https://github.com/block/buzz", "version": "0.0.0-rig", "supported_nips": []int{1, 11, 29, 42, 98},
			"limitation": map[string]any{"auth_required": true, "restricted_writes": true, "max_message_length": buzzMaxMessage}})
	case r.Method == http.MethodPost && (r.URL.Path == "/query" || r.URL.Path == "/events"):
		b.bridge(w, r)
	case r.Method == http.MethodGet && isMedia:
		b.file(w, r, strings.TrimSuffix(digest, ".bin"))
	default:
		b.t.Errorf("buzz: no such endpoint: %s %s", r.Method, r.URL.Path)
		answerBuzz(w, http.StatusNotFound, map[string]any{"error": "not found"})
	}
}

func answerBuzz(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// signedIn reads the event in a request's Authorization header, which must be of kind, fresh and
// used once. b.mu is held.
func (b *Buzz) signedIn(r *http.Request, kind int) (nostr.Event, string) {
	var ev nostr.Event
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(r.Header.Get("Authorization"), "Nostr "))
	switch {
	case err != nil || json.Unmarshal(raw, &ev) != nil || ev.Verify() != nil || ev.Kind != kind:
		return ev, "auth-required: bad authorization"
	case time.Since(time.Unix(ev.CreatedAt, 0)).Abs() > time.Minute:
		return ev, "auth-required: stale authorization"
	case b.used[ev.ID]:
		return ev, "auth-required: authorization already used"
	}
	b.used[ev.ID] = true
	return ev, ""
}

func (b *Buzz) bridge(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	sum := sha256.Sum256(body)
	b.mu.Lock()
	auth, refused := b.signedIn(r, buzzKindHTTPAuth)
	if refused == "" && (auth.Tags.Value("u") != b.URL()+r.URL.Path || auth.Tags.Value("method") != r.Method || auth.Tags.Value("payload") != hex.EncodeToString(sum[:])) {
		refused = "auth-required: the authorization is for another request"
	}
	if refused != "" {
		b.mu.Unlock()
		answerBuzz(w, http.StatusUnauthorized, map[string]any{"error": refused})
		return
	}
	if !b.members[auth.PubKey] {
		b.mu.Unlock()
		answerBuzz(w, http.StatusForbidden, map[string]any{"error": buzzNotMember})
		return
	}
	if r.URL.Path == "/query" {
		var filters []buzzFilter
		found := []nostr.Event{}
		if b.strict(body, &filters) {
			for _, f := range filters {
				found = append(found, b.find(f, auth.PubKey)...)
			}
		}
		b.mu.Unlock()
		answerBuzz(w, http.StatusOK, found)
		return
	}

	var ev nostr.Event
	fault := NoFault
	var accepted bool
	var reason string
	if b.strict(body, &ev) {
		if ev.Kind == buzzKindMessage {
			b.tries++
			if len(b.faults) > 0 {
				fault, b.faults = b.faults[0], b.faults[1:]
			}
		}
		switch {
		case fault == ServerError || fault == RateLimited:
		case ev.PubKey != auth.PubKey:
			reason = "restricted: signed in as someone else"
		default:
			accepted, reason = b.take(ev)
		}
	}
	b.mu.Unlock()
	switch fault {
	case ServerError:
		answerBuzz(w, http.StatusServiceUnavailable, map[string]any{"error": "unavailable"})
	case RateLimited:
		w.Header().Set("Retry-After", strconv.Itoa(int(rateLimit.Seconds())))
		answerBuzz(w, http.StatusTooManyRequests, map[string]any{"error": "rate limited"})
	case AnswerLost:
		panic(http.ErrAbortHandler) // drops the connection without an answer
	default:
		answerBuzz(w, http.StatusOK, map[string]any{"event_id": ev.ID, "accepted": accepted, "message": reason})
	}
}

// find is what pubkey may read of what f asks for, newest first. b.mu is held.
func (b *Buzz) find(f buzzFilter, pubkey string) []nostr.Event {
	var out []nostr.Event
	for i := len(b.events) - 1; i >= 0; i-- {
		ev := b.events[i]
		if ch := b.channels[ev.Tags.Value("h")]; ch != nil && !ch.members[pubkey] {
			continue
		}
		if f.matches(ev) && (f.Limit == nil || len(out) < *f.Limit) {
			out = append(out, ev)
		}
	}
	return out
}

func (b *Buzz) file(w http.ResponseWriter, r *http.Request, digest string) {
	b.mu.Lock()
	auth, refused := b.signedIn(r, buzzKindMedia)
	expires, _ := strconv.ParseInt(auth.Tags.Value("expiration"), 10, 64)
	ok := refused == "" && b.members[auth.PubKey] && auth.Tags.Value("t") == "get" && auth.Tags.Value("x") == digest &&
		"http://"+auth.Tags.Value("server") == b.URL() && expires > time.Now().Unix()
	data, found := b.media[digest]
	b.mu.Unlock()
	switch {
	case !ok:
		answerBuzz(w, http.StatusUnauthorized, map[string]any{"error": "auth-required: " + refused})
	case !found:
		answerBuzz(w, http.StatusNotFound, map[string]any{"error": "not found"})
	default:
		_, _ = w.Write(data)
	}
}

// socket is one relay connection: a challenge, the answer to it, then subscriptions.
func (b *Buzz) socket(w http.ResponseWriter, r *http.Request) {
	ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
	if err != nil {
		return
	}
	s := &buzzSocket{ws: ws, subs: map[string]buzzFilter{}}
	challenge := uuid.NewString()
	ws.SetPingHandler(func(data string) error {
		b.mu.Lock()
		quiet := s.quiet
		b.mu.Unlock()
		if quiet {
			return nil
		}
		return ws.WriteControl(websocket.PongMessage, []byte(data), time.Now().Add(5*time.Second))
	})
	b.mu.Lock()
	b.sockets = append(b.sockets, s)
	s.write("AUTH", challenge)
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		b.hangup(func(other *buzzSocket) bool { return other == s })
		b.mu.Unlock()
		_ = ws.Close()
	}()
	for {
		_, raw, err := ws.ReadMessage()
		if err != nil {
			return
		}
		b.mu.Lock()
		if !s.quiet {
			b.hear(s, raw, challenge)
		}
		b.mu.Unlock()
	}
}

// hear handles one message from a client. b.mu is held.
func (b *Buzz) hear(s *buzzSocket, raw []byte, challenge string) {
	var msg []json.RawMessage
	var kind string
	if json.Unmarshal(raw, &msg) != nil || len(msg) < 2 || json.Unmarshal(msg[0], &kind) != nil {
		b.t.Errorf("buzz: not a client message: %.300s", raw)
		return
	}
	switch kind {
	case "AUTH":
		var ev nostr.Event
		if !b.strict(msg[1], &ev) {
			return
		}
		switch {
		case ev.Verify() != nil || ev.Kind != buzzKindSignIn || ev.Tags.Value("challenge") != challenge || ev.Tags.Value("relay") != b.wsURL():
			s.write("OK", ev.ID, false, "auth-required: bad authentication")
		case !b.members[ev.PubKey]:
			s.write("OK", ev.ID, false, buzzNotMember)
		default:
			s.pubkey = ev.PubKey
			s.write("OK", ev.ID, true, "")
		}
	case "REQ":
		var id string
		var f buzzFilter
		if len(msg) != 3 || json.Unmarshal(msg[1], &id) != nil || !b.strict(msg[2], &f) {
			b.t.Errorf("buzz: a subscription needs an id and one filter: %.300s", raw)
			return
		}
		if s.pubkey == "" {
			s.write("CLOSED", id, "auth-required: sign in first")
			return
		}
		for _, channel := range f.Channels {
			if ch := b.channels[channel]; ch == nil || !ch.members[s.pubkey] {
				s.write("CLOSED", id, "restricted: not a member of this channel")
				return
			}
		}
		stored := b.find(f, s.pubkey)
		slices.Reverse(stored)
		for _, ev := range stored {
			s.write("EVENT", id, ev)
		}
		s.write("EOSE", id)
		s.subs[id] = f
	case "CLOSE":
		var id string
		_ = json.Unmarshal(msg[1], &id)
		delete(s.subs, id)
	default:
		b.t.Errorf("buzz: no such message: %.300s", raw)
	}
}
