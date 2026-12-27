package discordrelay

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"

	"github.com/bwmarrin/discordgo"
	"github.com/theimaginaryfoundation/what-iff/internal/relaykit"
)

// Application flags that mean the Message Content intent is enabled (the
// unverified, under-100-servers form is the LIMITED one).
const (
	appFlagGatewayMessageContent        = 1 << 18
	appFlagGatewayMessageContentLimited = 1 << 19
)

// BotPermissions is what the invite link asks for: View Channel, Send Messages,
// Send Messages in Threads, Embed Links, Attach Files, Read Message History and
// Add Reactions.
const BotPermissions = discordgo.PermissionViewChannel |
	discordgo.PermissionSendMessages |
	discordgo.PermissionSendMessagesInThreads |
	discordgo.PermissionEmbedLinks |
	discordgo.PermissionAttachFiles |
	discordgo.PermissionReadMessageHistory |
	discordgo.PermissionAddReactions

// ErrInvalidToken is returned when Discord rejects a bot token.
var ErrInvalidToken = errors.New("discord rejected the bot token")

// ErrDisallowedIntents is returned when the Gateway refuses an intent the bot asked for:
// the owner switched the privileged Message Content intent off after the bot was added.
var ErrDisallowedIntents = errors.New("discord refused the bot's gateway intents")

// What the owner is shown on a bot Discord refused (its last_error).
const (
	InvalidTokenReason      = "Discord rejected the bot token. Paste a new one."
	DisallowedIntentsReason = "Discord refused the Message Content intent. Turn it back on in the Developer Portal (Bot, Privileged Gateway Intents), then check again."
)

// BotIdentity is what a valid token says about its bot.
type BotIdentity struct {
	ApplicationID  string
	BotUserID      string
	Username       string
	MessageContent bool
}

// Guild is a server the bot is in.
type Guild struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Channel is a channel the bot could be bound to.
type Channel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// File is an attachment to upload with a post.
type File struct {
	Name        string
	ContentType string
	Reader      io.Reader
}

// Discord is the REST surface the relay uses, one bot token at a time. The real
// implementation is REST; tests use a fake.
type Discord interface {
	Identify(ctx context.Context, token string) (BotIdentity, error)
	Guilds(ctx context.Context, token string) ([]Guild, error)
	Channels(ctx context.Context, token, guildID string) ([]Channel, error)
	// Post sends parts in order, the first as a reply to replyTo when set, with
	// files attached to the last part. It returns the posted message ids (as many
	// as succeeded, even on error). Nobody is notified but the replied-to author and
	// the user ids in mentions that a part mentions (<@id>). nonces holds one per part
	// (postNonce): sending a part again with its nonce returns the message Discord already has.
	Post(ctx context.Context, token, channelID, replyTo string, parts, nonces []string, files []File, mentions []string) ([]string, error)
	Typing(ctx context.Context, token, channelID string) error
	// SetProfile changes the bot's username and/or avatar (a data URI); empty
	// values are left alone.
	SetProfile(ctx context.Context, token, username, avatarDataURI string) error
}

// InviteURL is the link that adds a bot to a server, with BotPermissions.
func InviteURL(applicationID string) string {
	return fmt.Sprintf("https://discord.com/oauth2/authorize?client_id=%s&scope=bot&permissions=%d", applicationID, BotPermissions)
}

// REST is the discordgo-backed Discord. Sessions are cached per token so each
// bot keeps its own rate-limit buckets.
type REST struct {
	// Client, when set, carries the requests in place of discordgo's own (tests, whose Discord is
	// on loopback). Set it before the first call.
	Client *http.Client

	mu       sync.Mutex
	sessions map[string]*discordgo.Session
}

// NewREST returns a REST client.
func NewREST() *REST { return &REST{sessions: map[string]*discordgo.Session{}} }

func (r *REST) session(token string) (*discordgo.Session, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s, ok := r.sessions[token]; ok {
		return s, nil
	}
	s, err := discordgo.New("Bot " + token)
	if err != nil {
		return nil, err
	}
	s.ShouldRetryOnRateLimit = true
	s.MaxRestRetries = 2
	if r.Client != nil {
		s.Client = r.Client
	}
	r.sessions[token] = s
	return s, nil
}

// errNotSent marks a request given up on before it left.
var errNotSent = errors.New("not sent")

// lockBucket takes a rate-limit bucket of discordgo's once a request may go out, as its own
// LockBucket does, but stops waiting (errNotSent) when ctx ends.
func lockBucket(ctx context.Context, s *discordgo.Session, id string) (*discordgo.Bucket, error) {
	bucket := s.Ratelimiter.GetBucket(id)
	for {
		bucket.Lock()
		if err := ctx.Err(); err != nil {
			bucket.Unlock()
			return nil, fmt.Errorf("%w: %w", errNotSent, err)
		}
		wait := s.Ratelimiter.GetWaitTime(bucket, 1)
		if wait <= 0 {
			bucket.Remaining--
			return bucket, nil
		}
		bucket.Unlock()
		relaykit.SleepCtx(ctx, wait)
	}
}

// Forget drops the cached session for a token (after it was replaced or revoked).
func (r *REST) Forget(token string) {
	r.mu.Lock()
	delete(r.sessions, token)
	r.mu.Unlock()
}

func (r *REST) Identify(ctx context.Context, token string) (BotIdentity, error) {
	s, err := r.session(token)
	if err != nil {
		return BotIdentity{}, err
	}
	u, err := s.User("@me", discordgo.WithContext(ctx))
	if err != nil {
		r.Forget(token)
		return BotIdentity{}, classify(err)
	}
	if !u.Bot {
		return BotIdentity{}, ErrInvalidToken
	}
	app, err := s.Application("@me")
	if err != nil {
		return BotIdentity{}, classify(err)
	}
	return BotIdentity{
		ApplicationID:  app.ID,
		BotUserID:      u.ID,
		Username:       u.Username,
		MessageContent: app.Flags&(appFlagGatewayMessageContent|appFlagGatewayMessageContentLimited) != 0,
	}, nil
}

func (r *REST) Guilds(ctx context.Context, token string) ([]Guild, error) {
	s, err := r.session(token)
	if err != nil {
		return nil, err
	}
	gs, err := s.UserGuilds(200, "", "", false, discordgo.WithContext(ctx))
	if err != nil {
		return nil, classify(err)
	}
	out := make([]Guild, 0, len(gs))
	for _, g := range gs {
		out = append(out, Guild{ID: g.ID, Name: g.Name})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (r *REST) Channels(ctx context.Context, token, guildID string) ([]Channel, error) {
	s, err := r.session(token)
	if err != nil {
		return nil, err
	}
	cs, err := s.GuildChannels(guildID, discordgo.WithContext(ctx))
	if err != nil {
		return nil, classify(err)
	}
	var out []Channel
	for _, c := range cs {
		// Text and announcement channels; threads in them follow their parent.
		if c.Type == discordgo.ChannelTypeGuildText || c.Type == discordgo.ChannelTypeGuildNews {
			out = append(out, Channel{ID: c.ID, Name: c.Name})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// nonceLength keeps a nonce within Discord's 25 characters.
const nonceLength = 24

// postNonce names one message the relay sends, from what makes it that message (the reply,
// where it goes, which part it is). It is the same on every attempt and in every process.
func postNonce(of ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(of, "\x00")))
	return hex.EncodeToString(sum[:])[:nonceLength]
}

// messageSend is discordgo's message with the nonce fields it lacks. With EnforceNonce,
// Discord answers a nonce the bot used in the past few minutes with the message it already
// created. An answer can be lost after Discord took the message (a timeout, a 502), and both
// discordgo and the relay then send again; without this the channel shows the reply twice.
type messageSend struct {
	*discordgo.MessageSend
	Nonce        string `json:"nonce,omitempty"`
	EnforceNonce bool   `json:"enforce_nonce,omitempty"`
}

// notTaken reports whether a failed post certainly left no message: Discord said no (a 4xx), or the
// request never left. After anything else (a timeout, a 5xx) the message may be there.
func notTaken(err error) bool {
	var rest *discordgo.RESTError
	if errors.As(err, &rest) && rest.Response != nil {
		return rest.Response.StatusCode < http.StatusInternalServerError
	}
	return errors.Is(err, ErrInvalidToken) || errors.Is(err, ErrNoAccess) || errors.Is(err, errNotSent) || relaykit.NeverSent(err)
}

// sendMessage is discordgo's ChannelMessageSendComplex for a messageSend. It waits out rate limits
// itself, since discordgo would sleep through the end of ctx and leave no time to record that the
// message was not sent. discordgo's own retry of a 502 is off: it would hide that an earlier try may
// have been taken, and post retries anyway.
func sendMessage(ctx context.Context, s *discordgo.Session, channelID string, msg messageSend) (*discordgo.Message, error) {
	endpoint := discordgo.EndpointChannelMessages(channelID)
	var (
		contentType = "application/json"
		body        []byte
		err         error
	)
	if len(msg.Files) > 0 {
		contentType, body, err = discordgo.MultipartBodyWithJSON(msg, msg.Files)
	} else {
		body, err = json.Marshal(msg)
	}
	if err != nil {
		return nil, err
	}
	for {
		bucket, err := lockBucket(ctx, s, endpoint)
		if err != nil {
			return nil, err
		}
		answer, err := s.RequestWithLockedBucket(http.MethodPost, endpoint, contentType, body, bucket, 0,
			discordgo.WithContext(ctx), discordgo.WithRestRetries(0), discordgo.WithRetryOnRatelimit(false))
		var limited *discordgo.RateLimitError
		if errors.As(err, &limited) {
			relaykit.SleepCtx(ctx, limited.RetryAfter)
			continue // refused, so sending it again cannot repeat it; lockBucket sees whether ctx ended
		}
		if err != nil {
			return nil, err
		}
		var m discordgo.Message
		if err := json.Unmarshal(answer, &m); err != nil {
			return nil, fmt.Errorf("read discord's answer: %w", err)
		}
		return &m, nil
	}
}

func (r *REST) Post(ctx context.Context, token, channelID, replyTo string, parts, nonces []string, files []File, mentions []string) ([]string, error) {
	if len(nonces) != len(parts) {
		return nil, fmt.Errorf("discord post: %d nonces for %d parts", len(nonces), len(parts))
	}
	s, err := r.session(token)
	if err != nil {
		return nil, err
	}
	var ids []string
	for i, part := range parts {
		msg := &discordgo.MessageSend{
			Content:         part,
			AllowedMentions: allowedMentions(part, mentions),
		}
		if i == 0 && replyTo != "" {
			msg.Reference = &discordgo.MessageReference{MessageID: replyTo, ChannelID: channelID, FailIfNotExists: boolPtr(false)}
		}
		if i == len(parts)-1 {
			for _, f := range files {
				msg.Files = append(msg.Files, &discordgo.File{Name: f.Name, ContentType: f.ContentType, Reader: f.Reader})
			}
		}
		m, err := sendMessage(ctx, s, channelID, messageSend{MessageSend: msg, Nonce: nonces[i], EnforceNonce: true})
		if err != nil {
			return ids, classify(err)
		}
		ids = append(ids, m.ID)
	}
	return ids, nil
}

// allowedMentions is who a message may notify: the author it replies to, and those of mentions
// it contains. Anything else in the model's text (@everyone, a role, another id) pings nobody.
func allowedMentions(part string, mentions []string) *discordgo.MessageAllowedMentions {
	allowed := &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}, RepliedUser: true}
	for _, id := range mentions {
		if strings.Contains(part, "<@"+id+">") {
			allowed.Users = append(allowed.Users, id)
		}
	}
	return allowed
}

func (r *REST) Typing(ctx context.Context, token, channelID string) error {
	s, err := r.session(token)
	if err != nil {
		return err
	}
	// Never waited for: a turn's watcher sends it, and the next one is due in seconds.
	return classify(s.ChannelTyping(channelID, discordgo.WithContext(ctx), discordgo.WithRetryOnRatelimit(false)))
}

func (r *REST) SetProfile(ctx context.Context, token, username, avatarDataURI string) error {
	s, err := r.session(token)
	if err != nil {
		return err
	}
	_, err = s.UserUpdate(username, avatarDataURI, "", discordgo.WithContext(ctx))
	return classify(err)
}

// ErrNoAccess is returned when the bot cannot see or post in a channel (it was
// removed from the server, or lacks permission).
var ErrNoAccess = errors.New("the bot cannot access that channel")

// classify turns Discord's auth failures into the relay's sentinel errors.
func classify(err error) error {
	if err == nil {
		return nil
	}
	var rest *discordgo.RESTError
	if errors.As(err, &rest) && rest.Response != nil {
		switch rest.Response.StatusCode {
		case http.StatusUnauthorized:
			return fmt.Errorf("%w: %v", ErrInvalidToken, err)
		case http.StatusForbidden, http.StatusNotFound:
			return fmt.Errorf("%w: %v", ErrNoAccess, err)
		}
	}
	return err
}

func boolPtr(b bool) *bool { return &b }
