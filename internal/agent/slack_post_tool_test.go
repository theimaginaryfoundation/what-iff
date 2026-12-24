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

type fakeSlackToolStore struct {
	listErr  error // the channels cannot be read
	bindings []models.SlackBinding
	pending  []uuid.UUID
	external bool // the chat is another relay's thread
	fakeRelayChats
}

func (f *fakeSlackToolStore) IsExternalRelayChat(_ context.Context, _, chatID uuid.UUID) (bool, error) {
	for _, b := range f.bindings {
		if b.ChatID == chatID {
			return true, nil
		}
	}
	return f.external, nil
}

func (f *fakeSlackToolStore) ListSlackBindingsForPersonality(context.Context, uuid.UUID, uuid.UUID) ([]models.SlackBinding, error) {
	return f.bindings, f.listErr
}

func (f *fakeSlackToolStore) SetSlackPendingPost(_ context.Context, _, bindingID, _ uuid.UUID, src models.SlackPendingPostSource) error {
	if src != models.SlackPostFromTool {
		panic("wrong source")
	}
	f.pending = append(f.pending, bindingID)
	return nil
}

func withSlackToolStore(t *testing.T, s slackToolStore) {
	t.Helper()
	orig := slackToolStoreFor
	slackToolStoreFor = func(*Agent) slackToolStore { return s }
	t.Cleanup(func() { slackToolStoreFor = orig })
	allowSlack(t, true)
}

// allowSlack switches the relay on or off for the test.
func allowSlack(t *testing.T, ok bool) {
	t.Helper()
	orig := slackRelayOn
	slackRelayOn = func() bool { return ok }
	t.Cleanup(func() { slackRelayOn = orig })
}

func slackBinding(team, channel string) models.SlackBinding {
	return models.SlackBinding{ID: uuid.New(), ChatID: uuid.New(), TeamName: team, ChannelName: channel, ChannelID: "id-" + channel, Status: models.SlackBindingActive}
}

func TestSlackToolIsInTheCatalogAndNeedsChannels(t *testing.T) {
	allowSlack(t, true)
	names := map[string]bool{}
	for _, d := range tools.AdditionalFunctionToolCatalog() {
		names[d.Spec.Name] = true
	}
	assert.True(t, names[slackPostToolName])
	assert.True(t, names[discordPostToolName], "both relays' tools are registered")
	assert.True(t, tools.ToolRequiresApproval(slackPostToolName), "its calls run through the approval gate")

	store := &fakeSlackToolStore{}
	withSlackToolStore(t, store)
	chat := testChat()
	assert.True(t, additionalDisabledToolsForChat(&Agent{}, chat)[slackPostToolName])
	store.bindings = []models.SlackBinding{slackBinding("Acme", "general")}
	assert.False(t, additionalDisabledToolsForChat(&Agent{}, chat)[slackPostToolName])
	store.bindings[0].Status = models.SlackBindingBroken
	assert.True(t, additionalDisabledToolsForChat(&Agent{}, chat)[slackPostToolName], "broken bindings are not offered")
}

func TestSlackToolIsOffWhereTheRelayIsOff(t *testing.T) {
	store := &fakeSlackToolStore{bindings: []models.SlackBinding{slackBinding("Acme", "general")}}
	withSlackToolStore(t, store)
	chat := testChat()
	assert.False(t, additionalDisabledToolsForChat(&Agent{}, chat)[slackPostToolName])

	allowSlack(t, false)
	assert.True(t, additionalDisabledToolsForChat(&Agent{}, chat)[slackPostToolName], "with the relay off there is no Slack tool")
	for _, d := range tools.AdditionalFunctionToolCatalog() {
		assert.NotEqual(t, slackPostToolName, d.Spec.Name, "with the relay off the tool is not listed for anyone")
	}
}

// A Buzz or Discord relay thread the owner left unsandboxed still reaches none of the
// persona's Slack channels.
func TestAnotherRelaysThreadReachesNoSlackChannels(t *testing.T) {
	allowSlack(t, true)
	chat := testChat()
	chat.ContextScope = models.ContextScopeAccount
	store := &fakeSlackToolStore{bindings: []models.SlackBinding{slackBinding("Acme", "general")}, external: true}
	assert.Empty(t, channelsRead(slackChannelsFor(context.Background(), store, chat)))
	store.external = false
	assert.Len(t, channelsRead(slackChannelsFor(context.Background(), store, chat)), 1, "an ordinary chat reaches them all")
}

func TestSlackPostMarksTheChosenChannel(t *testing.T) {
	allowSlack(t, true)
	gen, ops := slackBinding("Acme", "general"), slackBinding("Acme", "ops")
	store := &fakeSlackToolStore{bindings: []models.SlackBinding{gen, ops}}
	chat := testChat()
	for _, arg := range []string{`{"channel":"#ops"}`, `{"channel":"ops"}`, `{"channel":"Acme/#ops"}`, `{"channel":"id-ops"}`} {
		store.pending = nil
		out, err := slackPost(context.Background(), store, chat, []byte(arg))
		require.NoError(t, err, arg)
		assert.Equal(t, []uuid.UUID{ops.ID}, store.pending, arg)
		assert.Contains(t, out, "#ops on Slack")
		assert.Contains(t, out, "call post_to_slack again")
	}
	_, err := slackPost(context.Background(), store, chat, []byte(`{"channel":"#nope"}`))
	assert.ErrorContains(t, err, "use one of: #general, #ops")
	_, err = slackPost(context.Background(), store, chat, []byte(`{}`))
	assert.Error(t, err)
}

func TestSlackSameNamedChannelsAreQualifiedByWorkspace(t *testing.T) {
	allowSlack(t, true)
	a, b := slackBinding("Acme", "general"), slackBinding("Globex", "general")
	store := &fakeSlackToolStore{bindings: []models.SlackBinding{a, b}}
	chat := testChat()
	_, err := slackPost(context.Background(), store, chat, []byte(`{"channel":"#general"}`))
	assert.ErrorContains(t, err, "Acme/#general, Globex/#general")
	_, err = slackPost(context.Background(), store, chat, []byte(`{"channel":"Globex/#general"}`))
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{b.ID}, store.pending)
}

func TestSlackSandboxedOrRelayThreadsReachOnlyTheirOwnChannel(t *testing.T) {
	allowSlack(t, true)
	chat := testChat()
	own, other := slackBinding("Acme", "general"), slackBinding("Acme", "secret-plans")
	own.ChatID = chat.ID
	store := &fakeSlackToolStore{bindings: []models.SlackBinding{own, other}}
	got := channelsRead(slackChannelsFor(context.Background(), store, chat))
	require.Len(t, got, 1, "a relay thread reaches only its own channel")
	assert.Equal(t, own.ID, got[0].ID)

	ctx := slackDeveloperContext(got, chat, true)
	assert.NotContains(t, ctx, "secret-plans", "the owner's other channels are never named")
	assert.Contains(t, ctx, `"name (Slack, #channel): text"`)

	sandboxed := testChat()
	sandboxed.ContextScope = models.ContextScopeSandbox
	assert.Empty(t, channelsRead(slackChannelsFor(context.Background(), store, sandboxed)), "a sandboxed chat that is not a relay thread reaches none")

	_, err := slackPost(context.Background(), store, chat, []byte(`{"channel":"#secret-plans"}`))
	assert.Error(t, err)
	assert.Empty(t, store.pending)
}

// slackPost resolves the channel and marks the reply, without the approval gate (tested in
// relay_post_approval_test.go).
func slackPost(ctx context.Context, store slackToolStore, chat *models.Chat, input []byte) (string, error) {
	target, err := resolveSlackPost(ctx, store, chat, input)
	if err != nil {
		return "", err
	}
	return target.post(ctx)
}
