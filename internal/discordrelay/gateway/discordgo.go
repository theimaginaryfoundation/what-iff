package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sync/atomic"

	"github.com/bwmarrin/discordgo"
	"github.com/gorilla/websocket"
	"github.com/theimaginaryfoundation/what-iff/internal/discordrelay"
	"github.com/theimaginaryfoundation/what-iff/internal/relaykit"
	"go.uber.org/zap"
)

// baseIntents are what every bot connection asks for: guild metadata (so thread
// parents resolve from the state cache), guild messages, and direct messages (for the
// owner's linked DMs). Without the privileged Message Content intent Discord still
// sends the content of messages that mention the bot, which is the main trigger, and of
// every DM.
const baseIntents = discordgo.IntentsGuilds | discordgo.IntentsGuildMessages | discordgo.IntentsDirectMessages

// DiscordgoDialer opens real Gateway connections with discordgo. setup adjusts each session before
// it connects (tests, whose Discord is on loopback).
func DiscordgoDialer(logger *zap.Logger, setup ...func(*discordgo.Session)) Dialer {
	return func(_ context.Context, bot Bot, on Handlers) (Conn, error) {
		session, err := discordgo.New("Bot " + bot.Token)
		if err != nil {
			return nil, fmt.Errorf("discord session: %w", err)
		}
		session.Identify.Intents = baseIntents
		if bot.MessageContent {
			session.Identify.Intents |= discordgo.IntentMessageContent
		}
		session.ShouldReconnectOnError = true
		session.StateEnabled = true
		for _, f := range setup {
			f(session)
		}
		// discordgo runs each event on a goroutine of its own.
		session.AddHandler(func(s *discordgo.Session, m *discordgo.MessageCreate) {
			defer relaykit.Recover(logger, "a Discord event")
			if m == nil || m.Message == nil || !Answerable(m.Message) {
				return
			}
			on.Message(ToInbound(s, m.Message))
		})
		// An edit. Discord also sends updates that only add a link preview: those carry no edit
		// time and are not edits.
		session.AddHandler(func(s *discordgo.Session, m *discordgo.MessageUpdate) {
			defer relaykit.Recover(logger, "a Discord event")
			if m == nil || m.Message == nil || m.EditedTimestamp == nil || on.Edited == nil {
				return
			}
			on.Edited(ToInbound(s, m.Message))
		})
		session.AddHandler(func(s *discordgo.Session, m *discordgo.MessageDelete) {
			defer relaykit.Recover(logger, "a Discord event")
			if m == nil || m.Message == nil || on.Deleted == nil {
				return
			}
			on.Deleted(ToDeleted(s, m.ChannelID, []string{m.ID}))
		})
		// A moderator's purge.
		session.AddHandler(func(s *discordgo.Session, m *discordgo.MessageDeleteBulk) {
			defer relaykit.Recover(logger, "a Discord event")
			if m == nil || len(m.Messages) == 0 || on.Deleted == nil {
				return
			}
			on.Deleted(ToDeleted(s, m.ChannelID, m.Messages))
		})
		// A renamed channel: discordgo's state cache already holds the new name for the next
		// message (BindingChannelName); this records it on the binding right away.
		session.AddHandler(func(_ *discordgo.Session, c *discordgo.ChannelUpdate) {
			defer relaykit.Recover(logger, "a Discord event")
			if c == nil || c.Channel == nil || on.ChannelRenamed == nil || c.IsThread() {
				return
			}
			if c.BeforeUpdate != nil && c.BeforeUpdate.Name == c.Name {
				return
			}
			on.ChannelRenamed(c.ID, c.Name)
		})
		// The bot was renamed (from the Discord tab, or in the developer portal): its old name must
		// stop starting turns now, not at the next reconnect.
		session.AddHandler(func(s *discordgo.Session, u *discordgo.UserUpdate) {
			defer relaykit.Recover(logger, "a Discord event")
			if u != nil {
				recordBotUser(s.State, u.User)
			}
		})
		// Every server's channels as they are now, sent when the connection opens: renames made
		// while it was closed (a deploy, an outage) are recorded here rather than waiting for the
		// next tag in that channel.
		session.AddHandler(func(_ *discordgo.Session, g *discordgo.GuildCreate) {
			defer relaykit.Recover(logger, "a Discord event")
			if g == nil || g.Guild == nil || on.ChannelsSeen == nil {
				return
			}
			if seen := GuildChannelNames(g.Guild); len(seen) > 0 {
				on.ChannelsSeen(seen)
			}
		})
		conn := newClosableSession(session)
		if err := session.Open(); err != nil {
			return nil, classifyClose(fmt.Errorf("discord gateway open: %w", err))
		}
		return conn, nil
	}
}

// closableSession is a session that stays closed. discordgo reconnects on its own after a dropped
// connection, and a Close does not stop it: a heartbeat due as the connection closes counts as a
// drop, and a reconnect waiting between two tries goes on. Either would bring back a bot that is
// paused or removed.
type closableSession struct {
	*discordgo.Session
	closed atomic.Bool
}

func newClosableSession(s *discordgo.Session) *closableSession {
	c := &closableSession{Session: s}
	dialer := *s.Dialer // the default one is shared by every session
	proxy := dialer.Proxy
	// The dialer asks for a proxy before every connection it opens, whichever way it opens them.
	dialer.Proxy = func(r *http.Request) (*url.URL, error) {
		if c.closed.Load() {
			// The one error that ends discordgo's reconnect loop.
			return nil, discordgo.ErrWSAlreadyOpen
		}
		if proxy == nil {
			return nil, nil
		}
		return proxy(r)
	}
	s.Dialer = &dialer
	return c
}

// Close closes the connection for good. A reconnect under way holds the session's lock, so it is
// either refused by the dialer or closed here.
func (c *closableSession) Close() error {
	c.closed.Store(true)
	return c.Session.Close()
}

// Gateway close codes that retrying cannot fix: only the owner can.
const (
	closeAuthenticationFailed = 4004
	closeDisallowedIntents    = 4014
)

// classifyClose marks a Gateway close Discord will repeat on every retry with the
// relay's sentinel errors, so the supervisor can record it on the bot.
func classifyClose(err error) error {
	var ce *websocket.CloseError
	if !errors.As(err, &ce) {
		return err
	}
	switch ce.Code {
	case closeAuthenticationFailed:
		return fmt.Errorf("%w: %w", discordrelay.ErrInvalidToken, err)
	case closeDisallowedIntents:
		return fmt.Errorf("%w: %w", discordrelay.ErrDisallowedIntents, err)
	}
	return err
}

// recordBotUser puts the bot's own user as it is now in the state cache, where ToInbound reads its
// username. discordgo sets it when a connection opens and does not follow changes after that.
func recordBotUser(state *discordgo.State, user *discordgo.User) {
	if state == nil || user == nil {
		return
	}
	state.Lock()
	defer state.Unlock()
	if state.User != nil && state.User.ID == user.ID {
		state.User = user
	}
}

// GuildChannelNames maps a server's channels that can be bound (not threads, which follow their
// parent) to their current names.
func GuildChannelNames(g *discordgo.Guild) map[string]string {
	if g == nil {
		return nil
	}
	out := make(map[string]string, len(g.Channels))
	for _, c := range g.Channels {
		if c == nil || c.ID == "" || c.Name == "" || c.IsThread() {
			continue
		}
		out[c.ID] = c.Name
	}
	return out
}

// Answerable reports whether a message can be a tag. In a DM every message is one, so Discord's
// system notices there (a pinned message, a call) are left out: only what a person wrote, or a
// reply, counts. Server messages are passed on as before; a system notice there never mentions
// the bot.
func Answerable(m *discordgo.Message) bool {
	if m.GuildID != "" {
		return true
	}
	return m.Type == discordgo.MessageTypeDefault || m.Type == discordgo.MessageTypeReply
}

// ToDeleted describes deleted messages, with the parent channel when they were in a Discord
// thread (from the state cache; s may be nil).
func ToDeleted(s *discordgo.Session, channelID string, ids []string) discordrelay.DeletedMessages {
	d := discordrelay.DeletedMessages{ChannelID: channelID, IDs: ids}
	if s != nil && s.State != nil {
		if ch, err := s.State.Channel(channelID); err == nil && ch != nil && ch.IsThread() {
			d.ParentChannelID = ch.ParentID
		}
	}
	return d
}

// ToInbound converts a discordgo message. s may be nil (no thread lookup).
func ToInbound(s *discordgo.Session, m *discordgo.Message) discordrelay.InboundMessage {
	in := discordrelay.InboundMessage{
		ID:        m.ID,
		GuildID:   m.GuildID,
		ChannelID: m.ChannelID,
		// Only a DM has no server.
		DirectMessage: m.GuildID == "",
		WebhookID:     m.WebhookID,
		Content:       m.Content,
	}
	if m.EditedTimestamp != nil {
		in.EditedAt = *m.EditedTimestamp
	}
	if m.Author != nil {
		in.AuthorID = m.Author.ID
		in.AuthorName = m.Author.DisplayName()
		in.AuthorIsBot = m.Author.Bot
	}
	if m.Member != nil && m.Member.Nick != "" {
		in.AuthorName = m.Member.Nick
	}
	// The names the bot goes by here, for the name trigger: its username, and its nickname in
	// this server when it has one, both from the state cache (no call to Discord).
	// The state is read under its lock: a reconnect or a rename (recordBotUser) replaces the user.
	if s != nil && s.State != nil {
		s.State.RLock()
		var botID, username string
		if s.State.User != nil {
			botID, username = s.State.User.ID, s.State.User.Username
		}
		s.State.RUnlock()
		if botID != "" {
			in.BotNames = append(in.BotNames, username)
			if m.GuildID != "" {
				if me, err := s.State.Member(m.GuildID, botID); err == nil && me != nil {
					// Member returns the cache's own record, which a nickname change updates in
					// place, so its nickname is read under the state's lock too.
					s.State.RLock()
					nick := me.Nick
					s.State.RUnlock()
					if nick != "" {
						in.BotNames = append(in.BotNames, nick)
					}
				}
			}
		}
	}
	for _, a := range m.Attachments {
		if a != nil && a.URL != "" {
			in.Attachments = append(in.Attachments, discordrelay.Attachment{Filename: a.Filename, ContentType: a.ContentType, URL: a.URL, Size: a.Size})
		}
	}
	for _, u := range m.Mentions {
		if u != nil {
			in.MentionUserIDs = append(in.MentionUserIDs, u.ID)
		}
	}
	if ref := m.ReferencedMessage; ref != nil {
		in.ReferencedMessageID = ref.ID
		in.ReferencedContent = ref.Content
		if ref.Author != nil {
			in.ReferencedAuthorID = ref.Author.ID
			in.ReferencedAuthorName = ref.Author.DisplayName()
			in.ReferencedAuthorIsBot = ref.Author.Bot || ref.WebhookID != ""
		}
	} else if m.MessageReference != nil {
		in.ReferencedMessageID = m.MessageReference.MessageID
	}
	if s != nil && s.State != nil {
		if ch, err := s.State.Channel(m.ChannelID); err == nil && ch != nil {
			if ch.IsThread() {
				in.ParentChannelID = ch.ParentID
			} else {
				in.BindingChannelName = ch.Name
			}
		}
		if in.ParentChannelID != "" {
			if parent, err := s.State.Channel(in.ParentChannelID); err == nil && parent != nil {
				in.BindingChannelName = parent.Name
			}
		}
	}
	return in
}
