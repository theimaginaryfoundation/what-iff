// Package discordplugin wires the Discord relay into the API server: the HTTP
// routes the Integrations "Discord" tab uses, the reply hook that mirrors replies
// to Discord, and the gateway supervisor that listens for tags. It registers
// itself through internal/plugins and is linked by a blank import in
// cmd/api-server.
//
// Configuration (environment):
//
//	DISCORD_RELAY_ENABLED=false            turn the whole feature off (default on; false/0/off disable it)
//	DISCORD_GATEWAY_LOCK_KEY=<int64>       advisory-lock key for gateway leadership (default 80920032)
//	DISCORD_GATEWAY_SINGLE_INSTANCE=true   lead without a lock (one process only)
//
// Bot tokens are encrypted at rest with the MCP token key (TOKEN_ENCRYPTION_SECRET);
// without it no bot can be added. See docs/adr/0x025-discord-relay.md.
package discordplugin

import (
	"context"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/discordrelay"
	"github.com/theimaginaryfoundation/what-iff/internal/discordrelay/gateway"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/plugins"
	"github.com/theimaginaryfoundation/what-iff/internal/relaykit"
	"github.com/theimaginaryfoundation/what-iff/internal/replyhook"
	"go.uber.org/zap"
)

// active is the running relay, set when the plugin is applied. The reply hook is
// registered at init (replyhook requires it) and does nothing until then.
var active atomic.Pointer[discordrelay.Service]

// unregisterHook removes the reply hook again when the relay turns out to be
// switched off.
var unregisterHook func()

func init() {
	unregisterHook = replyhook.Register(func(ctx context.Context, ev replyhook.Event) {
		if svc := active.Load(); svc != nil {
			svc.OnReply(ctx, ev)
		}
	})
	plugins.Register(apply)
}

// enabled reads DISCORD_RELAY_ENABLED. It is read when the plugin is applied, not
// at package init, so a value from the server's .env file (loaded by main's init,
// which runs after this package's) is honoured.
func enabled() bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv("DISCORD_RELAY_ENABLED")))
	return v != "false" && v != "0" && v != "off"
}

// outside is the Discord the relay talks to, and the pace it keeps.
type outside struct {
	rest *discordrelay.REST
	// files fetches what people attach to their messages.
	files discordrelay.Fetcher
	dial  gateway.Dialer
	// locker elects the instance that holds the connections.
	locker         gateway.Locker
	retryLockEvery time.Duration // 0: the supervisor's default
	// tune adjusts the service's own waits; nil leaves the defaults.
	tune func(*discordrelay.Service)
	// events wraps what the connections deliver to; nil is the service itself.
	events func(inbound) inbound
}

// newOutside is the real Discord. Tests replace it with a Discord on loopback, which the
// public-address guard refuses.
var newOutside = func(d plugins.Deps, logger *zap.Logger) outside {
	return outside{rest: discordrelay.NewREST(), files: discordrelay.NewCDNFetcher(), dial: gateway.DiscordgoDialer(logger), locker: locker(d, logger)}
}

func apply(d plugins.Deps) {
	if !enabled() {
		if unregisterHook != nil {
			unregisterHook()
		}
		if d.Logger != nil {
			d.Logger.Info("discord relay: disabled by DISCORD_RELAY_ENABLED")
		}
		return
	}
	if d.DataStore == nil || d.Logger == nil || d.AuthRouter == nil {
		return
	}
	logger := d.Logger.Named("discord")
	out := newOutside(d, logger)
	rest := out.rest

	routes := d.AuthRouter.PathPrefix("/discord").Subrouter()
	h := &Handler{Store: d.DataStore, Discord: rest, Files: d.FileStore, Logger: logger}
	h.Register(routes)

	if d.Turns == nil || d.Lifecycle == nil {
		logger.Warn("discord relay: no turn starter or lifecycle; replies to tags are disabled")
		return
	}
	svc := &discordrelay.Service{Store: d.DataStore, Discord: rest, Turns: d.Turns, Background: d.Background, Logger: logger, Policy: relaykit.PolicyFromEnv(logger)}
	if d.FileStore != nil {
		svc.Files = d.FileStore
	}
	if d.Attachments != nil {
		svc.Ingest = d.Attachments
		svc.Fetch = out.files
	}

	if out.tune != nil {
		out.tune(svc)
	}
	var events inbound = svc
	if out.events != nil {
		events = out.events(svc)
	}
	sup := &gateway.Supervisor{
		Locker: out.locker,
		Source: botSource{ds: d.DataStore},
		Sink:   sink{svc: events, logger: logger},
		Dial:   out.dial,
		Logger: logger,
		Status: d.DataStore,

		RetryEvery: out.retryLockEvery,
		OnLead:     svc.Recover,
	}
	svc.Connected = func(botID uuid.UUID) bool { return slices.Contains(sup.Connected(), botID) }
	active.Store(svc)
	if d.OnShutdown != nil {
		d.OnShutdown(func(ctx context.Context) { svc.Drain(ctx, sup.Stop) })
	}
	// Applied during setup, before the server serves, so the handler sees it from the first request.
	h.Changed = sup.Kick
	go sup.Run(d.Lifecycle)
	logger.Info("discord relay: routes registered, gateway supervisor started")
}

func locker(d plugins.Deps, logger *zap.Logger) gateway.Locker {
	if v := strings.TrimSpace(os.Getenv("DISCORD_GATEWAY_SINGLE_INSTANCE")); v == "true" || v == "1" {
		logger.Info("discord relay: single-instance gateway (no leader lock)")
		return gateway.SingleInstanceLocker{}
	}
	key := gateway.DefaultLockKey
	if v := strings.TrimSpace(os.Getenv("DISCORD_GATEWAY_LOCK_KEY")); v != "" {
		if parsed, err := strconv.ParseInt(v, 10, 64); err == nil {
			key = parsed
		} else {
			logger.Warn("discord relay: ignoring invalid DISCORD_GATEWAY_LOCK_KEY", zap.String("value", v))
		}
	}
	return gateway.AdvisoryLocker{DS: d.DataStore, Key: key}
}

// botStore is the slice of the datastore the gateway's bot list needs.
type botStore interface {
	ListActiveDiscordBotCredentials(ctx context.Context) ([]models.DiscordBotCredentials, error)
}

type botSource struct{ ds botStore }

func (b botSource) ActiveBots(ctx context.Context) ([]gateway.Bot, error) {
	creds, err := b.ds.ListActiveDiscordBotCredentials(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]gateway.Bot, 0, len(creds))
	for _, c := range creds {
		out = append(out, gateway.Bot{ID: c.ID, OwnerID: c.OwnerID, Token: c.Token, BotUserID: c.BotUserID, MessageContent: c.MessageContent})
	}
	return out, nil
}

// inbound is what the gateway sink hands events to (the relay service).
type inbound interface {
	HandleInbound(ctx context.Context, botID uuid.UUID, botUserID string, msg discordrelay.InboundMessage)
	HandleEdit(ctx context.Context, botID uuid.UUID, botUserID string, msg discordrelay.InboundMessage)
	HandleDelete(ctx context.Context, botID uuid.UUID, deleted discordrelay.DeletedMessages)
	ChannelRenamed(ctx context.Context, botID uuid.UUID, channelID, name string)
	ChannelsSeen(ctx context.Context, ownerID, botID uuid.UUID, channels map[string]string)
}

type sink struct {
	svc    inbound
	logger *zap.Logger
}

func (s sink) HandleInbound(ctx context.Context, bot gateway.Bot, msg discordrelay.InboundMessage) {
	s.svc.HandleInbound(ctx, bot.ID, bot.BotUserID, msg)
}

func (s sink) HandleEdit(ctx context.Context, bot gateway.Bot, msg discordrelay.InboundMessage) {
	s.svc.HandleEdit(ctx, bot.ID, bot.BotUserID, msg)
}

func (s sink) HandleDelete(ctx context.Context, bot gateway.Bot, deleted discordrelay.DeletedMessages) {
	s.svc.HandleDelete(ctx, bot.ID, deleted)
}

// ChannelRenamed runs off the gateway's event goroutine: it writes to the database.
func (s sink) ChannelRenamed(ctx context.Context, bot gateway.Bot, channelID, name string) {
	relaykit.Go(s.logger, "a Discord channel rename", func() { s.svc.ChannelRenamed(ctx, bot.ID, channelID, name) })
}

// ChannelsSeen runs off the gateway's event goroutine too: it reads and writes the database.
func (s sink) ChannelsSeen(ctx context.Context, bot gateway.Bot, channels map[string]string) {
	relaykit.Go(s.logger, "Discord channel names", func() { s.svc.ChannelsSeen(ctx, bot.OwnerID, bot.ID, channels) })
}
