package datastore_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/buzzbinding"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/ent/discordbinding"
	"github.com/theimaginaryfoundation/what-iff/ent/slackbinding"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore/sqlitetest"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// groupWorld is an account with two personalities, for the folder and shared-sandbox tests.
type groupWorld struct {
	t                *testing.T
	ctx              context.Context
	db               *ent.Client
	ds               *datastore.Datastore
	user             uuid.UUID
	ada, bo          uuid.UUID
	folder, sandbox  *models.ChatGroup
	strangersSandbox *models.ChatGroup
}

func newGroupWorld(t *testing.T) *groupWorld {
	t.Helper()
	db, ds := sqlitetest.Open(t, zap.NewNop())
	w := &groupWorld{t: t, ctx: context.Background(), db: db, ds: ds}
	model := db.Model.Create().SetName("chat-model").SetDisplayName("Chat").SetDescription("").SaveX(w.ctx)
	person := func(name string) uuid.UUID {
		u := db.User.Create().SetUsername(name).SetEmail(name + "@example.com").SetPasswordHash("x").SaveX(w.ctx)
		db.UserPreference.Create().SetUser(u).SetModel(model).SaveX(w.ctx)
		return u.ID
	}
	w.user = person("robin")
	w.ada = db.Personality.Create().SetUserID(w.user).SetName("Ada").SetSystemPrompt("p").SetScratchpad("everywhere").SaveX(w.ctx).ID
	w.bo = db.Personality.Create().SetUserID(w.user).SetName("Bo").SetSystemPrompt("p").SaveX(w.ctx).ID
	w.folder = w.group(w.user, "Garden", models.ContextScopeAccount)
	w.sandbox = w.group(w.user, "Play test", models.ContextScopeSandbox)
	w.strangersSandbox = w.group(person("sam"), "Theirs", models.ContextScopeSandbox)
	return w
}

func (w *groupWorld) group(owner uuid.UUID, name string, scope models.ContextScope) *models.ChatGroup {
	w.t.Helper()
	g, err := w.ds.CreateChatGroup(w.ctx, owner, models.ChatGroup{Name: name, ContextScope: scope})
	require.NoError(w.t, err)
	return g
}

func (w *groupWorld) rename(g *models.ChatGroup, name string) (*models.ChatGroup, error) {
	return w.ds.UpdateChatGroup(w.ctx, w.user, g.ID, models.ChatGroupPatch{Name: &name})
}

// chat makes a chat for personality in group (nil for none), asking for scope ("" for none).
func (w *groupWorld) chat(personality uuid.UUID, group *models.ChatGroup, scope models.ContextScope) (*models.Chat, error) {
	c := models.Chat{Name: "Thread", PersonalityID: personality, ContextScope: scope}
	if group != nil {
		c.GroupID = &group.ID
	}
	return w.ds.CreateChat(w.ctx, w.user, c)
}

func (w *groupWorld) mustChat(personality uuid.UUID, group *models.ChatGroup, scope models.ContextScope) *models.Chat {
	w.t.Helper()
	c, err := w.chat(personality, group, scope)
	require.NoError(w.t, err)
	return c
}

// read loads the chat as a turn does.
func (w *groupWorld) read(id uuid.UUID) *models.Chat {
	w.t.Helper()
	c, err := w.ds.GetChat(w.ctx, w.user, id)
	require.NoError(w.t, err)
	return c
}

// move asks for the chat to go to group, nil for out of the one it is in.
func (w *groupWorld) move(id uuid.UUID, group *models.ChatGroup) error {
	c := *w.read(id)
	c.SetGroup, c.GroupID = true, nil
	if group != nil {
		c.GroupID = &group.ID
	}
	_, err := w.ds.UpdateChat(w.ctx, w.user, c)
	return err
}

func (w *groupWorld) note(c *models.Chat, note string) {
	w.t.Helper()
	_, err := w.ds.AppendSandboxScratchpad(w.ctx, w.user, c.ID, c.PersonalityID, note, 0)
	require.NoError(w.t, err)
}

func TestChatGroup_Lifecycle(t *testing.T) {
	w := newGroupWorld(t)
	w.mustChat(w.ada, w.folder, "")
	w.mustChat(w.ada, w.folder, "")
	w.mustChat(w.ada, nil, "")
	archived, filed := true, *w.mustChat(w.ada, w.folder, "")
	filed.Archived = &archived
	_, err := w.ds.UpdateChat(w.ctx, w.user, filed)
	require.NoError(t, err)

	groups, err := w.ds.ListChatGroups(w.ctx, w.user)
	require.NoError(t, err)
	require.Len(t, groups, 2, "only the account's own")
	require.Equal(t, "Garden", groups[0].Name)
	require.Equal(t, models.ChatGroupCounts{ThreadCount: 2, ArchivedCount: 1}, groups[0].ChatGroupCounts)
	require.Equal(t, models.ContextScopeAccount, groups[0].ContextScope)
	require.Equal(t, "Play test", groups[1].Name)
	require.Zero(t, groups[1].ChatGroupCounts)
	require.Equal(t, models.ContextScopeSandbox, groups[1].ContextScope)

	renamed, err := w.rename(w.folder, "  Allotment ")
	require.NoError(t, err)
	require.Equal(t, "Allotment", renamed.Name)
	require.Equal(t, groups[0].ChatGroupCounts, renamed.ChatGroupCounts)

	for _, name := range []string{"", "  ", strings.Repeat("é", models.MaxChatGroupNameRunes+1)} {
		_, err = w.ds.CreateChatGroup(w.ctx, w.user, models.ChatGroup{Name: name})
		require.ErrorIs(t, err, datastore.ErrInvalidRequestBody, "%q", name)
		_, err = w.rename(w.folder, name)
		require.ErrorIs(t, err, datastore.ErrInvalidRequestBody, "%q", name)
	}
	_, err = w.ds.CreateChatGroup(w.ctx, w.user, models.ChatGroup{Name: "Odd", ContextScope: "vault"})
	require.ErrorIs(t, err, datastore.ErrInvalidRequestBody)

	// Another account's group is not there to rename, delete or put a thread in.
	_, err = w.rename(w.strangersSandbox, "Mine")
	require.ErrorIs(t, err, datastore.ErrChatGroupNotFound)
	require.ErrorIs(t, w.ds.DeleteChatGroup(w.ctx, w.user, w.strangersSandbox.ID), datastore.ErrChatGroupNotFound)
	_, err = w.chat(w.ada, w.strangersSandbox, "")
	require.ErrorIs(t, err, datastore.ErrChatGroupNotFound)
}

func TestChatGroup_Limit(t *testing.T) {
	w := newGroupWorld(t)
	rows := make([]*ent.ChatGroupCreate, 0, models.MaxChatGroupsPerUser)
	for range models.MaxChatGroupsPerUser - 2 {
		rows = append(rows, w.db.ChatGroup.Create().SetUserID(w.user).SetName("Folder"))
	}
	w.db.ChatGroup.CreateBulk(rows...).ExecX(w.ctx)
	_, err := w.ds.CreateChatGroup(w.ctx, w.user, models.ChatGroup{Name: "One too many"})
	require.ErrorIs(t, err, datastore.ErrChatGroupLimitExceeded)
}

func TestChatGroup_ThreadsMoveInAndOutOfFolders(t *testing.T) {
	w := newGroupWorld(t)
	other := w.group(w.user, "Kitchen", "")
	for name, scope := range map[string]models.ContextScope{"ordinary": "", "sandboxed on its own": models.ContextScopeSandbox} {
		t.Run(name, func(t *testing.T) {
			c := w.mustChat(w.ada, nil, scope)
			require.Nil(t, c.GroupID)
			require.NoError(t, w.move(c.ID, w.folder))
			require.NoError(t, w.move(c.ID, other))
			got := w.read(c.ID)
			require.Equal(t, other.ID, *got.GroupID)
			require.Equal(t, scope.OrDefault(), got.ContextScope, "a folder changes nothing a thread may read")
			require.False(t, got.SharesSandbox())

			// A save that doesn't mention the folder, from a copy read before the move, leaves it.
			stale := *c
			stale.Name = "Renamed"
			_, err := w.ds.UpdateChat(w.ctx, w.user, stale)
			require.NoError(t, err)
			require.Equal(t, other.ID, *w.read(c.ID).GroupID)

			require.NoError(t, w.move(c.ID, nil))
			require.Nil(t, w.read(c.ID).GroupID)
			require.ErrorIs(t, w.move(c.ID, w.strangersSandbox), datastore.ErrChatGroupNotFound)
			require.ErrorIs(t, w.move(c.ID, w.sandbox), datastore.ErrChatGroupSandboxJoin, "a thread gets into a shared sandbox only when it is made")
		})
	}
}

func TestChatGroup_ListFilter(t *testing.T) {
	w := newGroupWorld(t)
	in := w.mustChat(w.ada, w.folder, "")
	out := w.mustChat(w.ada, nil, "")
	list := func(f models.ChatFilters) []uuid.UUID {
		page, err := w.ds.ListChats(w.ctx, w.user, 1, 10, f)
		require.NoError(t, err)
		var ids []uuid.UUID
		for _, c := range page.Results {
			ids = append(ids, c.(*models.Chat).ID)
		}
		return ids
	}
	require.ElementsMatch(t, []uuid.UUID{in.ID, out.ID}, list(models.ChatFilters{}), "threads in folders are listed as before")
	require.Equal(t, []uuid.UUID{in.ID}, list(models.ChatFilters{GroupID: &w.folder.ID}))
	require.Equal(t, []uuid.UUID{out.ID}, list(models.ChatFilters{Ungrouped: true}))
	require.Empty(t, list(models.ChatFilters{GroupID: &w.strangersSandbox.ID}))
}

func TestSharedSandbox_ThreadIsSandboxedByBeingMadeThere(t *testing.T) {
	// The tools register themselves in the running server.
	models.RegisterSandboxDefaultDisabledTool("sandbox_test_tool")
	w := newGroupWorld(t)
	c := w.mustChat(w.ada, w.sandbox, "")
	alone := w.mustChat(w.ada, nil, models.ContextScopeSandbox)
	require.True(t, c.IsSandboxed())
	require.True(t, c.SharesSandbox())
	require.Equal(t, w.sandbox.ID, *c.GroupID)
	require.Equal(t, alone.DisabledTools, c.DisabledTools, "it starts with the same tools off as any sandboxed thread")
	require.NotEmpty(t, c.DisabledTools)

	_, err := w.chat(w.ada, w.sandbox, models.ContextScopeAccount)
	require.ErrorIs(t, err, datastore.ErrChatGroupScope)
	require.ErrorIs(t, w.move(c.ID, w.folder), datastore.ErrChatGroupSandboxLeave)
	require.ErrorIs(t, w.move(c.ID, nil), datastore.ErrChatGroupSandboxLeave)
	require.NoError(t, w.move(c.ID, w.sandbox), "where it already is")
}

func TestSharedSandbox_ThreadsShareOneScratchpadPerPersonality(t *testing.T) {
	w := newGroupWorld(t)
	first, second := w.mustChat(w.ada, w.sandbox, ""), w.mustChat(w.ada, w.sandbox, "")
	asBo := w.mustChat(w.bo, w.sandbox, "")
	elsewhere := w.mustChat(w.ada, w.group(w.user, "Another", models.ContextScopeSandbox), "")
	alone := w.mustChat(w.ada, w.folder, models.ContextScopeSandbox)

	w.note(first, "The dragon is called Ember.")
	w.note(second, "Ember likes tea.")
	w.note(asBo, "Bo's own.")
	w.note(alone, "Just me.")

	const shared = "The dragon is called Ember.\n\nEmber likes tea."
	require.Equal(t, shared, w.read(first.ID).Scratchpad)
	require.Equal(t, shared, w.read(second.ID).Scratchpad)
	require.Equal(t, "Bo's own.", w.read(asBo.ID).Scratchpad, "each personality keeps its own")
	require.Empty(t, w.read(elsewhere.ID).Scratchpad)
	require.Equal(t, "Just me.", w.read(alone.ID).Scratchpad, "a folder shares nothing")
	require.Equal(t, "everywhere", w.db.Personality.GetX(w.ctx, w.ada).Scratchpad, "nothing leaves the sandbox")

	shown, err := w.ds.GetChatContext(w.ctx, w.user, second.ID)
	require.NoError(t, err)
	require.Equal(t, shared, shown.ActiveScratchpad)

	require.NoError(t, w.ds.UpdateChatScratchpad(w.ctx, w.user, w.read(second.ID), "Edited by hand."))
	require.Equal(t, "Edited by hand.", w.read(first.ID).Scratchpad)
	require.NoError(t, w.ds.DeleteChat(w.ctx, w.user, second.ID))
	require.Equal(t, "Edited by hand.", w.read(first.ID).Scratchpad, "the notes outlive the thread that wrote them")
}

// Two threads condense the shared scratchpad from the same text: the second must not wipe out what
// the first made of it.
func TestSharedSandbox_CheckpointKeepsAnotherThreadsRewrite(t *testing.T) {
	w := newGroupWorld(t)
	first, second := w.mustChat(w.ada, w.sandbox, ""), w.mustChat(w.ada, w.sandbox, "")
	w.note(first, "base")
	saved, replaced, err := w.ds.RewriteChatScratchpad(w.ctx, w.user, w.read(first.ID), "base", "first's version")
	require.NoError(t, err)
	require.Equal(t, "first's version", saved)
	require.Equal(t, "base", replaced)
	saved, replaced, err = w.ds.RewriteChatScratchpad(w.ctx, w.user, w.read(second.ID), "base", "second's version")
	require.NoError(t, err)
	require.Equal(t, "first's version", saved, "it says what is stored")
	require.Equal(t, saved, replaced, "it changed nothing, so its checkpoint has nothing to undo")
	require.Equal(t, "first's version", w.read(first.ID).Scratchpad)

	// A note added meanwhile is kept, as anywhere.
	w.note(first, "late note")
	saved, replaced, err = w.ds.RewriteChatScratchpad(w.ctx, w.user, w.read(second.ID), "first's version", "third version")
	require.NoError(t, err)
	require.Equal(t, "third version\n\nlate note", saved)
	require.Equal(t, "first's version\n\nlate note", replaced, "undoing this checkpoint keeps the late note")
}

// Two threads write the first notes of a new shared sandbox at once: both stay, and undoing the later
// checkpoint takes away only its own.
func TestSharedSandbox_FirstCheckpointsAtOnce(t *testing.T) {
	w := newGroupWorld(t)
	first, second := w.mustChat(w.ada, w.sandbox, ""), w.mustChat(w.ada, w.sandbox, "")
	_, replaced, err := w.ds.RewriteChatScratchpad(w.ctx, w.user, w.read(first.ID), "", "first's notes")
	require.NoError(t, err)
	require.Empty(t, replaced)
	saved, replaced, err := w.ds.RewriteChatScratchpad(w.ctx, w.user, w.read(second.ID), "", "second's notes")
	require.NoError(t, err)
	require.Equal(t, "second's notes\n\nfirst's notes", saved)
	require.Equal(t, "first's notes", replaced)
}

// Saving while someone pauses after a space leaves the space at the end of the notes. That is no
// change by anyone else, for the next save or for a checkpoint.
func TestSharedSandbox_NotesEndingInASpace(t *testing.T) {
	w := newGroupWorld(t)
	chat := w.mustChat(w.ada, w.sandbox, "")
	for _, end := range []string{" ", "  \n", "\t"} {
		base := "The captain is" + end
		require.NoError(t, w.ds.UpdateSandboxScratchpad(w.ctx, w.user, chat.ID, w.ada, base))
		require.NoError(t, w.ds.EditSandboxScratchpad(w.ctx, w.user, chat.ID, w.ada, base, "The captain is a cat"+end))
		require.Equal(t, "The captain is a cat"+end, w.read(chat.ID).Scratchpad)

		saved, replaced, err := w.ds.RewriteChatScratchpad(w.ctx, w.user, w.read(chat.ID), "The captain is a cat"+end, "Captain: cat")
		require.NoError(t, err)
		require.Equal(t, "Captain: cat", saved)
		require.Equal(t, "The captain is a cat"+end, replaced)
	}
}

// Tying a channel to a shared sandbox's notes is not agreeing to hand it the account: once its chat
// has left the sandbox, the owner is asked again.
func TestLeavingASandboxWithdrawsChannelAcknowledgements(t *testing.T) {
	w := newGroupWorld(t)
	chat, other := w.mustChat(w.ada, w.sandbox, ""), w.mustChat(w.ada, w.sandbox, "")
	bot := w.db.DiscordBot.Create().SetOwnerID(w.user).SetPersonalityID(w.ada).SetApplicationID("A").SetBotUserID("B").SetToken("t").SaveX(w.ctx)
	app := w.db.SlackApp.Create().SetOwnerID(w.user).SetPersonalityID(w.ada).SetAppID("A").SetTeamID("T").SetBotUserID("B").
		SetBotToken("t").SetAppToken("t").SaveX(w.ctx)
	agent := w.db.BuzzAgent.Create().SetOwnerID(w.user).SetPersonalityID(w.ada).SetPubkey("p").SetSecretKey("s").SaveX(w.ctx)
	community := w.db.BuzzCommunity.Create().SetAgent(agent).SetRelayURL("wss://buzz.example").SaveX(w.ctx)
	for _, c := range []*models.Chat{chat, other} {
		channel := c.ID.String()
		w.db.DiscordBinding.Create().SetBot(bot).SetChatID(c.ID).SetChannelID(channel).SetAllowUnrestricted(true).SaveX(w.ctx)
		w.db.SlackBinding.Create().SetApp(app).SetChatID(c.ID).SetChannelID(channel).SetAllowUnrestricted(true).SaveX(w.ctx)
		w.db.BuzzBinding.Create().SetCommunity(community).SetChatID(c.ID).SetChannelID(channel).SetAllowUnrestricted(true).SaveX(w.ctx)
	}
	leave := func(c *models.Chat) {
		moved := *w.read(c.ID)
		moved.ContextScope, moved.SetContextScope = models.ContextScopeAccount, true
		_, err := w.ds.UpdateChat(w.ctx, w.user, moved)
		require.NoError(t, err)
	}
	acknowledged := func(c *models.Chat) []bool {
		return []bool{
			w.db.DiscordBinding.Query().Where(discordbinding.ChatID(c.ID)).OnlyX(w.ctx).AllowUnrestricted,
			w.db.SlackBinding.Query().Where(slackbinding.ChatID(c.ID)).OnlyX(w.ctx).AllowUnrestricted,
			w.db.BuzzBinding.Query().Where(buzzbinding.ChatID(c.ID)).OnlyX(w.ctx).AllowUnrestricted,
		}
	}
	leave(chat)
	require.Equal(t, []bool{false, false, false}, acknowledged(chat))
	require.Equal(t, []bool{true, true, true}, acknowledged(other), "the chat that stayed keeps its own")

	// Acknowledged for the account now, it stays so when the scope is only said again.
	w.db.DiscordBinding.Update().Where(discordbinding.ChatID(chat.ID)).SetAllowUnrestricted(true).ExecX(w.ctx)
	leave(chat)
	require.Equal(t, []bool{true, false, false}, acknowledged(chat))
}

// The scratchpad panel saves its whole text while the owner types. What another thread wrote since
// the panel read it must not go missing.
func TestSharedSandbox_AnEditByHandKeepsWhatItDidNotSee(t *testing.T) {
	w := newGroupWorld(t)
	open, other := w.mustChat(w.ada, w.sandbox, ""), w.mustChat(w.ada, w.sandbox, "")
	edit := func(base, edited string) error {
		return w.ds.EditSandboxScratchpad(w.ctx, w.user, open.ID, w.ada, base, edited)
	}
	require.NoError(t, edit("", "mine"))
	w.note(other, "theirs")
	require.NoError(t, edit("mine", "mine, longer"))
	require.Equal(t, "mine, longer\n\ntheirs", w.read(open.ID).Scratchpad)
	require.NoError(t, edit("mine, longer", "mine, even longer"), "typed on before the answer came")
	require.Equal(t, "mine, even longer\n\ntheirs", w.read(open.ID).Scratchpad)

	require.NoError(t, w.ds.UpdateSandboxScratchpad(w.ctx, w.user, other.ID, w.ada, "all new"))
	require.ErrorIs(t, edit("mine, even longer\n\ntheirs", "undoes it"), datastore.ErrScratchpadChanged)
	require.Equal(t, "all new", w.read(open.ID).Scratchpad)
	require.NoError(t, edit("something older", "all new"), "sent again after the answer got lost")
	require.ErrorIs(t, w.ds.EditSandboxScratchpad(w.ctx, w.user, w.mustChat(w.ada, nil, "").ID, w.ada, "", "x"), datastore.ErrChatNotSandboxed)
}

func TestSharedSandbox_LeavingKeepsTheNotesForTheOthers(t *testing.T) {
	w := newGroupWorld(t)
	leaver, stays := w.mustChat(w.ada, w.sandbox, ""), w.mustChat(w.ada, w.sandbox, "")
	w.note(leaver, "ours")

	leave := func(id uuid.UUID, change func(c *models.Chat)) (*models.Chat, error) {
		c := *w.read(id)
		c.SetContextScope, c.ContextScope = true, models.ContextScopeAccount
		if change != nil {
			change(&c)
		}
		return w.ds.UpdateChat(w.ctx, w.user, c)
	}
	left, err := leave(leaver.ID, nil)
	require.NoError(t, err)
	require.False(t, left.IsSandboxed())
	require.Nil(t, left.GroupID)
	require.Equal(t, "everywhere", w.read(leaver.ID).Scratchpad)
	require.Equal(t, "ours", w.read(stays.ID).Scratchpad)
	_, err = w.ds.AppendSandboxScratchpad(w.ctx, w.user, leaver.ID, w.ada, "back again", 0)
	require.ErrorIs(t, err, datastore.ErrChatNotSandboxed)

	// Out of the sandbox and into a folder in one go; but not out of it and still in it.
	_, err = leave(stays.ID, func(c *models.Chat) { c.SetGroup = true })
	require.ErrorIs(t, err, datastore.ErrChatGroupSandboxJoin)
	require.True(t, w.read(stays.ID).SharesSandbox())
	left, err = leave(stays.ID, func(c *models.Chat) { c.SetGroup, c.GroupID = true, &w.folder.ID })
	require.NoError(t, err)
	require.Equal(t, w.folder.ID, *left.GroupID)

	// A thread sandboxed on its own stays in its folder when it leaves the sandbox.
	alone := w.mustChat(w.ada, w.folder, models.ContextScopeSandbox)
	left, err = leave(alone.ID, nil)
	require.NoError(t, err)
	require.Equal(t, w.folder.ID, *left.GroupID)
}

func TestChatGroup_DeletingKeepsTheThreads(t *testing.T) {
	w := newGroupWorld(t)
	filed := w.mustChat(w.ada, w.folder, "")
	require.NoError(t, w.ds.DeleteChatGroup(w.ctx, w.user, w.folder.ID))
	require.Nil(t, w.read(filed.ID).GroupID)

	first, second := w.mustChat(w.ada, w.sandbox, ""), w.mustChat(w.bo, w.sandbox, "")
	w.note(first, "Ada's")
	w.note(second, "Bo's")
	require.NoError(t, w.ds.DeleteChatGroup(w.ctx, w.user, w.sandbox.ID))
	for id, notes := range map[uuid.UUID]string{first.ID: "Ada's", second.ID: "Bo's"} {
		c := w.read(id)
		require.True(t, c.IsSandboxed(), "deleting the shared sandbox opens nothing")
		require.False(t, c.SharesSandbox())
		require.Equal(t, notes, c.Scratchpad)
	}
	w.note(first, "mine now")
	other, err := w.ds.GetSandboxScratchpad(w.ctx, w.user, second.ID, w.ada)
	require.NoError(t, err)
	require.Equal(t, "Ada's", other, "each thread has a copy, not the same one")
	require.Zero(t, w.db.ChatGroupScratchpad.Query().CountX(w.ctx))
	require.ErrorIs(t, w.ds.DeleteChatGroup(w.ctx, w.user, w.sandbox.ID), datastore.ErrChatGroupNotFound)
}

func TestChatGroup_BranchStaysInTheFolder(t *testing.T) {
	w := newGroupWorld(t)
	c := w.mustChat(w.ada, w.folder, "")
	m, err := w.ds.CreateChatMessage(w.ctx, w.user, models.ChatMessage{ChatID: c.ID, Message: "Hello", Origin: models.MessageOriginUser})
	require.NoError(t, err)
	branch, err := w.ds.ForkChat(w.ctx, w.user, models.ForkChatParams{ParentChatID: c.ID, MessageID: m.ID, IncludeMessage: true})
	require.NoError(t, err)
	require.Equal(t, w.folder.ID, *w.db.Chat.Query().Where(entchat.ID(branch.Chat.ID)).OnlyX(w.ctx).GroupID)
}

func TestSharedSandbox_MadeFromASandboxedThread(t *testing.T) {
	w := newGroupWorld(t)
	chat := w.mustChat(w.ada, w.folder, models.ContextScopeSandbox)
	w.note(chat, "The captain is a cat")
	bot := w.db.DiscordBot.Create().SetOwnerID(w.user).SetPersonalityID(w.ada).SetApplicationID("A").SetBotUserID("B").SetToken("t").SaveX(w.ctx)
	w.db.DiscordBinding.Create().SetBot(bot).SetChatID(chat.ID).SetChannelID("c").SetAllowUnrestricted(true).SaveX(w.ctx)

	made, err := w.ds.CreateSharedSandboxFromChat(w.ctx, w.user, " Voyage ", chat.ID)
	require.NoError(t, err)
	require.Equal(t, "Voyage", made.Name)
	require.Equal(t, models.ContextScopeSandbox, made.ContextScope)
	require.Equal(t, 1, made.ThreadCount)

	first, second := w.read(chat.ID), w.mustChat(w.ada, made, "")
	require.Equal(t, made.ID, *first.GroupID, "it left the folder")
	require.True(t, first.SharesSandbox())
	require.Contains(t, w.read(second.ID).Scratchpad, "The captain is a cat", "its notes are now the shared ones")
	w.note(second, "The mate is a dog")
	require.Contains(t, w.read(chat.ID).Scratchpad, "The mate is a dog")
	require.Zero(t, w.db.SandboxScratchpad.Query().CountX(w.ctx))
	require.False(t, w.db.DiscordBinding.Query().OnlyX(w.ctx).AllowUnrestricted, "the owner is asked about the shared notes")

	// Not twice, not for a thread that reads the account, and not for someone else's.
	groups := w.db.ChatGroup.Query().CountX(w.ctx)
	_, err = w.ds.CreateSharedSandboxFromChat(w.ctx, w.user, "Again", chat.ID)
	require.ErrorIs(t, err, datastore.ErrChatInSharedSandbox)
	_, err = w.ds.CreateSharedSandboxFromChat(w.ctx, w.user, "Open", w.mustChat(w.ada, nil, "").ID)
	require.ErrorIs(t, err, datastore.ErrChatNotSandboxed)
	_, err = w.ds.CreateSharedSandboxFromChat(w.ctx, uuid.New(), "Taken", w.mustChat(w.ada, nil, models.ContextScopeSandbox).ID)
	require.ErrorIs(t, err, datastore.ErrChatNotFound)
	require.Equal(t, groups, w.db.ChatGroup.Query().CountX(w.ctx))
	// Another sandboxed thread still can't be moved in.
	require.ErrorIs(t, w.move(w.mustChat(w.ada, nil, models.ContextScopeSandbox).ID, made), datastore.ErrChatGroupSandboxJoin)
}

func TestChatGroup_Hiding(t *testing.T) {
	w := newGroupWorld(t)
	yes, no, name := true, false, "Allotment"
	g, err := w.ds.UpdateChatGroup(w.ctx, w.user, w.folder.ID, models.ChatGroupPatch{Hidden: &yes})
	require.NoError(t, err)
	require.True(t, g.Hidden)
	require.Equal(t, "Garden", g.Name)
	g, err = w.ds.UpdateChatGroup(w.ctx, w.user, w.folder.ID, models.ChatGroupPatch{Name: &name})
	require.NoError(t, err)
	require.True(t, g.Hidden, "renaming doesn't bring it back")
	g, err = w.ds.UpdateChatGroup(w.ctx, w.user, w.folder.ID, models.ChatGroupPatch{Hidden: &no})
	require.NoError(t, err)
	require.False(t, g.Hidden)
	_, err = w.ds.UpdateChatGroup(w.ctx, w.user, w.strangersSandbox.ID, models.ChatGroupPatch{Hidden: &yes})
	require.ErrorIs(t, err, datastore.ErrChatGroupNotFound)
}
