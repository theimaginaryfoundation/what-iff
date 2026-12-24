package connectorrig

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// Discord is a Discord on loopback: the REST API, the Gateway and the CDN, over TLS as the real
// ones are. It enforces what Discord enforces (tokens, privileged intents, membership, message
// length, enforced nonces) and fails the scenario on a request with a field or route Discord does
// not document. Payloads follow https://docs.discord.com/developers (Gateway events, the message
// object, "Create Message").
type Discord struct {
	t   testing.TB
	srv *httptest.Server

	mu       sync.Mutex
	serial   int
	bots     []*DiscordBot
	users    map[string]*discordUser
	guild    string
	channels map[string]*discordChannel
	files    map[string][]byte
	faults   []Fault
	limited  time.Time // no message is taken until then
	posts    int
	fresh    map[string]string // nonce -> message id
}

type discordUser struct {
	id, name string
	bot      bool
}

type discordChannel struct {
	id, name, parent string
	dmWith           string // the person, in a DM with a bot
	members          map[string]bool
	messages         []*DiscordMessage
}

// DiscordBot is an application's bot user.
type DiscordBot struct {
	Name, ID, AppID, Token string
	// MessageContent: the privileged intent is switched on in the developer portal.
	MessageContent bool

	revoked  bool
	sessions []*discordSession
}

// DiscordMessage is a message in a channel.
type DiscordMessage struct {
	ID, Channel, Author, Text, ReplyTo string
	// Everyone: it pings the whole channel. Roles are the roles it pings.
	Everyone bool
	Roles    []string

	mentions []string
	files    []discordFile
	sent     time.Time
	edited   *time.Time
}

// Pings are the users the message notifies.
func (m DiscordMessage) Pings() []string { return m.mentions }

type discordFile struct {
	id, name, mime string
	size           int
}

// discordSession is one Gateway session: it outlives its connection, so a bot that resumes gets the
// events it missed.
type discordSession struct {
	id      string
	bot     *DiscordBot
	intents int
	events  []map[string]any // by sequence number, from 1
	conn    *discordConn     // nil while nothing is connected
	ended   bool
}

// discordConn is one Gateway connection.
type discordConn struct {
	ws      *websocket.Conn
	writeMu sync.Mutex
	// quiet: the network dropped the connection without closing it. Nothing arrives either way.
	quiet bool
}

// Gateway intents (https://docs.discord.com/developers/events/gateway#gateway-intents).
const (
	intentGuilds         = 1 << 0
	intentGuildMessages  = 1 << 9
	intentDirectMessages = 1 << 12
	intentMessageContent = 1 << 15
)

// DiscordGuild is the server's name.
const DiscordGuild = "Rig"

// NewDiscord starts a Discord with one server.
func NewDiscord(t testing.TB) *Discord {
	d := &Discord{t: t, users: map[string]*discordUser{}, channels: map[string]*discordChannel{}, files: map[string][]byte{}, fresh: map[string]string{}}
	d.guild = d.snowflake()
	d.srv = httptest.NewTLSServer(http.HandlerFunc(d.serve))
	t.Cleanup(func() {
		d.srv.CloseClientConnections()
		d.srv.Close()
	})
	return d
}

// GuildID is the server's id.
func (d *Discord) GuildID() string { return d.guild }

// Transport sends requests for Discord's hosts to the fake.
func (d *Discord) Transport() http.RoundTripper { return discordTransport{d} }

// Dialer opens Gateway connections to the fake.
func (d *Discord) Dialer() *websocket.Dialer {
	return &websocket.Dialer{TLSClientConfig: d.srv.Client().Transport.(*http.Transport).TLSClientConfig, HandshakeTimeout: 15 * time.Second}
}

type discordTransport struct{ d *Discord }

func (tr discordTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != "discord.com" && r.URL.Host != "cdn.discordapp.com" {
		return nil, fmt.Errorf("the rig has no host %s", r.URL.Host)
	}
	to := r.Clone(r.Context())
	to.Host = r.URL.Host
	to.URL.Host = strings.TrimPrefix(tr.d.srv.URL, "https://")
	return tr.d.srv.Client().Transport.RoundTrip(to)
}

// snowflake is a Discord id: its top bits are the time in milliseconds since 2015.
func (d *Discord) snowflake() string {
	d.serial++
	return strconv.FormatInt((time.Now().UnixMilli()-1420070400000)<<22|int64(d.serial), 10)
}

// AddBot creates an application with a bot. messageContent is its privileged Message Content intent.
func (d *Discord) AddBot(name string, messageContent bool) *DiscordBot {
	d.mu.Lock()
	defer d.mu.Unlock()
	b := &DiscordBot{Name: name, ID: d.snowflake(), AppID: d.snowflake(), MessageContent: messageContent}
	b.Token = "rig-token-" + b.ID
	d.bots = append(d.bots, b)
	d.users[b.ID] = &discordUser{id: b.ID, name: name, bot: true}
	return b
}

// AddPerson adds a person.
func (d *Discord) AddPerson(name string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	u := &discordUser{id: d.snowflake(), name: name}
	d.users[u.id] = u
	return u.id
}

// AddChannel creates a text channel of the server that members (people and bots) can see.
func (d *Discord) AddChannel(name string, members ...string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.addChannel(&discordChannel{name: name}, members)
}

// Join lets a person or bot see a channel.
func (d *Discord) Join(channel, member string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.channels[channel].members[member] = true
}

// OpenDM is the private channel of a person and a bot.
func (d *Discord) OpenDM(person string, bot *DiscordBot) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.addChannel(&discordChannel{dmWith: person}, []string{person, bot.ID})
}

func (d *Discord) addChannel(ch *discordChannel, members []string) string {
	ch.id, ch.members = d.snowflake(), map[string]bool{}
	for _, m := range members {
		ch.members[m] = true
	}
	d.channels[ch.id] = ch
	return ch.id
}

// DiscordPost is something said in a channel. A <@id> in Text mentions that user.
type DiscordPost struct {
	User, Text string
	// ReplyTo is the message it replies to, with the reply's own ping switched off.
	ReplyTo string
	Files   map[string][]byte
}

// Say posts to a channel and returns the message's id.
func (d *Discord) Say(channel string, p DiscordPost) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	m := &DiscordMessage{Author: p.User, Text: p.Text, ReplyTo: p.ReplyTo}
	for name, data := range p.Files {
		id := d.snowflake()
		d.files[id] = data
		m.files = append(m.files, discordFile{id: id, name: name, mime: http.DetectContentType(data), size: len(data)})
	}
	d.publish(channel, m, mentioned(p.Text))
	return m.ID
}

// Edit changes a message's text.
func (d *Discord) Edit(channel, id, text string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	m := d.message(channel, id)
	now := time.Now().UTC()
	m.Text, m.edited, m.mentions = text, &now, mentioned(text)
	d.announce("MESSAGE_UPDATE", m)
}

// Delete removes a message.
func (d *Discord) Delete(channel, id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	ch := d.channels[channel]
	ch.messages = slices.DeleteFunc(ch.messages, func(m *DiscordMessage) bool { return m.ID == id })
	for _, b := range d.bots {
		if ch.members[b.ID] {
			gone := map[string]any{"id": id, "channel_id": channel}
			if ch.dmWith == "" {
				gone["guild_id"] = d.guild
			}
			d.dispatch(b, ch, "MESSAGE_DELETE", gone)
		}
	}
}

// Redeliver sends a message's event once more, as the Gateway may after a resume.
func (d *Discord) Redeliver(channel, id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.announce("MESSAGE_CREATE", d.message(channel, id))
}

// Posts are a bot's messages in a channel, oldest first.
func (d *Discord) Posts(b *DiscordBot, channel string) []DiscordMessage {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []DiscordMessage
	for _, m := range d.channels[channel].messages {
		if m.Author == b.ID {
			out = append(out, *m)
		}
	}
	return out
}

// PostCalls is how often a bot tried to create a message.
func (d *Discord) PostCalls() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.posts
}

// Fail makes the next message creations go wrong, one fault each.
func (d *Discord) Fail(faults ...Fault) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.faults = append(d.faults, faults...)
}

// Revoke resets a bot's token. A connection already open stays.
func (d *Discord) Revoke(b *DiscordBot) {
	d.mu.Lock()
	defer d.mu.Unlock()
	b.revoked = true
}

// Connections is how many working Gateway connections a bot holds.
func (d *Discord) Connections(b *DiscordBot) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := 0
	for _, s := range b.sessions {
		if s.conn != nil && !s.conn.quiet {
			n++
		}
	}
	return n
}

// AskToReconnect sends a bot's connections the Reconnect opcode, as Discord does when it moves them.
func (d *Discord) AskToReconnect(b *DiscordBot) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, s := range b.sessions {
		if s.conn != nil {
			s.conn.write(map[string]any{"op": 7, "d": nil})
			s.conn = nil
		}
	}
}

// GoQuiet leaves a bot's connections open and silent, as a dropped network path does.
func (d *Discord) GoQuiet(b *DiscordBot) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, s := range b.sessions {
		if s.conn != nil {
			s.conn.quiet = true
		}
	}
}

// mentioned are the users a text names (<@id>).
func mentioned(text string) []string {
	users, _ := named(text)
	return users
}

// named are the users and the roles (<@&id>) a text names.
func named(text string) (users, roles []string) {
	for _, part := range strings.Split(text, "<@")[1:] {
		id, _, ok := strings.Cut(part, ">")
		if role, isRole := strings.CutPrefix(id, "&"); ok && isRole {
			roles = append(roles, role)
		} else if ok {
			users = append(users, strings.TrimPrefix(id, "!"))
		}
	}
	return users, roles
}

func (d *Discord) message(channel, id string) *DiscordMessage {
	ch := d.channels[channel]
	if ch == nil {
		return nil
	}
	for _, m := range ch.messages {
		if m.ID == id {
			return m
		}
	}
	return nil
}

// publish stores a message and tells the bots of its channel. d.mu is held.
func (d *Discord) publish(channel string, m *DiscordMessage, mentions []string) {
	ch := d.channels[channel]
	m.ID, m.Channel, m.sent, m.mentions = d.snowflake(), channel, time.Now().UTC(), mentions
	ch.messages = append(ch.messages, m)
	d.announce("MESSAGE_CREATE", m)
}

func (d *Discord) announce(event string, m *DiscordMessage) {
	ch := d.channels[m.Channel]
	for _, b := range d.bots {
		if ch.members[b.ID] {
			msg := d.messageJSON(m, true)
			if ch.dmWith == "" {
				msg["guild_id"] = d.guild
				msg["member"] = map[string]any{"roles": []any{}, "joined_at": "2024-01-01T00:00:00Z", "deaf": false, "mute": false}
			}
			d.dispatch(b, ch, event, msg)
		}
	}
}

// dispatch queues an event on every session of a bot whose intents cover it, and sends it on the
// open ones.
func (d *Discord) dispatch(b *DiscordBot, ch *discordChannel, event string, data map[string]any) {
	need := intentGuildMessages
	if ch.dmWith != "" {
		need = intentDirectMessages
	}
	for _, s := range b.sessions {
		if s.ended || s.intents&need == 0 {
			continue
		}
		payload := data
		if s.intents&intentMessageContent == 0 && !d.contentFree(b, ch, data) {
			// Without the privileged intent these fields arrive empty.
			payload = map[string]any{}
			for k, v := range data {
				payload[k] = v
			}
			payload["content"], payload["attachments"], payload["embeds"] = "", []any{}, []any{}
		}
		s.emit(event, payload)
	}
}

// contentFree: the bot gets the content without the privileged intent (a DM, its own message, or
// one that mentions it).
func (d *Discord) contentFree(b *DiscordBot, ch *discordChannel, data map[string]any) bool {
	id, _ := data["id"].(string)
	m := d.message(ch.id, id)
	return ch.dmWith != "" || m == nil || m.Author == b.ID || slices.Contains(m.mentions, b.ID)
}

func (s *discordSession) emit(event string, data map[string]any) {
	e := map[string]any{"op": 0, "t": event, "s": len(s.events) + 1, "d": data}
	s.events = append(s.events, e)
	if s.conn != nil && !s.conn.quiet {
		s.conn.write(e)
	}
}

func (c *discordConn) write(v any) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = c.ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_ = c.ws.WriteJSON(v)
}

func (d *Discord) userJSON(id string) map[string]any {
	u := d.users[id]
	if u == nil {
		u = &discordUser{id: id, name: "deleted-user"}
	}
	out := map[string]any{"id": u.id, "username": strings.ToLower(u.name), "global_name": u.name, "discriminator": "0", "avatar": nil}
	if u.bot {
		out["bot"], out["global_name"] = true, nil
	}
	return out
}

func (d *Discord) messageJSON(m *DiscordMessage, withReference bool) map[string]any {
	mentions, attachments := []any{}, []any{}
	for _, id := range m.mentions {
		if d.users[id] != nil {
			mentions = append(mentions, d.userJSON(id))
		}
	}
	for _, f := range m.files {
		at := "attachments/" + m.Channel + "/" + f.id + "/" + f.name
		attachments = append(attachments, map[string]any{"id": f.id, "filename": f.name, "content_type": f.mime, "size": f.size,
			"url": "https://cdn.discordapp.com/" + at + "?ex=1&is=2&hm=3", "proxy_url": "https://media.discordapp.net/" + at})
	}
	out := map[string]any{"id": m.ID, "channel_id": m.Channel, "author": d.userJSON(m.Author), "content": m.Text,
		"timestamp": m.sent.Format(time.RFC3339Nano), "edited_timestamp": nil, "tts": false, "mention_everyone": m.Everyone,
		"mentions": mentions, "mention_roles": append([]string{}, m.Roles...), "attachments": attachments, "embeds": []any{}, "pinned": false, "type": 0, "flags": 0}
	if m.edited != nil {
		out["edited_timestamp"] = m.edited.Format(time.RFC3339Nano)
	}
	if m.ReplyTo != "" && withReference {
		out["type"] = 19
		out["message_reference"] = map[string]any{"message_id": m.ReplyTo, "channel_id": m.Channel}
		if to := d.message(m.Channel, m.ReplyTo); to != nil {
			out["referenced_message"] = d.messageJSON(to, false)
		} else {
			out["referenced_message"] = nil
		}
	}
	return out
}

func (d *Discord) serve(w http.ResponseWriter, r *http.Request) {
	if r.Host == "cdn.discordapp.com" {
		d.mu.Lock()
		data, ok := d.files[strings.Split(strings.Trim(r.URL.Path, "/"), "/")[2]]
		d.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
		return
	}
	if strings.TrimSuffix(r.URL.Path, "/") == "/gateway-socket" {
		d.serveGateway(w, r)
		return
	}
	path, ok := strings.CutPrefix(r.URL.Path, "/api/v9/")
	if !ok {
		d.t.Errorf("discord: request for %s, which Discord does not serve", r.URL.Path)
		http.NotFound(w, r)
		return
	}
	d.serveAPI(w, r, path)
}

func answerDiscord(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if body != nil {
		_ = json.NewEncoder(w).Encode(body)
	}
}

func refuseDiscord(w http.ResponseWriter, status, code int, message string) {
	answerDiscord(w, status, map[string]any{"code": code, "message": message})
}

func (d *Discord) serveAPI(w http.ResponseWriter, r *http.Request, path string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var bot *DiscordBot
	for _, b := range d.bots {
		if r.Header.Get("Authorization") == "Bot "+b.Token && !b.revoked {
			bot = b
		}
	}
	if bot == nil && path != "gateway" {
		refuseDiscord(w, http.StatusUnauthorized, 0, "401: Unauthorized")
		return
	}
	route := strings.Split(path, "/")
	switch {
	case r.Method == http.MethodGet && path == "gateway":
		answerDiscord(w, http.StatusOK, map[string]any{"url": "wss" + strings.TrimPrefix(d.srv.URL, "https") + "/gateway-socket"})
	case r.Method == http.MethodGet && path == "users/@me":
		answerDiscord(w, http.StatusOK, d.userJSON(bot.ID))
	case r.Method == http.MethodGet && (path == "applications/@me" || path == "oauth2/applications/@me"):
		flags := 0
		if bot.MessageContent {
			flags = 1 << 19
		}
		answerDiscord(w, http.StatusOK, map[string]any{"id": bot.AppID, "name": bot.Name, "flags": flags})
	case r.Method == http.MethodGet && path == "users/@me/guilds":
		answerDiscord(w, http.StatusOK, []any{map[string]any{"id": d.guild, "name": DiscordGuild}})
	case r.Method == http.MethodGet && path == "guilds/"+d.guild+"/channels":
		answerDiscord(w, http.StatusOK, d.guildChannels())
	case r.Method == http.MethodPost && len(route) == 3 && route[0] == "channels" && route[2] == "typing":
		if d.mayUse(w, bot, route[1]) {
			answerDiscord(w, http.StatusNoContent, nil)
		}
	case r.Method == http.MethodPost && len(route) == 3 && route[0] == "channels" && route[2] == "messages":
		if d.mayUse(w, bot, route[1]) {
			d.createMessage(w, r, bot, route[1])
		}
	default:
		d.t.Errorf("discord: %s %s, which the rig does not know", r.Method, r.URL.Path)
		refuseDiscord(w, http.StatusNotFound, 0, "404: Not Found")
	}
}

func (d *Discord) mayUse(w http.ResponseWriter, bot *DiscordBot, channel string) bool {
	switch ch := d.channels[channel]; {
	case ch == nil:
		refuseDiscord(w, http.StatusNotFound, 10003, "Unknown Channel")
	case !ch.members[bot.ID]:
		refuseDiscord(w, http.StatusForbidden, 50001, "Missing Access")
	default:
		return true
	}
	return false
}

// createMessage is POST /channels/{id}/messages. Its body has only documented fields.
func (d *Discord) createMessage(w http.ResponseWriter, r *http.Request, bot *DiscordBot, channel string) {
	d.posts++
	fault := NoFault
	if time.Now().Before(d.limited) {
		fault = RateLimited
	} else if len(d.faults) > 0 {
		fault, d.faults = d.faults[0], d.faults[1:]
		if fault == RateLimited {
			d.limited = time.Now().Add(rateLimit)
		}
	}
	switch fault {
	case ServerError:
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	case RateLimited:
		w.Header().Set("Retry-After", strconv.Itoa(int(rateLimit.Seconds())))
		answerDiscord(w, http.StatusTooManyRequests, map[string]any{"message": "You are being rate limited.", "retry_after": rateLimit.Seconds(), "global": false})
		return
	}

	var files []discordFile
	var raw io.Reader = r.Body
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			refuseDiscord(w, http.StatusBadRequest, 50035, "Invalid Form Body")
			return
		}
		raw = strings.NewReader(r.FormValue("payload_json"))
		for _, headers := range r.MultipartForm.File {
			for _, h := range headers {
				files = append(files, discordFile{id: d.snowflake(), name: h.Filename, mime: h.Header.Get("Content-Type"), size: int(h.Size)})
			}
		}
	}
	var body struct {
		Content         string          `json:"content"`
		Nonce           string          `json:"nonce"`
		EnforceNonce    bool            `json:"enforce_nonce"`
		TTS             bool            `json:"tts"`
		Embeds          []any           `json:"embeds"`
		Components      []any           `json:"components"`
		StickerIDs      []string        `json:"sticker_ids"`
		Flags           int             `json:"flags"`
		AllowedMentions json.RawMessage `json:"allowed_mentions"`
		Reference       *struct {
			MessageID       string `json:"message_id"`
			ChannelID       string `json:"channel_id"`
			GuildID         string `json:"guild_id"`
			Type            int    `json:"type"`
			FailIfNotExists *bool  `json:"fail_if_not_exists"`
		} `json:"message_reference"`
	}
	dec := json.NewDecoder(raw)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		d.t.Errorf("discord: a message with a field Discord does not document: %v", err)
		refuseDiscord(w, http.StatusBadRequest, 50035, "Invalid Form Body")
		return
	}
	var allowed struct {
		Parse       []string `json:"parse"`
		Users       []string `json:"users"`
		Roles       []string `json:"roles"`
		RepliedUser bool     `json:"replied_user"`
	}
	_ = json.Unmarshal(body.AllowedMentions, &allowed)
	switch {
	case len([]rune(body.Content)) > 2000:
		d.t.Errorf("discord: a message of %d characters; Discord takes 2000", len([]rune(body.Content)))
		refuseDiscord(w, http.StatusBadRequest, 50035, "Invalid Form Body")
		return
	case len(body.Nonce) > 25:
		refuseDiscord(w, http.StatusBadRequest, 50035, "Invalid Form Body")
		return
	case slices.Contains(allowed.Parse, "users") && len(allowed.Users) > 0 || slices.Contains(allowed.Parse, "roles") && len(allowed.Roles) > 0:
		refuseDiscord(w, http.StatusBadRequest, 50035, "Invalid Form Body") // all of them, or these: not both
		return
	case strings.TrimSpace(body.Content) == "" && len(files) == 0:
		refuseDiscord(w, http.StatusBadRequest, 50006, "Cannot send an empty message")
		return
	}
	if old := d.fresh[bot.ID+body.Nonce]; body.EnforceNonce && body.Nonce != "" && old != "" {
		answerDiscord(w, http.StatusOK, d.messageJSON(d.message(channel, old), true))
		return
	}
	m := &DiscordMessage{Author: bot.ID, Text: body.Content, files: files}
	// Only what allowed_mentions lets through is a mention; without it, everything is.
	lets := func(all string, listed []string, id string) bool {
		return body.AllowedMentions == nil || slices.Contains(allowed.Parse, all) || slices.Contains(listed, id)
	}
	users, roles := named(body.Content)
	mentions := slices.DeleteFunc(users, func(id string) bool { return !lets("users", allowed.Users, id) })
	m.Roles = slices.DeleteFunc(roles, func(id string) bool { return !lets("roles", allowed.Roles, id) })
	m.Everyone = (strings.Contains(body.Content, "@everyone") || strings.Contains(body.Content, "@here")) && lets("everyone", nil, "")
	if body.Reference != nil {
		to := d.message(channel, body.Reference.MessageID)
		if to == nil && (body.Reference.FailIfNotExists == nil || *body.Reference.FailIfNotExists) {
			refuseDiscord(w, http.StatusBadRequest, 50035, "Unknown message")
			return
		}
		m.ReplyTo = body.Reference.MessageID
		if to != nil && (allowed.RepliedUser || body.AllowedMentions == nil) {
			mentions = append(mentions, to.Author)
		}
	}
	d.publish(channel, m, mentions)
	if body.Nonce != "" {
		d.fresh[bot.ID+body.Nonce] = m.ID
	}
	if fault == AnswerLost {
		// Drops the connection without an answer. The deferred unlock still runs.
		panic(http.ErrAbortHandler)
	}
	answerDiscord(w, http.StatusOK, d.messageJSON(m, true))
}

func (d *Discord) guildChannels() []any {
	out := []any{}
	for _, ch := range d.channels {
		if ch.dmWith == "" {
			out = append(out, map[string]any{"id": ch.id, "guild_id": d.guild, "name": ch.name, "type": 0, "position": 0, "permission_overwrites": []any{}})
		}
	}
	return out
}

// heartbeatEvery is short, so a silent connection is noticed soon.
const heartbeatEvery = 100 * time.Millisecond

func (d *Discord) serveGateway(w http.ResponseWriter, r *http.Request) {
	ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	conn := &discordConn{ws: ws}
	conn.write(map[string]any{"op": 10, "d": map[string]any{"heartbeat_interval": heartbeatEvery.Milliseconds()}})

	var s *discordSession
	for {
		var in struct {
			Op int             `json:"op"`
			D  json.RawMessage `json:"d"`
		}
		if err := ws.ReadJSON(&in); err != nil {
			d.closed(s, conn, websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway))
			return
		}
		switch in.Op {
		case 1:
			d.mu.Lock()
			quiet := conn.quiet
			d.mu.Unlock()
			if !quiet {
				conn.write(map[string]any{"op": 11})
			}
		case 2:
			code := 0
			if s, code = d.identify(conn, in.D); code != 0 {
				_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, ""), time.Now().Add(time.Second))
				return
			}
		case 6:
			if s = d.resume(conn, in.D); s == nil {
				conn.write(map[string]any{"op": 9, "d": false})
			}
		default:
			d.t.Errorf("discord: gateway opcode %d, which the rig does not know", in.Op)
		}
	}
}

// identify starts a session, or says which code Discord closes the connection with.
func (d *Discord) identify(conn *discordConn, raw json.RawMessage) (*discordSession, int) {
	var id struct {
		Token   string `json:"token"`
		Intents int    `json:"intents"`
	}
	_ = json.Unmarshal(raw, &id)
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, b := range d.bots {
		if id.Token != "Bot "+b.Token || b.revoked {
			continue
		}
		if id.Intents&intentMessageContent != 0 && !b.MessageContent {
			return nil, 4014 // disallowed intents
		}
		s := &discordSession{id: "session-" + d.snowflake(), bot: b, intents: id.Intents, conn: conn}
		b.sessions = append(b.sessions, s)
		s.emit("READY", map[string]any{"v": 9, "user": d.userJSON(b.ID), "session_id": s.id, "resume_gateway_url": "wss://gateway-rig.discord.gg",
			"guilds": []any{map[string]any{"id": d.guild, "unavailable": true}}, "application": map[string]any{"id": b.AppID, "flags": 0}})
		if s.intents&intentGuilds != 0 {
			s.emit("GUILD_CREATE", map[string]any{"id": d.guild, "name": DiscordGuild, "channels": d.guildChannels(), "threads": []any{},
				"members": []any{map[string]any{"user": d.userJSON(b.ID), "nick": nil, "roles": []any{}, "joined_at": "2024-01-01T00:00:00Z"}},
				"roles":   []any{}, "emojis": []any{}, "voice_states": []any{}, "presences": []any{}, "large": false, "member_count": 2})
		}
		return s, 0
	}
	return nil, 4004 // authentication failed
}

// resume takes a session up again and replays what it missed; nil when it cannot.
func (d *Discord) resume(conn *discordConn, raw json.RawMessage) *discordSession {
	var in struct {
		Token     string `json:"token"`
		SessionID string `json:"session_id"`
		Seq       int    `json:"seq"`
	}
	_ = json.Unmarshal(raw, &in)
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, b := range d.bots {
		for _, s := range b.sessions {
			if s.id != in.SessionID || s.ended || in.Token != "Bot "+b.Token || b.revoked || in.Seq > len(s.events) {
				continue
			}
			s.conn = conn
			for _, e := range s.events[in.Seq:] {
				conn.write(e)
			}
			s.emit("RESUMED", map[string]any{})
			return s
		}
	}
	return nil
}

// closed ends a connection. A normal close ends its session too; after any other it can be resumed.
func (d *Discord) closed(s *discordSession, conn *discordConn, normal bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if s == nil {
		return
	}
	if s.conn == conn {
		s.conn = nil
		s.ended = normal
	}
}
