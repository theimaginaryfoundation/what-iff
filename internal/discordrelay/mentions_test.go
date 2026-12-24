package discordrelay

import (
	"cmp"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/replyhook"
)

func TestResolveMentions(t *testing.T) {
	who := []mentionable{
		{id: "1", name: "alice"}, {id: "2", name: "Magpie"}, {id: "3", name: "Magpie Jr"}, {id: "4", name: "Zoë"},
		{id: "5", name: "sam"}, {id: "6", name: "Sam"}, {id: "7", name: "quiet", quiet: true},
		{id: "8", name: "alice,"}, {id: "9", name: "kim"}, {id: "10", name: "\u212aim"}, // the Kelvin sign
	}
	tests := []struct {
		name, in, want string
		ids            []string
	}{
		{name: "by name, in any capitals", in: "hey @ALICE, hi", want: "hey <@1>, hi", ids: []string{"1"}},
		{name: "the longest name wins", in: "@Magpie Jr?", want: "<@3>?", ids: []string{"3"}},
		{name: "a shorter name when the longer is not whole", in: "@Magpie Jrs", want: "<@2> Jrs", ids: []string{"2"}},
		{name: "whole words only", in: "@alicea", want: "@alicea"},
		{name: "possessive, bold and accents", in: "**@magpie**'s and @ZOË's", want: "**<@2>**'s and <@4>'s", ids: []string{"2", "4"}},
		{name: "only the first of each", in: "@alice @alice <@1>", want: "<@1> @alice @alice", ids: []string{"1"}},
		{name: "at most the limit", in: "@alice @Magpie @Magpie Jr @Zoë", want: "<@1> <@2> <@3> @Zoë", ids: []string{"1", "2", "3"}},
		{name: "a shared name tags nobody", in: "@sam", want: "@sam"},
		{name: "nor one that only a wider case folding shares", in: "@kim", want: "@kim"},
		{name: "punctuation added to a name does not take its tags", in: "@alice, hi", want: "<@1>, hi", ids: []string{"1"}},
		{name: "a quiet one stays text", in: "@quiet <@7>", want: "@quiet @quiet"},
		{name: "a known raw id", in: "<@!2> hi", want: "<@2> hi", ids: []string{"2"}},
		{name: "unknown ids and everyone are left alone", in: "<@99> @everyone @here <@&5>", want: "<@99> @everyone @here <@&5>"},
		{name: "not in an email or a link", in: "me@alice x.com/@alice", want: "me@alice x.com/@alice"},
		{name: "not in inline code", in: "`@alice` ``a ` @alice`` @alice", want: "`@alice` ``a ` @alice`` <@1>", ids: []string{"1"}},
		{name: "an unclosed backtick is text", in: "` @alice", want: "` <@1>", ids: []string{"1"}},
		{name: "not in a code block", in: "```\n@alice\n```\n@alice", want: "```\n@alice\n```\n<@1>", ids: []string{"1"}},
		{name: "after code on one line between fences", in: "```@alice```\n@alice", want: "```@alice```\n<@1>", ids: []string{"1"}},
		{name: "not in a table, which is posted as code", in: "| a |\n|---|\n| @alice |\n\nhi", want: "| a |\n|---|\n| @alice |\n\nhi"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ids := resolveMentions(SplitForDiscord(tt.in), who, 3)
			assert.Equal(t, SplitForDiscord(tt.want), got)
			assert.Equal(t, tt.ids, ids)
		})
	}
	got, ids := resolveMentions([]string{"@alice"}, nil, 3)
	assert.Equal(t, []string{"@alice"}, got)
	assert.Empty(t, ids)
}

func TestResolveMentionsAcrossParts(t *testing.T) {
	who := []mentionable{{id: "123456789012345678", name: "alice"}, {id: "2", name: "Magpie"}}
	full := strings.Repeat("a", MaxMessageRunes-7) + " @alice"

	got, ids := resolveMentions([]string{full, "@alice @Magpie"}, who, 3)
	assert.Equal(t, []string{full, "<@123456789012345678> <@2>"}, got, "a mention that does not fit stays a name, and may still be made later")
	assert.Equal(t, []string{"123456789012345678", "2"}, ids)

	got, ids = resolveMentions([]string{"@alice", "@alice @Magpie"}, who, 1)
	assert.Equal(t, []string{"<@123456789012345678>", "@alice @Magpie"}, got, "one limit for the whole reply")
	assert.Equal(t, []string{"123456789012345678"}, ids)

	parts := SplitForDiscord("| who |\n|---|\n" + strings.Repeat("| @alice |\n", 400) + "\n@Magpie")
	require.Greater(t, len(parts), 2)
	got, ids = resolveMentions(parts, who, 3)
	assert.NotContains(t, strings.Join(got, "\n"), "<@123456789012345678>", "a table is code in every part it runs over")
	assert.Equal(t, []string{"2"}, ids)
}

func TestAllowedMentionsCoverOnlyTheGivenIDs(t *testing.T) {
	raw, err := json.Marshal(allowedMentions("<@1> <@9> @everyone", []string{"1", "2"}))
	require.NoError(t, err)
	assert.JSONEq(t, `{"parse":[],"users":["1"],"replied_user":true}`, string(raw), "the ids this part mentions")
	raw, err = json.Marshal(allowedMentions("@everyone", nil))
	require.NoError(t, err)
	assert.JSONEq(t, `{"parse":[],"replied_user":true}`, string(raw))
}

// answerWith has alice (or a bot, at depth) tag the persona and returns the text and pings of
// its reply.
func (h *harness) answerWith(t *testing.T, depth int, text string) (string, []string) {
	t.Helper()
	link, _, err := h.store.RecordInboundDiscordMessage(h.ctx, models.DiscordInbound{
		BindingID: h.target.Binding.ID, DiscordMessageID: uuid.NewString(), DiscordChannelID: "c", AuthorID: "222", AuthorName: "alice", AgentDepth: depth})
	require.NoError(t, err)
	trigger := uuid.New()
	h.store.mu.Lock()
	h.store.messages[trigger] = &models.ChatMessage{ID: trigger, ChatID: h.target.Binding.ChatID, Message: cmp.Or(h.triggerText, "go")}
	h.store.mu.Unlock()
	require.NoError(t, h.store.AttachDiscordLinkMessage(h.ctx, link.ID, trigger))
	return h.finish(t, h.target.Binding.ChatID, &trigger, text)
}

func (h *harness) finish(t *testing.T, chatID uuid.UUID, trigger *uuid.UUID, text string) (string, []string) {
	t.Helper()
	id := uuid.New()
	h.store.mu.Lock()
	h.store.messages[id] = &models.ChatMessage{ID: id, ChatID: chatID, Message: text}
	h.store.mu.Unlock()
	h.svc.OnReply(h.ctx, replyhook.Event{UserID: h.target.Bot.OwnerID, ChatID: chatID, MessageID: id, TriggerMessageID: trigger})
	posts := h.discord.allPosts()
	require.NotEmpty(t, posts)
	return posts[len(posts)-1].parts[0], h.discord.pinged[len(h.discord.pinged)-1]
}

func TestAReplyTagsAnotherPersonasBot(t *testing.T) {
	tests := []struct {
		name    string
		depth   int
		agents  bool
		deny    []string
		readErr error
		want    string
		ids     []string
	}{
		{name: "where the channel answers bots", agents: true, want: "@alice, <@999>?", ids: []string{"999"}},
		{name: "not where it does not", want: "@alice, @Magpie?"},
		{name: "mid-exchange, also the bot it answers", depth: 2, agents: true, want: "<@222>, <@999>?", ids: []string{"222", "999"}},
		{name: "not in the last reply of an exchange", depth: 3, agents: true, want: "@alice, @Magpie?"},
		{name: "not one the channel denies", agents: true, deny: []string{"999"}, want: "@alice, @Magpie?"},
		{name: "a failed lookup still posts", agents: true, readErr: errors.New("db"), want: "@alice, @Magpie?"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			h.store.peers = []models.DiscordMentionable{{UserID: "999", Name: "Magpie", Bot: true}, {UserID: testBotUser, Name: "Vix", Bot: true}}
			h.store.rosterErr = tt.readErr
			h.target.Binding.AnswerAgents, h.target.Binding.DenyUserIDs = tt.agents, tt.deny
			// alice is replied to when she is a person, which notifies her already.
			text, ids := h.answerWith(t, tt.depth, "@alice, @Magpie?")
			assert.Equal(t, tt.want, text)
			assert.Equal(t, tt.ids, ids)
		})
	}
}

// A reply is always a tag to the bot it answers, so two personas could not stop thanking each other.
func TestAnAnswerReachesABotOnlyWhenItTagsTheBot(t *testing.T) {
	tests := []struct {
		name, text, want string
		depth            int
		replied          bool
		ids              []string
	}{
		{name: "a person is replied to", text: "Thanks!", want: "Thanks!", replied: true},
		{name: "a bot is not", depth: 1, text: "Thanks!", want: "Thanks!"},
		{name: "a bot tagged back", depth: 1, text: "Why, @alice?", want: "Why, <@222>?", ids: []string{"222"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			h.target.Binding.AnswerAgents = true
			text, ids := h.answerWith(t, tt.depth, tt.text)
			assert.Equal(t, tt.want, text)
			assert.Equal(t, tt.ids, ids)
			posts := h.discord.allPosts()
			assert.Equal(t, tt.replied, posts[len(posts)-1].replyTo != "")
		})
	}
}

// A conversation the persona joined is answered without a reply, so a tag is the only way to reach
// the last person who spoke.
func TestAPersonaThatJoinedCanTagTheLastSpeaker(t *testing.T) {
	h := newHarness(t)
	h.triggerText = listenNote + "\nalice (Discord, #general): anyone?"
	text, ids := h.answerWith(t, 0, "I am here, @alice.")
	assert.Equal(t, "I am here, <@222>.", text)
	assert.Equal(t, []string{"222"}, ids)
}

func TestOnlyTheRelayThreadTagsWhenPostingFromTheApp(t *testing.T) {
	h := newHarness(t)
	_, _, err := h.store.RecordInboundDiscordMessage(h.ctx, models.DiscordInbound{
		BindingID: h.target.Binding.ID, DiscordMessageID: "m", AuthorID: "222", AuthorName: "alice"})
	require.NoError(t, err)

	own, other := h.target.Binding.ChatID, uuid.New()
	h.store.pending[own] = []uuid.UUID{h.target.Binding.ID}
	text, ids := h.finish(t, own, nil, "@alice ready")
	assert.Equal(t, "<@222> ready", text)
	assert.Equal(t, []string{"222"}, ids)

	h.store.pending[other] = []uuid.UUID{h.target.Binding.ID}
	text, ids = h.finish(t, other, nil, "@alice ready")
	assert.Equal(t, "@alice ready", text)
	assert.Empty(t, ids)
}

// Two personas that tag each other stop by themselves: each side's guard answers a few bot
// messages, and its last reply tags no bot.
func TestTwoPersonasTaggingEachOtherStop(t *testing.T) {
	a, b := newHarness(t), newHarness(t)
	b.target.Bot.BotUserID = "999"
	a.store.peers = []models.DiscordMentionable{{UserID: "999", Name: "Magpie", Bot: true}}
	b.store.peers = []models.DiscordMentionable{{UserID: testBotUser, Name: "Vix", Bot: true}}
	for _, h := range []*harness{a, b} {
		h.target.Binding.AnswerAgents = true
		h.svc.TurnTimeout = time.Millisecond // runInbound returns; the test finishes the reply
	}
	deliver := func(h *harness, from, name string, bot bool) bool {
		before := len(h.turns.started())
		h.svc.runInbound(h.ctx, []inboundWork{{target: *h.target, msg: InboundMessage{ID: uuid.NewString(), ChannelID: "c",
			AuthorID: from, AuthorName: name, AuthorIsBot: bot, Content: "go", MentionUserIDs: []string{h.target.Bot.BotUserID}}}})
		return len(h.turns.started()) > before
	}
	require.True(t, deliver(a, "222", "alice", false))
	_, ids := a.finish(t, a.target.Binding.ChatID, &a.turns.ids[0], "@Magpie, thoughts?")
	require.Equal(t, []string{"999"}, ids, "a person's question reaches the other persona")

	turns := 0
	for ; turns < 50; turns++ {
		h, from, name := b, testBotUser, "Vix"
		if turns%2 == 1 {
			h, from, name = a, "999", "Magpie"
		}
		if !deliver(h, from, name, true) {
			break
		}
	}
	assert.Equal(t, 6, turns, "three bot-started turns each")
}
