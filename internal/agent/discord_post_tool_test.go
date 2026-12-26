package agent

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

type fakeDiscordToolStore struct {
	listErr  error // the channels cannot be read
	bindings []models.DiscordBinding
	pending  []uuid.UUID
	external bool // the chat is another relay's thread
	peers    []models.DiscordMentionable
	fakeRelayChats
}

func (f *fakeDiscordToolStore) DiscordPeerBots(context.Context, uuid.UUID) ([]models.DiscordMentionable, error) {
	return f.peers, nil
}

func (f *fakeDiscordToolStore) IsExternalRelayChat(_ context.Context, _, chatID uuid.UUID) (bool, error) {
	for _, b := range f.bindings {
		if b.ChatID == chatID {
			return true, nil
		}
	}
	return f.external, nil
}

func (f *fakeDiscordToolStore) ListDiscordBindingsForPersonality(context.Context, uuid.UUID, uuid.UUID) ([]models.DiscordBinding, error) {
	return f.bindings, f.listErr
}

func (f *fakeDiscordToolStore) SetDiscordPendingPost(_ context.Context, _, bindingID, _ uuid.UUID, src models.DiscordPendingPostSource) error {
	if src != models.DiscordPostFromTool {
		panic("wrong source")
	}
	f.pending = append(f.pending, bindingID)
	return nil
}

func withDiscordToolStore(t *testing.T, s discordToolStore) {
	t.Helper()
	orig := discordToolStoreFor
	discordToolStoreFor = func(*Agent) discordToolStore { return s }
	t.Cleanup(func() { discordToolStoreFor = orig })
}

func binding(guild, channel string) models.DiscordBinding {
	return models.DiscordBinding{ID: uuid.New(), ChatID: uuid.New(), GuildName: guild, ChannelName: channel, ChannelID: "id-" + channel, Status: models.DiscordBindingActive}
}

func testChat() *models.Chat {
	return &models.Chat{ID: uuid.New(), UserID: uuid.New(), PersonalityID: uuid.New()}
}

func TestDiscordToolIsInTheCatalog(t *testing.T) {
	names := map[string]bool{}
	for _, d := range tools.AdditionalFunctionToolCatalog() {
		names[d.Spec.Name] = true
	}
	assert.True(t, names[discordPostToolName])
	assert.True(t, tools.ToolRequiresApproval(discordPostToolName), "its calls run through the approval gate")
}

func TestDiscordToolIsDisabledWithoutChannels(t *testing.T) {
	store := &fakeDiscordToolStore{}
	withDiscordToolStore(t, store)
	chat := testChat()

	assert.True(t, additionalDisabledToolsForChat(&Agent{}, chat)[discordPostToolName])

	store.bindings = []models.DiscordBinding{binding("Home", "general")}
	assert.False(t, additionalDisabledToolsForChat(&Agent{}, chat)[discordPostToolName])

	store.bindings[0].Status = models.DiscordBindingBroken
	assert.True(t, additionalDisabledToolsForChat(&Agent{}, chat)[discordPostToolName], "broken bindings are not offered")
}

func TestDiscordPostMarksTheChosenChannel(t *testing.T) {
	gen, ops := binding("Home", "general"), binding("Home", "ops")
	store := &fakeDiscordToolStore{bindings: []models.DiscordBinding{gen, ops}}
	chat := testChat()

	for _, arg := range []string{`{"channel":"#ops"}`, `{"channel":"ops"}`, `{"channel":"Home/#ops"}`, `{"channel":" #OPS "}`} {
		store.pending = nil
		out, err := discordPost(context.Background(), store, chat, []byte(arg))
		require.NoError(t, err, arg)
		assert.Equal(t, []uuid.UUID{ops.ID}, store.pending, arg)
		assert.Contains(t, out, "#ops")
		// The result names the one reply it covers (#389).
		assert.Contains(t, out, "This covers only this one reply")
		assert.Contains(t, out, "call post_to_discord again")
	}
}

func TestDiscordPostRejectsUnknownAndAmbiguousChannels(t *testing.T) {
	a, b := binding("Home", "general"), binding("Work", "general")
	store := &fakeDiscordToolStore{bindings: []models.DiscordBinding{a, b}}
	chat := testChat()

	_, err := discordPost(context.Background(), store, chat, []byte(`{"channel":"#random"}`))
	assert.ErrorContains(t, err, "Home/#general, Work/#general")

	_, err = discordPost(context.Background(), store, chat, []byte(`{"channel":"#general"}`))
	assert.ErrorContains(t, err, "more than one")

	_, err = discordPost(context.Background(), store, chat, []byte(`{"channel":"Work/#general"}`))
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{b.ID}, store.pending)

	_, err = discordPost(context.Background(), store, chat, []byte(`{}`))
	assert.Error(t, err)
}

func TestDiscordDeveloperContextListsChannelsAndExplainsTheRelayThread(t *testing.T) {
	chat := testChat()
	gen := binding("Home", "general")
	gen.ChatID = chat.ID

	ctx := discordDeveloperContext([]models.DiscordBinding{gen, binding("Home", "ops")}, chat, true)
	assert.Contains(t, ctx, "#general (in Home), #ops (in Home)")
	assert.Contains(t, ctx, "This thread is the relay for #general")

	assert.Empty(t, discordDeveloperContext(nil, chat, true))
	other := discordDeveloperContext([]models.DiscordBinding{binding("Home", "ops")}, chat, true)
	assert.NotContains(t, other, "This thread is the relay")
}

func TestTheOwnersDMsAreNamedAndExplainedAsPrivate(t *testing.T) {
	chat := testChat()
	dm := models.DiscordBinding{ID: uuid.New(), ChatID: chat.ID, Kind: models.DiscordBindingDM, ChannelID: "1180000000000000003", Status: models.DiscordBindingActive}

	ctx := discordDeveloperContext([]models.DiscordBinding{binding("Home", "general"), dm}, chat, true)
	assert.Contains(t, ctx, "#general (in Home), DMs with your owner")
	assert.Contains(t, ctx, "This thread is your private Discord DM with your owner")
	assert.Contains(t, ctx, `"name (Discord DM): text"`)
	assert.NotContains(t, ctx, "1180000000000000003", "a DM is never named by its id")
	assert.NotContains(t, ctx, "where other people can read them")

	store := &fakeDiscordToolStore{bindings: []models.DiscordBinding{dm}}
	_, err := discordPost(context.Background(), store, testChat(), []byte(`{"channel":"DMs with your owner"}`))
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{dm.ID}, store.pending)
}

// --- sandboxed threads reach only their own bound channel ---

func sandboxedChat() *models.Chat {
	c := testChat()
	c.ContextScope = models.ContextScopeSandbox
	return c
}

func TestASandboxedThreadCanPostOnlyToItsOwnChannel(t *testing.T) {
	chat := sandboxedChat()
	own, other := binding("Home", "general"), binding("Work", "secret-ops")
	own.ChatID = chat.ID
	store := &fakeDiscordToolStore{bindings: []models.DiscordBinding{own, other}}

	out, err := discordPost(context.Background(), store, chat, []byte(`{"channel":"#general"}`))
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{own.ID}, store.pending)
	assert.Contains(t, out, "#general")

	for _, arg := range []string{`{"channel":"#secret-ops"}`, `{"channel":"Work/#secret-ops"}`, `{"channel":"id-secret-ops"}`, `{"channel":"#nope"}`} {
		store.pending = nil
		_, err := discordPost(context.Background(), store, chat, []byte(arg))
		require.Error(t, err, arg)
		assert.Contains(t, err.Error(), "sandboxed thread", arg)
		assert.Contains(t, err.Error(), "own Discord channel", arg)
		assert.NotContains(t, err.Error(), "secret-ops)", "the other channel is not listed back")
		assert.Empty(t, store.pending, arg)
	}
}

func TestASandboxedThreadDoesNotLearnOtherChannelNames(t *testing.T) {
	chat := sandboxedChat()
	own, other := binding("Home", "general"), binding("Work", "secret-ops")
	own.ChatID = chat.ID
	store := &fakeDiscordToolStore{bindings: []models.DiscordBinding{own, other}}
	withDiscordToolStore(t, store)

	got := channelsRead(discordChannelsFor(context.Background(), store, chat))
	require.Len(t, got, 1)
	assert.Equal(t, own.ID, got[0].ID)

	dev := discordDeveloperContext(got, chat, true)
	assert.NotContains(t, dev, "secret-ops")
	assert.NotContains(t, dev, "Work")
}

func TestASandboxedThreadWithNoChannelOfItsOwnHasNoPostTool(t *testing.T) {
	chat := sandboxedChat()
	store := &fakeDiscordToolStore{bindings: []models.DiscordBinding{binding("Home", "general")}}
	withDiscordToolStore(t, store)

	assert.True(t, additionalDisabledToolsForChat(&Agent{}, chat)[discordPostToolName])
	_, err := discordPost(context.Background(), store, chat, []byte(`{"channel":"#general"}`))
	assert.Error(t, err)
	assert.Empty(t, store.pending)
}

// An ordinary chat (the owner's own) keeps the persona-wide reach: that is the
// feature. Pinned so a change to it is deliberate.
func TestAnOrdinaryChatStillReachesEveryChannelOfThePersona(t *testing.T) {
	chat := testChat()
	a, b := binding("Home", "general"), binding("Work", "ops")
	store := &fakeDiscordToolStore{bindings: []models.DiscordBinding{a, b}}
	_, err := discordPost(context.Background(), store, chat, []byte(`{"channel":"Work/#ops"}`))
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{b.ID}, store.pending)
}

func TestDeveloperContextOmitsChannelsWhenTheToolIsOff(t *testing.T) {
	chat := testChat()
	gen := binding("Home", "general")
	gen.ChatID = chat.ID
	ctx := discordDeveloperContext([]models.DiscordBinding{gen}, chat, false)
	assert.NotContains(t, ctx, "post_to_discord")
	assert.Contains(t, ctx, "This thread is the relay for #general")
	assert.False(t, discordToolAvailable(&models.Chat{ToolsEnabled: true, DisabledTools: []string{discordPostToolName}}))
	assert.False(t, discordToolAvailable(&models.Chat{}))
	assert.True(t, discordToolAvailable(&models.Chat{ToolsEnabled: true}))
}

// A relay thread is driven by people outside the account even when the owner switched the sandbox off, so it
// reaches only its own channel, like a sandboxed chat.
func TestABoundThreadReachesOnlyItsOwnChannelSandboxedOrNot(t *testing.T) {
	chat := testChat() // not sandboxed
	own, other := binding("Home", "general"), binding("Work", "secret-ops")
	own.ChatID = chat.ID
	store := &fakeDiscordToolStore{bindings: []models.DiscordBinding{own, other}}
	got := channelsRead(discordChannelsFor(context.Background(), store, chat))
	require.Len(t, got, 1)
	assert.Equal(t, own.ID, got[0].ID)
}

// what-iff#353: a channel is offered under its current (renamed, often decorated) name, and the
// model names it loosely; the tool accepts the current name however it is written.
func TestDiscordPostAcceptsTheCurrentNameLoosely(t *testing.T) {
	renamed := binding("Home", "🤖・agent-speakeasy")
	gen := binding("Home", "general")
	store := &fakeDiscordToolStore{bindings: []models.DiscordBinding{renamed, gen}}
	chat := testChat()

	for _, arg := range []string{
		`{"channel":"#🤖・agent-speakeasy"}`,
		`{"channel":"agent-speakeasy"}`,
		`{"channel":"#agent-speakeasy"}`,
		`{"channel":"Agent Speakeasy"}`,
		`{"channel":"home/agent speakeasy"}`,
	} {
		store.pending = nil
		_, err := discordPost(context.Background(), store, chat, []byte(arg))
		require.NoError(t, err, arg)
		assert.Equal(t, []uuid.UUID{renamed.ID}, store.pending, arg)
	}
}

// A name from before the rename is refused with the current names and why, and loose matching
// never makes two channels one.
func TestDiscordPostLooseMatchingStaysUnambiguous(t *testing.T) {
	a, b := binding("Home", "agent-lounge"), binding("Home", "agent_lounge")
	store := &fakeDiscordToolStore{bindings: []models.DiscordBinding{binding("Home", "agent-speakeasy")}}
	chat := testChat()

	_, err := discordPost(context.Background(), store, chat, []byte(`{"channel":"#agent-lounge"}`))
	require.Error(t, err)
	assert.ErrorContains(t, err, "#agent-speakeasy")
	assert.ErrorContains(t, err, "renamed")
	assert.Empty(t, store.pending)

	store.bindings = []models.DiscordBinding{a, b}
	_, err = discordPost(context.Background(), store, chat, []byte(`{"channel":"Agent Lounge"}`))
	assert.ErrorContains(t, err, "more than one")
	_, err = discordPost(context.Background(), store, chat, []byte(`{"channel":"#agent_lounge"}`))
	require.NoError(t, err, "an exact name still picks one of them")
	assert.Equal(t, []uuid.UUID{b.ID}, store.pending)

	_, err = discordPost(context.Background(), store, chat, []byte(`{"channel":"#・"}`))
	assert.ErrorContains(t, err, "unknown channel", "a name with no letters or digits matches nothing")
}

func TestLooseChannel(t *testing.T) {
	assert.Equal(t, "agentspeakeasy", looseChannel("#🤖・Agent-Speakeasy"))
	assert.Equal(t, "café2", looseChannel(" Café 2 "))
	assert.Equal(t, "", looseChannel("・🤖"))
}

func TestDiscordTaggingContextIsForTheRelayThreadOnly(t *testing.T) {
	chat := testChat()
	relay := binding("Home", "general")
	relay.ChatID = chat.ID
	store := &fakeDiscordToolStore{peers: []models.DiscordMentionable{{UserID: "9", Name: "Mag(pie)", Bot: true}}}
	ctx := context.Background()

	assert.Empty(t, discordTaggingContext(ctx, store, []models.DiscordBinding{binding("Home", "ops")}, chat), "an ordinary thread cannot tag")

	people := discordTaggingContext(ctx, store, []models.DiscordBinding{relay}, chat)
	assert.Contains(t, people, "at most 3 per reply")
	assert.Contains(t, people, "You cannot notify other bots")
	assert.NotContains(t, people, "Mag")

	relay.AnswerAgents = true
	bots := discordTaggingContext(ctx, store, []models.DiscordBinding{relay}, chat)
	assert.Contains(t, bots, `Bots in that channel you can tag: "@Mag pie".`, "names are cleaned")

	relay.Kind = models.DiscordBindingDM
	assert.Empty(t, discordTaggingContext(ctx, store, []models.DiscordBinding{relay}, chat), "a DM has nobody else to tag")
}

// discordPost resolves the channel and marks the reply, without the approval gate (tested in
// relay_post_approval_test.go).
func discordPost(ctx context.Context, store discordToolStore, chat *models.Chat, input []byte) (string, error) {
	target, err := resolveDiscordPost(ctx, store, chat, input)
	if err != nil {
		return "", err
	}
	return target.post(ctx)
}
