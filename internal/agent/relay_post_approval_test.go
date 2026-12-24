package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// fakeRelayChats is the thread lookup of the relay tools' fake stores. A thread it does not know
// cannot be read, as a failed lookup.
type fakeRelayChats struct {
	threads map[uuid.UUID]*models.Chat
}

func (f *fakeRelayChats) GetChat(_ context.Context, _, id uuid.UUID) (*models.Chat, error) {
	if c, ok := f.threads[id]; ok {
		return c, nil
	}
	return nil, errors.New("no such thread")
}

func (f *fakeRelayChats) set(id uuid.UUID, scope models.ContextScope) {
	if f.threads == nil {
		f.threads = map[uuid.UUID]*models.Chat{}
	}
	f.threads[id] = &models.Chat{ID: id, ContextScope: scope}
}

// relayPostFixture is one relay's tool over a fake store with a single channel, #general.
type relayPostFixture struct {
	tool, platform string
	chats          *fakeRelayChats
	bindingID      uuid.UUID
	bind           func(thread uuid.UUID, withoutAsking bool)
	unbind         func()
	posted         func() []uuid.UUID
	failReads      func(err error)
}

func relayPostFixtures(t *testing.T) []relayPostFixture {
	t.Helper()
	d, s, b := &fakeDiscordToolStore{}, &fakeSlackToolStore{}, &fakeBuzzToolStore{}
	withDiscordToolStore(t, d)
	withSlackToolStore(t, s)
	withBuzzToolStore(t, b)
	db, sb, bb := binding("Home", "general"), slackBinding("Acme", "general"), buzzBinding("Acme", "general")
	return []relayPostFixture{
		{discordPostToolName, "Discord", &d.fakeRelayChats, db.ID, func(thread uuid.UUID, free bool) {
			db.ChatID, db.PostWithoutAsking = thread, free
			d.bindings, d.pending = []models.DiscordBinding{db}, nil
		}, func() { d.bindings = nil }, func() []uuid.UUID { return d.pending }, func(err error) { d.listErr = err }},
		{slackPostToolName, "Slack", &s.fakeRelayChats, sb.ID, func(thread uuid.UUID, free bool) {
			sb.ChatID, sb.PostWithoutAsking = thread, free
			s.bindings, s.pending = []models.SlackBinding{sb}, nil
		}, func() { s.bindings = nil }, func() []uuid.UUID { return s.pending }, func(err error) { s.listErr = err }},
		{buzzPostToolName, "Buzz", &b.fakeRelayChats, bb.ID, func(thread uuid.UUID, free bool) {
			bb.ChatID, bb.PostWithoutAsking = thread, free
			b.bindings, b.pending = []models.BuzzBinding{bb}, nil
		}, func() { b.bindings = nil }, func() []uuid.UUID { return b.pending }, func(err error) { b.listErr = err }},
	}
}

var toGeneral = map[string]any{"channel": "#general"}

// The rule, for every relay, on a turn with a person and on one without (a job, a webhook or relay
// run): what runs unasked, what asks, and what is refused where nobody can answer.
func TestRelayPost_WhatNeedsApproval(t *testing.T) {
	const own, sandboxed, open, unreadable = "own thread", "sandboxed thread", "unsandboxed thread", "unreadable thread"
	for _, tc := range []struct {
		target        string
		withoutAsking bool
		callerScope   models.ContextScope
		asks          bool
	}{
		{target: own},
		{target: own, callerScope: models.ContextScopeSandbox},
		{target: open},
		{target: open, withoutAsking: true},
		{target: sandboxed, asks: true},
		{target: sandboxed, withoutAsking: true},
		{target: unreadable, asks: true},
		{target: unreadable, withoutAsking: true},
	} {
		for _, attended := range []bool{true, false} {
			for _, f := range relayPostFixtures(t) {
				name := f.tool + "/" + tc.target
				if tc.callerScope == models.ContextScopeSandbox {
					name += "/sandboxed caller"
				}
				if tc.withoutAsking {
					name += "/switch on"
				}
				if !attended {
					name += "/unattended"
				}
				t.Run(name, func(t *testing.T) {
					h := newApprovalHarness(t, time.Minute)
					h.chatCtx.chat.ContextScope = tc.callerScope
					if !attended {
						h.chatCtx.promptJob = nil
					}
					thread := uuid.New()
					switch tc.target {
					case own:
						thread = h.chatCtx.chat.ID
					case sandboxed:
						f.chats.set(thread, models.ContextScopeSandbox)
					case open:
						f.chats.set(thread, models.ContextScopeAccount)
					}
					f.bind(thread, tc.withoutAsking)

					done := h.call(t, context.Background(), f.tool, toGeneral)
					if !tc.asks {
						o := wait(t, done)
						require.NoError(t, o.err)
						assert.Contains(t, o.out, "will be posted to #general on "+f.platform)
						assert.Equal(t, []uuid.UUID{f.bindingID}, f.posted())
						assert.Empty(t, h.prompts.created, "nobody is asked")
						return
					}
					if !attended {
						o := wait(t, done)
						require.Error(t, o.err)
						assert.ErrorContains(t, o.err, "#general on "+f.platform)
						assert.ErrorContains(t, o.err, "Agents may post here without asking")
						assert.Empty(t, f.posted())
						assert.Empty(t, h.prompts.created)
						return
					}
					p := nextPrompt(t, h.prompts)
					assert.Equal(t, models.AgentPromptSourceToolApproval, p.Source)
					assert.Equal(t, f.tool, p.Payload.ToolName)
					assert.Equal(t, "Post this reply to #general on "+f.platform, p.Payload.Title)
					assert.Contains(t, p.Payload.Message, "exactly as it is written")
					assert.Empty(t, f.posted(), "nothing is marked before the answer")
					h.answer(t, p, models.AgentPromptResponse{Action: models.AgentPromptAccept, Note: "keep it short"})
					o := wait(t, done)
					require.NoError(t, o.err)
					assert.Contains(t, o.out, "will be posted to #general on "+f.platform)
					assert.Contains(t, o.out, "keep it short")
					assert.Equal(t, []uuid.UUID{f.bindingID}, f.posted())
				})
			}
		}
	}
}

func TestRelayPost_DeclinedPostsNothingAndIsReplayedAsNotPosted(t *testing.T) {
	for _, f := range relayPostFixtures(t) {
		h := newApprovalHarness(t, time.Minute)
		thread := uuid.New()
		f.chats.set(thread, models.ContextScopeSandbox)
		f.bind(thread, false)
		done := h.call(t, context.Background(), f.tool, toGeneral)
		h.answer(t, nextPrompt(t, h.prompts), models.AgentPromptResponse{Action: models.AgentPromptDecline})
		o := wait(t, done)
		require.NoError(t, o.err)
		assert.Empty(t, f.posted())
		res := decode(t, o.out)
		assert.Equal(t, false, res["approved"])
		assert.Contains(t, res["instruction"], "will not be posted to #general on "+f.platform)
		assert.NotContains(t, res["instruction"], "nothing was changed")

		replay, ok := relayPostReplay(&models.ToolCall{ToolName: f.tool, ToolInput: `{"channel":"#general"}`, ToolOutput: o.out})
		require.True(t, ok)
		assert.Contains(t, replay, "did not approve")
		assert.NotContains(t, replay, "marked the reply")
	}
}

// The approval is for the channel as it was shown: one disconnected, or moved to another thread,
// while the card waited is not posted to.
func TestRelayPost_ApprovalDoesNotCarryOverToAChangedChannel(t *testing.T) {
	for _, f := range relayPostFixtures(t) {
		for name, change := range map[string]func(){
			"disconnected": f.unbind,
			"moved":        func() { f.bind(uuid.New(), false) },
		} {
			t.Run(f.tool+"/"+name, func(t *testing.T) {
				h := newApprovalHarness(t, time.Minute)
				thread := uuid.New()
				f.chats.set(thread, models.ContextScopeSandbox)
				f.bind(thread, false)
				done := h.call(t, context.Background(), f.tool, toGeneral)
				p := nextPrompt(t, h.prompts)
				change()
				h.answer(t, p, models.AgentPromptResponse{Action: models.AgentPromptAccept})
				o := wait(t, done)
				require.Error(t, o.err)
				assert.Empty(t, f.posted())
			})
		}
	}
}

// channelsRead is a *ChannelsFor lookup that must not fail.
func channelsRead[B any](channels []B, err error) []B {
	if err != nil {
		panic(err)
	}
	return channels
}

// A failed read of the channels is reported as one, before the approval card and after it: "no
// connected channels" would have the agent tell the owner their connection is gone.
func TestRelayPost_AFailedReadIsNotNoChannels(t *testing.T) {
	check := func(t *testing.T, err error) {
		t.Helper()
		require.ErrorContains(t, err, "try again")
		assert.NotContains(t, err.Error(), "no connected")
		assert.NotContains(t, err.Error(), "connection refused", "the database's error is for the log")
	}
	for _, f := range relayPostFixtures(t) {
		t.Run(f.tool, func(t *testing.T) {
			h := newApprovalHarness(t, time.Minute)
			f.bind(uuid.New(), false)
			f.failReads(errors.New("connection refused"))
			check(t, wait(t, h.call(t, context.Background(), f.tool, toGeneral)).err)
			assert.Empty(t, h.prompts.created)

			f.failReads(nil)
			done := h.call(t, context.Background(), f.tool, toGeneral)
			prompt := nextPrompt(t, h.prompts)
			f.failReads(errors.New("connection refused"))
			h.answer(t, prompt, models.AgentPromptResponse{Action: models.AgentPromptAccept})
			check(t, wait(t, done).err)
			assert.Empty(t, f.posted())
		})
	}
}

func TestRelayPost_UnknownChannelAsksNobody(t *testing.T) {
	for _, f := range relayPostFixtures(t) {
		h := newApprovalHarness(t, time.Minute)
		f.bind(uuid.New(), false)
		o := wait(t, h.call(t, context.Background(), f.tool, map[string]any{"channel": "#nope"}))
		assert.ErrorContains(t, o.err, "unknown channel")
		assert.Empty(t, h.prompts.created)
	}
}

// A job is still offered the tool where the channel needs approval: the refusal is what tells it,
// and so the person reading the run, which channel to allow.
func TestRelayPost_StaysOfferedWithoutAHuman(t *testing.T) {
	fixtures := relayPostFixtures(t)
	h := newApprovalHarness(t, time.Minute)
	h.chatCtx.chat.ToolsEnabled = true
	h.chatCtx.promptJob = nil
	offered := func() map[string]struct{} {
		policy := h.a.buildTurnToolPolicy(context.Background(), h.chatCtx, h.chatCtx.userID, &models.ChatMessage{})
		return policy.offeredAgentToolNames()
	}
	for _, f := range fixtures {
		assert.NotContains(t, offered(), f.tool, "no channel, no tool")
		f.bind(uuid.New(), false)
		assert.Contains(t, offered(), f.tool)
	}
}

// The Tools tab lists a post_to_* tool only in a thread whose personality has a channel, and keeps
// listing it once switched off, so it can be switched back on.
func TestRelayPostToolsMeta_OnlyWhereThereIsAChannel(t *testing.T) {
	fixtures := relayPostFixtures(t)
	a := &Agent{}
	chat := testChat()
	names := func() []string {
		var out []string
		for _, m := range a.relayPostToolsMeta(context.Background(), chat) {
			assert.NotEmpty(t, m.Description)
			assert.Equal(t, string(tools.ToolGroupActivities), m.Group)
			out = append(out, m.Name)
		}
		return out
	}
	assert.Empty(t, names())
	var want []string
	for _, f := range fixtures {
		f.bind(uuid.New(), false)
		want = append(want, f.tool)
		assert.ElementsMatch(t, want, names())
	}
	chat.DisabledTools = want
	assert.ElementsMatch(t, want, names())
	for _, m := range GetAvailableTools(context.Background(), true) {
		assert.NotContains(t, want, m.Name, "not listed for every thread")
	}
}
