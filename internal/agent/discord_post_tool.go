package agent

// post_to_discord: the Discord relay's tool. It does not send anything itself. It
// marks the reply being written for posting to one of the persona's connected
// channels, and the relay posts the finished reply as written (output mirroring:
// one reply, two destinations). See internal/discordrelay and
// docs/adr/0x025-discord-relay.md.
//
// It registers through the agent's extension seams (tools.AdditionalFunctionToolCatalog,
// additionalDisabledToolsForChat, additionalDeveloperContextForChat). Those are single
// function variables that other builds set as well (the private build's shell tool
// does), so this file wraps whatever is already there instead of replacing it, and
// anything that sets them after it must do the same. Go runs a package's init
// functions in file-name order. Its calls run through the approval gate
// (relay_post_approval.go), not a plain handler.

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/relaykit"
)

const discordPostToolName = "post_to_discord"

var discordPostToolSpec = tools.FunctionToolSpec{
	Name: discordPostToolName,
	Description: "Post the reply you are writing now to a connected Discord channel. " +
		"Call it when the user asks you to post, share or send your reply to Discord. " +
		"It takes no text: after the call, finish your reply normally, and that reply is posted to the channel exactly as you write it. " +
		"Only channels listed in your instructions can be used. The user may be asked to approve the post before you go on.",
	Properties: map[string]interface{}{
		"channel": map[string]interface{}{
			"type":        "string",
			"description": "The channel, as listed in your instructions (e.g. \"#general\", or \"Server/#general\" when two servers have the same channel name).",
		},
	},
	Required: []string{"channel"},
}

// discordToolStore is the storage the tool needs. *datastore.Datastore satisfies it.
type discordToolStore interface {
	ListDiscordBindingsForPersonality(ctx context.Context, userID, personalityID uuid.UUID) ([]models.DiscordBinding, error)
	SetDiscordPendingPost(ctx context.Context, userID, bindingID, chatID uuid.UUID, source models.DiscordPendingPostSource) error
	IsExternalRelayChat(ctx context.Context, userID, chatID uuid.UUID) (bool, error)
	DiscordPeerBots(ctx context.Context, bindingID uuid.UUID) ([]models.DiscordMentionable, error)
	relayChatStore
}

// relayChecker tells whether a chat is a relay thread of either relay
// (datastore.IsExternalRelayChat).
type relayChecker interface {
	IsExternalRelayChat(ctx context.Context, userID, chatID uuid.UUID) (bool, error)
}

// relayScoped reports whether a chat may post only to the channels bound to it: a sandboxed
// chat, or a relay thread of either relay, sandboxed or not. People outside the account speak
// in a relay thread, so a Discord stranger must not reach the persona's Buzz channels, nor a
// Buzz member its Discord ones. A failed lookup scopes the chat (fail closed).
func relayScoped(ctx context.Context, store relayChecker, chat *models.Chat) bool {
	if chat.IsSandboxed() {
		return true
	}
	external, err := store.IsExternalRelayChat(ctx, chat.UserID, chat.ID)
	return external || err != nil
}

// relayPostResult is what a post_to_* tool (Discord, Slack, Buzz) returns on the turn it is
// called. It names the one reply it covers, so that it cannot be read as a standing
// instruction about later replies (#389).
func relayPostResult(toolName, where string) string {
	return fmt.Sprintf("The reply you are writing now will be posted to %s when you finish it. Write it now, as it should appear there. "+
		"This covers only this one reply: to post a later reply, call %s again on that turn.", where, toolName)
}

// relayPostPlatforms names the platform of each post_to_* tool.
var relayPostPlatforms = map[string]string{
	discordPostToolName: "Discord",
	slackPostToolName:   "Slack",
	buzzPostToolName:    "Buzz",
}

// relayPostReplay is what a later turn sees in place of a post_to_* result carried forward
// from an earlier turn (formatPersistedToolResult). The result as stored speaks of "the reply
// you are writing now", which on a later turn reads as if the current reply were bound for
// the channel (#389), so it is restated in the past tense. It is built from the call's input
// rather than its output so that results stored before the rewording read the same way.
// ok is false for any other tool.
func relayPostReplay(tc *models.ToolCall) (string, bool) {
	platform, ok := relayPostPlatforms[tc.ToolName]
	if !ok {
		return "", false
	}
	var args struct {
		Channel string `json:"channel"`
	}
	_ = json.Unmarshal([]byte(tc.ToolInput), &args)
	where := platform
	if ch := strings.TrimSpace(args.Channel); ch != "" {
		where = ch + " on " + platform
	}
	if relayPostNotApproved(tc.ToolOutput) {
		return fmt.Sprintf("The user did not approve posting the reply of that turn to %s, so it was not posted.", where), true
	}
	return fmt.Sprintf("That call marked the reply of its own turn for posting to %s. "+
		"It does not apply to this turn: the reply you are writing now is not posted by it. "+
		"Call %s again if this reply should be posted too.", where, tc.ToolName), true
}

// discordToolStoreFor is how the tool reaches storage; tests replace it.
var discordToolStoreFor = func(a *Agent) discordToolStore {
	if a == nil || a.ds == nil {
		return nil
	}
	return a.ds
}

func init() {
	prevCatalog := tools.AdditionalFunctionToolCatalog
	tools.AdditionalFunctionToolCatalog = func() []tools.FunctionToolDefinition {
		var defs []tools.FunctionToolDefinition
		if prevCatalog != nil {
			defs = prevCatalog()
		}
		return append(defs, tools.FunctionToolDefinition{
			Spec:             discordPostToolSpec,
			HumanDescription: "Post a reply to one of this personality's connected Discord channels.",
			UserGuide:        "When this personality has a Discord bot, ask it to post its reply to a channel, e.g. \"post that to #general\". The reply is posted exactly as it appears here.",
			AgentDefault:     true,
			// Offered in a sandbox: discordChannelsFor lets a sandboxed (or bound) chat reach only
			// its own channel, so the tool cannot post anywhere a stranger should not reach.
			SandboxPolicy: tools.SandboxAllowed,
			// Not toggleable: the Tools tab lists toggleable tools for every thread,
			// and this one only means something where the persona has a Discord bot
			// (AvailableToolsForChat adds it to the tab there).
			// It is disabled per chat instead when the persona has no connected
			// channel (additionalDisabledToolsForChat).
			UserToggleable: false,
			Group:          tools.ToolGroupActivities,
			// The gate asks only for another thread's sandboxed channel (relay_post_approval.go).
			RequiresApproval: true,
		})
	}

	prevDisabled := additionalDisabledToolsForChat
	additionalDisabledToolsForChat = func(a *Agent, chat *models.Chat) map[string]bool {
		disabled := map[string]bool{}
		if prevDisabled != nil {
			for k, v := range prevDisabled(a, chat) {
				disabled[k] = v
			}
		}
		channels, err := discordChannelsFor(context.Background(), discordToolStoreFor(a), chat)
		if err != nil {
			a.logChannelsUnread(discordPostToolName, chat, err)
		}
		if len(channels) == 0 {
			disabled[discordPostToolName] = true
		}
		return disabled
	}

	prevContext := additionalDeveloperContextForChat
	additionalDeveloperContextForChat = func(a *Agent, chat *models.Chat) string {
		var parts []string
		if prevContext != nil {
			if s := prevContext(a, chat); s != "" {
				parts = append(parts, s)
			}
		}
		store := discordToolStoreFor(a)
		channels, err := discordChannelsFor(context.Background(), store, chat)
		if err != nil {
			a.logChannelsUnread(discordPostToolName, chat, err)
		}
		if s := discordDeveloperContext(channels, chat, discordToolAvailable(chat)); s != "" {
			parts = append(parts, s+discordTaggingContext(context.Background(), store, channels, chat))
		}
		return strings.Join(parts, "\n\n")
	}
}

// discordChannelsFor lists the channels the chat can post to: none without a
// persona, or an active bot with bindings. An ordinary chat (the owner's own
// conversation) may reach every channel its persona's bot is bound to. A SANDBOXED
// chat (which every relay thread is by default) is a sandbox for whoever can tag
// the bot, so it may reach only the channel(s) bound to this very thread: it must not learn the names of, or
// post into, the owner's other servers and channels. An error is a failed read, which does not mean
// there are none.
func discordChannelsFor(ctx context.Context, store discordToolStore, chat *models.Chat) ([]models.DiscordBinding, error) {
	if store == nil || chat == nil || chat.PersonalityID == uuid.Nil {
		return nil, nil
	}
	bindings, err := store.ListDiscordBindingsForPersonality(ctx, chat.UserID, chat.PersonalityID)
	if err != nil {
		return nil, err
	}
	ownOnly := relayScoped(ctx, store, chat)
	var usable []models.DiscordBinding
	for _, b := range bindings {
		if b.Status != models.DiscordBindingActive {
			continue
		}
		if ownOnly && b.ChatID != chat.ID {
			continue
		}
		usable = append(usable, b)
	}
	return usable, nil
}

// discordToolAvailable reports whether the chat's tool settings leave post_to_discord on.
func discordToolAvailable(chat *models.Chat) bool {
	return chat != nil && chat.ToolsEnabled && !slices.Contains(chat.DisabledTools, discordPostToolName)
}

// dmLabel names the bot's DMs with its owner wherever a channel's name would go: a DM has none.
const dmLabel = "DMs with your owner"

func channelLabel(b models.DiscordBinding, qualified bool) string {
	if b.Kind == models.DiscordBindingDM {
		return dmLabel
	}
	name := "#" + strings.TrimPrefix(b.ChannelName, "#")
	if b.ChannelName == "" {
		name = "#" + b.ChannelID
	}
	if qualified && b.GuildName != "" {
		return b.GuildName + "/" + name
	}
	return name
}

// labels gives each binding the shortest unambiguous label.
func labels(bindings []models.DiscordBinding) []string {
	counts := map[string]int{}
	for _, b := range bindings {
		counts[strings.ToLower(channelLabel(b, false))]++
	}
	out := make([]string, len(bindings))
	for i, b := range bindings {
		out[i] = channelLabel(b, counts[strings.ToLower(channelLabel(b, false))] > 1)
	}
	return out
}

// discordDeveloperContext tells the model where it can post (only when the tool is available
// to it) and, in a relay thread, how Discord messages appear there.
func discordDeveloperContext(bindings []models.DiscordBinding, chat *models.Chat, toolAvailable bool) string {
	if len(bindings) == 0 {
		return ""
	}
	ls := labels(bindings)
	var b strings.Builder
	b.WriteString("You are also present on Discord as your own bot.")
	if toolAvailable {
		b.WriteString(" Channels you can post to: ")
		for i, l := range ls {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(l)
			if bindings[i].GuildName != "" && !strings.Contains(l, "/") {
				fmt.Fprintf(&b, " (in %s)", bindings[i].GuildName)
			}
		}
		b.WriteString(". To post your reply to one, call post_to_discord with the channel and then write the reply as you want it to appear there.")
	}
	for _, bd := range bindings {
		if chat != nil && bd.ChatID == chat.ID {
			if bd.Kind == models.DiscordBindingDM {
				b.WriteString(" This thread is your private Discord DM with your owner, who linked it to their account: their messages appear here as \"name (Discord DM): text\", and your replies to them are posted back to that DM automatically. Nobody else can read it." + relaykit.ContinuationNote)
			} else {
				b.WriteString(" This thread is the relay for " + channelLabel(bd, false) + ": messages from Discord appear here as \"name (Discord, #channel): text\", and your replies to them are posted back to Discord automatically, where other people can read them." + relaykit.ContinuationNote)
			}
			break
		}
	}
	return b.String()
}

// maxListedDiscordBots bounds the bots discordTaggingContext names.
const maxListedDiscordBots = 10

// discordTaggingContext tells the persona, in a relay thread, how to tag people and, where the
// binding answers other bots, those bots (discordrelay's mentions.go does the tagging). It
// changes only when a binding does, never with who speaks, so it does not break the prompt
// cache. The bots' names are chosen by their owners, so they are cleaned like a speaker's.
func discordTaggingContext(ctx context.Context, store discordToolStore, bindings []models.DiscordBinding, chat *models.Chat) string {
	i := slices.IndexFunc(bindings, func(b models.DiscordBinding) bool { return chat != nil && b.ChatID == chat.ID })
	// A DM has only the owner in it, who is notified of every reply.
	if i < 0 || bindings[i].Kind == models.DiscordBindingDM {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, " To notify someone there, write @ and their name exactly as it appears before their messages, like \"@alice\" (at most %d per reply; a person you are replying to is notified already).", models.DiscordMaxMentions)
	if !bindings[i].AnswerAgents {
		b.WriteString(" You cannot notify other bots.")
		return b.String()
	}
	b.WriteString(" You can tag another bot the same way, and it may answer you. Do it only when you want its answer, also when it tagged you: a bot does not see an answer that leaves its tag out, so that is how you end the exchange. Bots get a few turns with each other before a person has to speak again.")
	peers, err := store.DiscordPeerBots(ctx, bindings[i].ID)
	if err != nil || len(peers) == 0 {
		return b.String()
	}
	names := make([]string, 0, maxListedDiscordBots)
	for _, p := range peers[:min(len(peers), maxListedDiscordBots)] {
		names = append(names, fmt.Sprintf("\"@%s\"", relaykit.SpeakerLabel(p.Name)))
	}
	b.WriteString(" Bots in that channel you can tag: " + strings.Join(names, ", ") + ".")
	return b.String()
}

// resolveDiscordPost finds the channel a post_to_discord call names.
func resolveDiscordPost(ctx context.Context, store discordToolStore, chat *models.Chat, input []byte) (relayPostTarget, error) {
	var args struct {
		Channel string `json:"channel"`
	}
	if err := json.Unmarshal(input, &args); err != nil || strings.TrimSpace(args.Channel) == "" {
		return relayPostTarget{}, fmt.Errorf("post_to_discord needs a channel")
	}
	bindings, err := discordChannelsFor(ctx, store, chat)
	if err != nil {
		return relayPostTarget{}, fmt.Errorf("%w: %w", errChannelsUnread, err)
	}
	if len(bindings) == 0 {
		return relayPostTarget{}, fmt.Errorf("this persona has no connected Discord channels")
	}
	ls := labels(bindings)
	want := normalizeChannel(args.Channel)
	var match []int
	for i, b := range bindings {
		if normalizeChannel(ls[i]) == want || normalizeChannel(channelLabel(b, true)) == want || b.ChannelID == strings.TrimSpace(args.Channel) {
			match = append(match, i)
		}
	}
	if len(match) == 0 {
		for i, b := range bindings {
			if normalizeChannel(channelLabel(b, false)) == want {
				match = append(match, i)
			}
		}
	}
	if len(match) == 0 {
		match = looseChannelMatches(bindings, args.Channel, func(b models.DiscordBinding) (string, string, string) {
			return b.GuildName, b.ChannelName, b.ChannelID
		})
	}
	switch len(match) {
	case 0:
		if chat.IsSandboxed() {
			return relayPostTarget{}, fmt.Errorf("this is a sandboxed thread, so it can only post to its own Discord channel (%s); %q is not available", strings.Join(ls, ", "), args.Channel)
		}
		return relayPostTarget{}, fmt.Errorf("unknown channel %q; use one of: %s (these are the channels' current names: a channel renamed in Discord is listed under its new name)", args.Channel, strings.Join(ls, ", "))
	case 1:
	default:
		return relayPostTarget{}, fmt.Errorf("%q matches more than one channel; use one of: %s", args.Channel, strings.Join(ls, ", "))
	}
	b := bindings[match[0]]
	return relayPostTarget{
		toolName: discordPostToolName, platform: relayPostPlatforms[discordPostToolName], label: ls[match[0]],
		bindingID: b.ID, chatID: b.ChatID, withoutAsking: b.PostWithoutAsking,
		schedule: func(ctx context.Context) error {
			return store.SetDiscordPendingPost(ctx, chat.UserID, b.ID, chat.ID, models.DiscordPostFromTool)
		},
	}, nil
}

// looseChannelMatches finds the channels args names once case, spacing, punctuation and
// decoration are left out, when nothing matched the name as it is written. Channel names are
// often decorated ("🤖・agent-speakeasy") and people and models name them loosely ("Agent
// Speakeasy"); both mean the same channel. names gives a channel's group (the server, workspace or
// community it is in), name and id. A "Group/channel" name is compared with both, a bare one with
// the channel's name. Nothing matches a name that has no letters or digits.
func looseChannelMatches[B any](bindings []B, channel string, names func(B) (group, name, id string)) []int {
	group, name := "", channel
	if i := strings.LastIndex(channel, "/"); i >= 0 {
		group, name = channel[:i], channel[i+1:]
	}
	wantName, wantGroup := looseChannel(name), looseChannel(group)
	if wantName == "" {
		return nil
	}
	var match []int
	for i, b := range bindings {
		bGroup, bName, bID := names(b)
		if looseChannel(bName) != wantName && bID != strings.TrimSpace(name) {
			continue
		}
		if wantGroup != "" && looseChannel(bGroup) != wantGroup {
			continue
		}
		match = append(match, i)
	}
	return match
}

// looseChannel keeps only a name's letters and digits, lowercased.
func looseChannel(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func normalizeChannel(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, " ", "")
	if i := strings.LastIndex(s, "/"); i >= 0 {
		return s[:i+1] + strings.TrimPrefix(s[i+1:], "#")
	}
	return strings.TrimPrefix(s, "#")
}
