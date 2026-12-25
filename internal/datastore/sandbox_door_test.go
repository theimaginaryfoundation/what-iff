package datastore

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/ent/memory"
	"github.com/theimaginaryfoundation/what-iff/ent/sandboxdooritem"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

type doorFixture struct {
	ds                          *Datastore
	userID, personalityID       uuid.UUID
	chat                        *models.Chat
	memoryA, memoryB, memoryOff *models.Memory
}

func newDoorFixture(t *testing.T) *doorFixture {
	t.Helper()
	ds, cleanup := newTestDatastore(t, createGeneratedTestSchema)
	t.Cleanup(cleanup)
	ctx := context.Background()
	f := &doorFixture{ds: ds, userID: uuid.New(), personalityID: uuid.New()}
	createTestUser(t, ds, f.userID)
	createTestPersonality(t, ds, f.personalityID, f.userID)
	f.chat = f.newChat(t, models.ContextScopeSandbox)
	f.memoryA, f.memoryB = f.newMemory(t, "The party sleeps in Saltmere."), f.newMemory(t, "Marcus is a slow player.")
	f.memoryOff = f.newMemory(t, "An archived thing.")
	require.NoError(t, ds.dbClient.Memory.UpdateOneID(f.memoryOff.ID).SetStatus(memory.StatusInactive).Exec(ctx))
	return f
}

func (f *doorFixture) newChat(t *testing.T, scope models.ContextScope) *models.Chat {
	t.Helper()
	row, err := f.ds.dbClient.Chat.Create().
		SetName("room").SetOwnerID(f.userID).SetPersonalityID(f.personalityID).
		SetContextScope(entchat.ContextScope(scope)).Save(context.Background())
	require.NoError(t, err)
	chat, err := f.ds.GetChat(context.Background(), f.userID, row.ID)
	require.NoError(t, err)
	return chat
}

func (f *doorFixture) newMemory(t *testing.T, content string) *models.Memory {
	t.Helper()
	row, err := f.ds.dbClient.Memory.Create().
		SetOwnerID(f.userID).SetContent(content).SetScope(memory.ScopeUser).SetType(memory.TypeContext).
		SetStatus(memory.StatusActive).SetConfidence(1).Save(context.Background())
	require.NoError(t, err)
	return toMemoryModel(row)
}

func (f *doorFixture) items(t *testing.T) []models.SandboxDoorItem {
	t.Helper()
	items, err := f.ds.ListSandboxDoorItems(context.Background(), f.userID, f.chat.ID)
	require.NoError(t, err)
	return items
}

func TestSandboxDoor_SaveAndLoad(t *testing.T) {
	f, ctx := newDoorFixture(t), context.Background()
	require.Nil(t, f.chat.SandboxDoor, "a new sandbox has no door")

	door := models.SandboxDoor{Rule: "only the campaign", Audience: "four players", Open: true}
	require.NoError(t, f.ds.SaveSandboxDoor(ctx, f.userID, f.chat, door, []models.SandboxDoorRuling{
		{MemoryID: f.memoryA.ID, Content: f.memoryA.Content, Allow: true},
		{MemoryID: f.memoryB.ID, Content: f.memoryB.Content},
	}))
	chat, err := f.ds.GetChat(ctx, f.userID, f.chat.ID)
	require.NoError(t, err)
	require.Equal(t, &door, chat.SandboxDoor, "GetChat carries the door, so a turn knows without another query")

	byMemory := map[uuid.UUID]models.SandboxDoorStatus{}
	for _, it := range f.items(t) {
		byMemory[it.MemoryID] = it.Status
		require.NotNil(t, it.DecidedAt)
	}
	require.Equal(t, map[uuid.UUID]models.SandboxDoorStatus{f.memoryA.ID: models.SandboxDoorLetIn, f.memoryB.ID: models.SandboxDoorKeptOut}, byMemory)

	// A ruling about a text that is gone, or about a memory the chat's personality cannot read, saves
	// nothing at all: the owner has to look again.
	door.Rule = "everything"
	for name, r := range map[string]models.SandboxDoorRuling{
		"edited":   {MemoryID: f.memoryA.ID, Content: "what it said before", Allow: true},
		"archived": {MemoryID: f.memoryOff.ID, Content: f.memoryOff.Content, Allow: true},
		"unknown":  {MemoryID: uuid.New(), Content: "x", Allow: true},
	} {
		err := f.ds.SaveSandboxDoor(ctx, f.userID, f.chat, door, []models.SandboxDoorRuling{r})
		require.ErrorIs(t, err, ErrSandboxDoorStale, name)
	}
	got, err := f.ds.GetSandboxDoor(ctx, f.userID, f.chat.ID)
	require.NoError(t, err)
	require.Equal(t, "only the campaign", got.Rule)
}

func TestSandboxDoor_OnlyItsOwnerAndOnlyASandbox(t *testing.T) {
	f, ctx := newDoorFixture(t), context.Background()
	door := models.SandboxDoor{Rule: "anything", Open: true}

	account := f.newChat(t, models.ContextScopeAccount)
	require.ErrorIs(t, f.ds.SaveSandboxDoor(ctx, f.userID, account, door, nil), ErrChatNotSandboxed)

	require.NoError(t, f.ds.SaveSandboxDoor(ctx, f.userID, f.chat, door, nil))
	added, err := f.ds.AddSandboxDoorItems(ctx, f.userID, f.chat.ID, door, []models.SandboxDoorItem{{MemoryID: f.memoryB.ID, Content: f.memoryB.Content}})
	require.NoError(t, err)
	require.Len(t, added, 1)

	stranger := uuid.New()
	createTestUser(t, f.ds, stranger)
	got, err := f.ds.GetSandboxDoor(ctx, stranger, f.chat.ID)
	require.NoError(t, err)
	require.Nil(t, got)
	items, err := f.ds.ListSandboxDoorItems(ctx, stranger, f.chat.ID)
	require.NoError(t, err)
	require.Empty(t, items)
	require.ErrorIs(t, f.ds.SaveSandboxDoor(ctx, stranger, f.chat, door, nil), ErrChatNotFound)
	_, err = f.ds.RuleSandboxDoorItem(ctx, stranger, f.chat, added[0].ID, f.memoryB.Content, true)
	require.ErrorIs(t, err, ErrChatNotFound)
	require.ErrorIs(t, f.ds.DeleteSandboxDoorItem(ctx, stranger, f.chat.ID, added[0].ID), ErrSandboxDoorItemNotFound)
	memories, err := f.ds.ListAccountMemoriesForDoor(ctx, stranger, uuid.Nil, 10)
	require.NoError(t, err)
	require.Empty(t, memories)
}

func TestSandboxDoor_WaitingAndRuling(t *testing.T) {
	f, ctx := newDoorFixture(t), context.Background()
	door := models.SandboxDoor{Rule: "only the campaign", Open: true}
	require.NoError(t, f.ds.SaveSandboxDoor(ctx, f.userID, f.chat, door, nil))
	wait := func(m *models.Memory, content string) []models.SandboxDoorItem {
		t.Helper()
		out, err := f.ds.AddSandboxDoorItems(ctx, f.userID, f.chat.ID, door, []models.SandboxDoorItem{{MemoryID: m.ID, Content: content, Reason: "it is about a player", Private: true, Status: models.SandboxDoorWaiting}})
		require.NoError(t, err)
		return out
	}
	first := wait(f.memoryB, f.memoryB.Content)
	require.Len(t, first, 1)
	require.True(t, first[0].Private)
	require.Empty(t, wait(f.memoryB, f.memoryB.Content), "it already waits")

	_, err := f.ds.RuleSandboxDoorItem(ctx, f.userID, f.chat, first[0].ID, "another text", true)
	require.ErrorIs(t, err, ErrSandboxDoorStale, "an answer is about the text that was shown")
	require.NoError(t, f.ds.dbClient.Memory.UpdateOneID(f.memoryB.ID).SetContent("Marcus is a slow and kind player.").Exec(ctx))
	_, err = f.ds.RuleSandboxDoorItem(ctx, f.userID, f.chat, first[0].ID, f.memoryB.Content, true)
	require.ErrorIs(t, err, ErrSandboxDoorStale, "the memory says something else by now")
	require.Equal(t, "Marcus is a slow and kind player.", f.items(t)[0].Content, "and the owner is shown what")
	require.True(t, f.items(t)[0].Private, "nobody has judged that")
	require.Equal(t, models.SandboxDoorRewordedReason, f.items(t)[0].Reason)
	f.memoryB.Content = "Marcus is a slow and kind player."
	ruled, err := f.ds.RuleSandboxDoorItem(ctx, f.userID, f.chat, first[0].ID, f.memoryB.Content, false)
	require.NoError(t, err)
	require.Equal(t, models.SandboxDoorKeptOut, ruled.Status)
	require.Empty(t, wait(f.memoryB, f.memoryB.Content), "a ruling stands")

	require.NoError(t, f.ds.dbClient.Memory.UpdateOneID(f.memoryB.ID).SetContent("Marcus is getting faster.").Exec(ctx))
	again := wait(f.memoryB, "Marcus is getting faster.")
	require.Len(t, again, 1, "an edited memory is a new question")
	require.Nil(t, again[0].DecidedAt)
	items := f.items(t)
	require.Len(t, items, 1)
	require.Equal(t, models.SandboxDoorWaiting, items[0].Status)

	require.NoError(t, f.ds.DeleteSandboxDoorItem(ctx, f.userID, f.chat.ID, items[0].ID))
	require.ErrorIs(t, f.ds.DeleteSandboxDoorItem(ctx, f.userID, f.chat.ID, items[0].ID), ErrSandboxDoorItemNotFound)

	for i := range models.MaxSandboxDoorWaiting + 3 {
		wait(f.newMemory(t, fmt.Sprintf("memory %d", i)), fmt.Sprintf("memory %d", i))
	}
	count := map[models.SandboxDoorStatus]int{}
	for _, it := range f.items(t) {
		count[it.Status]++
	}
	require.Equal(t, map[models.SandboxDoorStatus]int{models.SandboxDoorWaiting: models.MaxSandboxDoorWaiting, models.SandboxDoorHeld: 3}, count,
		"a room cannot bury its owner in questions, nor ask about the rest again and again")
}

func TestSandboxDoor_WhatTheRuleHeld(t *testing.T) {
	f, ctx := newDoorFixture(t), context.Background()
	door := models.SandboxDoor{Rule: "only the campaign", Audience: "four players", Open: true}
	hold := func(judgedBy models.SandboxDoor, m *models.Memory, content string) {
		t.Helper()
		added, err := f.ds.AddSandboxDoorItems(ctx, f.userID, f.chat.ID, judgedBy, []models.SandboxDoorItem{{MemoryID: m.ID, Content: content, Status: models.SandboxDoorHeld}})
		require.NoError(t, err)
		require.Empty(t, added, "the owner is not asked")
	}
	hold(door, f.memoryB, f.memoryB.Content)
	require.Empty(t, f.items(t), "there is no door")
	require.NoError(t, f.ds.SaveSandboxDoor(ctx, f.userID, f.chat, door, []models.SandboxDoorRuling{{MemoryID: f.memoryA.ID, Content: f.memoryA.Content}}))
	hold(models.SandboxDoor{Rule: "the rule before", Audience: door.Audience, Open: true}, f.memoryB, f.memoryB.Content)
	require.Len(t, f.items(t), 1, "it was judged by a rule that is gone")

	hold(door, f.memoryB, f.memoryB.Content)
	statuses := func() map[uuid.UUID]models.SandboxDoorStatus {
		out := map[uuid.UUID]models.SandboxDoorStatus{}
		for _, it := range f.items(t) {
			out[it.MemoryID] = it.Status
		}
		return out
	}
	require.Equal(t, map[uuid.UUID]models.SandboxDoorStatus{f.memoryA.ID: models.SandboxDoorKeptOut, f.memoryB.ID: models.SandboxDoorHeld}, statuses(), "the owner's no outlasts the rule's")

	door.Open = false
	require.NoError(t, f.ds.SaveSandboxDoor(ctx, f.userID, f.chat, door, nil))
	require.Len(t, statuses(), 2, "the rule is the same")
	door.Rule = "also what I think of the players"
	require.NoError(t, f.ds.SaveSandboxDoor(ctx, f.userID, f.chat, door, nil))
	require.Equal(t, map[uuid.UUID]models.SandboxDoorStatus{f.memoryA.ID: models.SandboxDoorKeptOut}, statuses(), "a new rule decides anew")
}

// The owner's no is about the memory. Nothing but their own word may end it.
func TestSandboxDoor_ANoOutlastsEverything(t *testing.T) {
	f, ctx := newDoorFixture(t), context.Background()
	door := models.SandboxDoor{Rule: "r", Audience: "a", Open: true}
	require.NoError(t, f.ds.SaveSandboxDoor(ctx, f.userID, f.chat, door, []models.SandboxDoorRuling{{MemoryID: f.memoryA.ID, Content: f.memoryA.Content}}))
	reworded := func(text string, judged models.SandboxDoorStatus) []models.SandboxDoorItem {
		t.Helper()
		require.NoError(t, f.ds.dbClient.Memory.UpdateOneID(f.memoryA.ID).SetContent(text).Exec(ctx))
		added, err := f.ds.AddSandboxDoorItems(ctx, f.userID, f.chat.ID, door, []models.SandboxDoorItem{{MemoryID: f.memoryA.ID, Content: text, Status: judged}})
		require.NoError(t, err)
		return added
	}
	of := func() models.SandboxDoorStatus {
		for _, it := range f.items(t) {
			if it.MemoryID == f.memoryA.ID {
				return it.Status
			}
		}
		return "nothing"
	}
	require.Empty(t, reworded("one", models.SandboxDoorHeld))
	require.Equal(t, models.SandboxDoorKeptOut, of())

	for i := range models.MaxSandboxDoorWaiting {
		m := f.newMemory(t, fmt.Sprintf("Waits %d.", i))
		_, err := f.ds.AddSandboxDoorItems(ctx, f.userID, f.chat.ID, door, []models.SandboxDoorItem{{MemoryID: m.ID, Content: m.Content, Status: models.SandboxDoorWaiting}})
		require.NoError(t, err)
	}
	require.Empty(t, reworded("two", models.SandboxDoorWaiting), "the list is full")
	require.Equal(t, models.SandboxDoorKeptOut, of())

	_, err := f.ds.dbClient.SandboxDoorItem.Delete().Where(sandboxdooritem.MemoryIDNEQ(f.memoryA.ID)).Exec(ctx)
	require.NoError(t, err)
	require.Len(t, reworded("three", models.SandboxDoorWaiting), 1)
	require.Empty(t, reworded("four", models.SandboxDoorHeld), "no question about what the rule stops")
	require.Equal(t, models.SandboxDoorWaiting, of(), "but still not the rule's to decide")
	door.Rule = "another"
	require.NoError(t, f.ds.SaveSandboxDoor(ctx, f.userID, f.chat, door, nil))
	require.Equal(t, models.SandboxDoorWaiting, of())
}

func TestSandboxDoor_AMemoryThatIsGoneSpoilsNothing(t *testing.T) {
	f, ctx := newDoorFixture(t), context.Background()
	door := models.SandboxDoor{Rule: "r", Audience: "a", Open: true}
	require.NoError(t, f.ds.SaveSandboxDoor(ctx, f.userID, f.chat, door, nil))
	gone, changed := f.newMemory(t, "gone"), f.newMemory(t, "changed")
	require.NoError(t, f.ds.dbClient.Memory.DeleteOneID(gone.ID).Exec(ctx))
	added, err := f.ds.AddSandboxDoorItems(ctx, f.userID, f.chat.ID, door, []models.SandboxDoorItem{
		{MemoryID: gone.ID, Content: "gone", Status: models.SandboxDoorWaiting},
		{MemoryID: changed.ID, Content: "as it was", Status: models.SandboxDoorWaiting},
		{MemoryID: f.memoryB.ID, Content: f.memoryB.Content, Status: models.SandboxDoorWaiting},
	})
	require.NoError(t, err)
	require.Len(t, added, 1)
	require.Equal(t, f.memoryB.ID, added[0].MemoryID)
}

func TestSandboxDoor_StaysPrivate(t *testing.T) {
	f, ctx := newDoorFixture(t), context.Background()
	door := models.SandboxDoor{Rule: "r", Audience: "a", Open: true}
	require.NoError(t, f.ds.SaveSandboxDoor(ctx, f.userID, f.chat, door, []models.SandboxDoorRuling{{MemoryID: f.memoryA.ID, Content: f.memoryA.Content, Private: true}}))
	require.NoError(t, f.ds.SaveSandboxDoor(ctx, f.userID, f.chat, door, []models.SandboxDoorRuling{
		{MemoryID: f.memoryA.ID, Content: f.memoryA.Content, Allow: true}, {MemoryID: f.memoryB.ID, Content: f.memoryB.Content, Allow: true},
	}))
	private := map[uuid.UUID]bool{}
	for _, it := range f.items(t) {
		private[it.MemoryID] = it.Private
	}
	require.Equal(t, map[uuid.UUID]bool{f.memoryA.ID: true, f.memoryB.ID: false}, private)
}

// The owner let something in for the people who were there.
func TestSandboxDoor_AYesIsForTheRoomItWasGivenFor(t *testing.T) {
	for name, tc := range map[string]struct {
		next              models.SandboxDoor
		private, harmless models.SandboxDoorStatus
	}{
		"the same":      {models.SandboxDoor{Rule: "r", Audience: "Hannah"}, models.SandboxDoorLetIn, models.SandboxDoorLetIn},
		"another rule":  {models.SandboxDoor{Rule: "nothing about my health", Audience: "Hannah", Open: true}, models.SandboxDoorWaiting, models.SandboxDoorLetIn},
		"other readers": {models.SandboxDoor{Rule: "r", Audience: "my players, on Discord", Open: true}, models.SandboxDoorWaiting, models.SandboxDoorWaiting},
	} {
		f, ctx := newDoorFixture(t), context.Background()
		again := f.newMemory(t, "Answered again in the same breath.")
		yes := []models.SandboxDoorRuling{
			{MemoryID: f.memoryA.ID, Content: f.memoryA.Content, Allow: true, Private: true},
			{MemoryID: f.memoryB.ID, Content: f.memoryB.Content, Allow: true},
			{MemoryID: again.ID, Content: again.Content, Allow: true, Private: true},
		}
		require.NoError(t, f.ds.SaveSandboxDoor(ctx, f.userID, f.chat, models.SandboxDoor{Rule: "r", Audience: "Hannah", Open: true}, yes))
		require.NoError(t, f.ds.SaveSandboxDoor(ctx, f.userID, f.chat, tc.next, yes[2:]))
		got := map[uuid.UUID]models.SandboxDoorItem{}
		for _, it := range f.items(t) {
			got[it.MemoryID] = it
		}
		require.Equal(t, tc.private, got[f.memoryA.ID].Status, name)
		require.True(t, got[f.memoryA.ID].Private, name)
		require.Equal(t, tc.private.Ruled(), got[f.memoryA.ID].DecidedAt != nil, name)
		require.Equal(t, tc.harmless, got[f.memoryB.ID].Status, name)
		require.Equal(t, models.SandboxDoorLetIn, got[again.ID].Status, name)
	}
}

// A merge folds one memory into another. What the owner withheld must not come in as the other one.
func TestSandboxDoor_AMergeKeepsWhatWasWithheld(t *testing.T) {
	f, ctx := newDoorFixture(t), context.Background()
	survivor, waits := f.newMemory(t, "Hannah likes rings."), f.newMemory(t, "Hannah's birthday is near.")
	door := models.SandboxDoor{Rule: "r", Audience: "a", Open: true}
	require.NoError(t, f.ds.SaveSandboxDoor(ctx, f.userID, f.chat, door, []models.SandboxDoorRuling{
		{MemoryID: f.memoryA.ID, Content: f.memoryA.Content}, {MemoryID: survivor.ID, Content: survivor.Content, Allow: true},
	}))
	_, err := f.ds.AddSandboxDoorItems(ctx, f.userID, f.chat.ID, door, []models.SandboxDoorItem{{MemoryID: waits.ID, Content: waits.Content, Status: models.SandboxDoorWaiting}})
	require.NoError(t, err)

	_, err = f.ds.PersistMemoryMergeGroup(ctx, f.userID, f.chat.ID,
		models.MemoryMergeGroupProposal{CanonicalContent: "Hannah likes rings, and hers is in the garage.", Scope: string(memory.ScopeUser)},
		3, &survivor.ID, []uuid.UUID{f.memoryA.ID, waits.ID}, nil, uuid.Nil, nil, nil)
	require.NoError(t, err)
	items := f.items(t)
	require.Len(t, items, 1, "one memory, one place: the absorbed ones are not listed")
	require.Equal(t, survivor.ID, items[0].MemoryID)
	require.Equal(t, models.SandboxDoorKeptOut, items[0].Status)
	require.Equal(t, f.memoryA.Content, items[0].Content, "not the survivor's text, so the door judges it and asks")
}

func TestSandboxDoor_WhatItMaySee(t *testing.T) {
	f, ctx := newDoorFixture(t), context.Background()
	other := uuid.New()
	createTestPersonality(t, f.ds, other, f.userID)
	mine, theirs := f.newMemory(t, "Pinned to this one."), f.newMemory(t, "Pinned to another one.")
	require.NoError(t, f.ds.dbClient.Memory.UpdateOneID(mine.ID).SetPinnedPersonalityID(f.personalityID).Exec(ctx))
	require.NoError(t, f.ds.dbClient.Memory.UpdateOneID(theirs.ID).SetPinnedPersonalityID(other).Exec(ctx))
	require.NoError(t, f.ds.dbClient.Memory.Create().
		SetOwnerID(f.userID).SetChatID(f.newChat(t, models.ContextScopeAccount).ID).SetContent("Said in another thread.").
		SetScope(memory.ScopeChat).SetType(memory.TypeContext).SetStatus(memory.StatusActive).SetConfidence(1).Exec(ctx))

	stranger := uuid.New()
	createTestUser(t, f.ds, stranger)
	require.NoError(t, f.ds.dbClient.Memory.Create().
		SetOwnerID(stranger).SetContent("Another account's.").
		SetScope(memory.ScopeUser).SetType(memory.TypeContext).SetStatus(memory.StatusActive).SetConfidence(1).Exec(ctx))

	// The search filters by the same predicate; its vector distance needs a real database.
	memories, err := f.ds.ListAccountMemoriesForDoor(ctx, f.userID, f.personalityID, 10)
	require.NoError(t, err)
	one, err := f.ds.ListAccountMemoriesForDoor(ctx, f.userID, f.personalityID, 10, mine.ID, theirs.ID)
	require.NoError(t, err)
	require.Len(t, one, 1)
	var got []string
	for _, m := range memories {
		got = append(got, m.Content)
	}
	require.ElementsMatch(t, []string{f.memoryA.Content, f.memoryB.Content, mine.Content}, got,
		"no archived ones, none of another thread, none pinned to another personality")
}

func TestSandboxDoor_GoesWithTheSandboxAndTheMemory(t *testing.T) {
	f, ctx := newDoorFixture(t), context.Background()
	setUp := func() {
		t.Helper()
		require.NoError(t, f.ds.SaveSandboxDoor(ctx, f.userID, f.chat, models.SandboxDoor{Rule: "x", Open: true}, []models.SandboxDoorRuling{
			{MemoryID: f.memoryA.ID, Content: f.memoryA.Content, Allow: true}, {MemoryID: f.memoryB.ID, Content: f.memoryB.Content},
		}))
	}
	setUp()
	require.NoError(t, f.ds.dbClient.Memory.DeleteOneID(f.memoryB.ID).Exec(ctx))
	require.Len(t, f.items(t), 1, "a deleted memory does not live on as an example")

	chat := *f.chat
	chat.ContextScope, chat.SetContextScope = models.ContextScopeAccount, true
	_, err := f.ds.UpdateChat(ctx, f.userID, chat)
	require.NoError(t, err)
	require.Empty(t, f.items(t), "leaving the sandbox takes the door with it")
	door, err := f.ds.GetSandboxDoor(ctx, f.userID, f.chat.ID)
	require.NoError(t, err)
	require.Nil(t, door)

	f.chat = f.newChat(t, models.ContextScopeSandbox)
	require.NoError(t, f.ds.SaveSandboxDoor(ctx, f.userID, f.chat, models.SandboxDoor{Rule: "x"}, []models.SandboxDoorRuling{{MemoryID: f.memoryA.ID, Content: f.memoryA.Content}}))
	prompt, err := f.ds.CreateAgentPrompt(ctx, &models.AgentPrompt{UserID: f.userID, ChatID: f.chat.ID, JobID: uuid.New(), Source: models.AgentPromptSourceSandboxDoor,
		Payload: models.AgentPromptPayload{Kind: models.AgentPromptKindQuestions, Title: "quotes a memory"}, ExpiresAt: time.Now().Add(time.Hour)})
	require.NoError(t, err)
	require.NoError(t, f.ds.EmptyAgentPrompt(ctx, f.userID, prompt.ID))
	prompt, err = f.ds.GetAgentPrompt(ctx, f.userID, prompt.ID)
	require.NoError(t, err)
	require.Equal(t, "quotes a memory", prompt.Payload.Title, "a question that waits keeps its text")
	_, err = f.ds.AnswerAgentPrompt(ctx, f.userID, f.chat.ID, prompt.ID, models.AgentPromptResponse{Action: models.AgentPromptAccept})
	require.NoError(t, err)
	require.NoError(t, f.ds.EmptyAgentPrompt(ctx, f.userID, prompt.ID))
	prompt, err = f.ds.GetAgentPrompt(ctx, f.userID, prompt.ID)
	require.NoError(t, err)
	require.Empty(t, prompt.Payload.Title)
	require.Nil(t, prompt.Response)

	require.NoError(t, f.ds.DeleteChat(ctx, f.userID, f.chat.ID))
	require.Empty(t, f.items(t), "and so does deleting the chat")
	_, err = f.ds.GetAgentPrompt(ctx, f.userID, prompt.ID)
	require.ErrorIs(t, err, ErrAgentPromptNotFound, "with every question that was asked in it")
}
