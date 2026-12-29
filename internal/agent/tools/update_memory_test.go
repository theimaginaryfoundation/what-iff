package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// fakeUpdateMemoryStore serves one stored memory and records the update and embedding it is given.
type fakeUpdateMemoryStore struct {
	mem       *models.Memory
	patch     *models.MemoryPatch
	embedded  string
	updateErr error
}

func (f *fakeUpdateMemoryStore) GetMemory(_ context.Context, _ uuid.UUID, id uuid.UUID) (*models.Memory, error) {
	if f.mem == nil || f.mem.ID != id {
		return nil, datastore.ErrMemoryNotFound
	}
	return f.mem, nil
}

func (f *fakeUpdateMemoryStore) UpdateMemory(_ context.Context, _ uuid.UUID, _ uuid.UUID, patch models.MemoryPatch) (*models.Memory, error) {
	if f.updateErr != nil {
		return nil, f.updateErr
	}
	f.patch = &patch
	cp := *f.mem
	cp.Content = *patch.Content
	return &cp, nil
}

func (f *fakeUpdateMemoryStore) SetMemoryEmbedding(_ context.Context, _ uuid.UUID, content string, _ []float32) (bool, error) {
	f.embedded = content
	return true, nil
}

func runUpdateMemory(t *testing.T, store *fakeUpdateMemoryStore, chat *models.Chat, external bool, args string) (updateMemoryResult, *MemoryUpdate) {
	t.Helper()
	embed := func(context.Context, string) ([]float32, error) { return []float32{1}, nil }
	tool := NewUpdateMemoryTool(store, embed, zap.NewNop())
	out, update, err := tool.Update(context.Background(), chat, external, []byte(args))
	require.NoError(t, err, "refusals are results, not Go errors")
	var res updateMemoryResult
	require.NoError(t, json.Unmarshal([]byte(out), &res))
	return res, update
}

func TestUpdateMemory_CorrectsInPlaceAndReembeds(t *testing.T) {
	chat := &models.Chat{ID: uuid.New(), UserID: uuid.New()}
	mem := &models.Memory{ID: uuid.New(), Content: "Works at Acme as a junior dev", Scope: MemoryScopeUser, Status: models.MemoryStatusActive}
	store := &fakeUpdateMemoryStore{mem: mem}

	res, update := runUpdateMemory(t, store, chat, false,
		fmt.Sprintf(`{"memory_id":"memory:%s","content":" Works at Acme as a senior dev ","reason":"promoted"}`, mem.ID))
	require.True(t, res.Success, res.Error)
	assert.Equal(t, "Works at Acme as a junior dev", res.Before)
	assert.Equal(t, "Works at Acme as a senior dev", res.Content)
	require.NotNil(t, store.patch)
	assert.Equal(t, "Works at Acme as a senior dev", *store.patch.Content)
	assert.Nil(t, store.patch.Status, "only the content changes")
	assert.Equal(t, "Works at Acme as a senior dev", store.embedded)
	require.NotNil(t, update)
	assert.Equal(t, MemoryUpdate{MemoryID: mem.ID, Before: "Works at Acme as a junior dev", After: "Works at Acme as a senior dev", Reason: "promoted"}, *update)
}

func TestUpdateMemory_ChangesTheConfidenceOnlyWhenGivenOne(t *testing.T) {
	chat := &models.Chat{ID: uuid.New(), UserID: uuid.New()}
	high := models.MemoryConfidenceHigh
	for arg, want := range map[string]*models.MemoryConfidence{
		``:                        nil,
		`,"confidence":"high"`:    &high,
		`,"confidence":"certain"`: nil,
		`,"confidence":1`:         nil,
	} {
		mem := &models.Memory{ID: uuid.New(), Content: "Might like tea", Scope: MemoryScopeUser, Status: models.MemoryStatusActive}
		store := &fakeUpdateMemoryStore{mem: mem}
		res, _ := runUpdateMemory(t, store, chat, false, fmt.Sprintf(`{"memory_id":"%s","content":"Likes tea","reason":"said so"%s}`, mem.ID, arg))
		require.True(t, res.Success, arg+res.Error)
		assert.Equal(t, want, store.patch.Confidence, arg)
	}
}

func TestUpdateMemory_Refusals(t *testing.T) {
	personalityID, otherPersonality := uuid.New(), uuid.New()
	chat := &models.Chat{ID: uuid.New(), UserID: uuid.New(), PersonalityID: personalityID}
	active := func(m models.Memory) *models.Memory {
		m.ID = uuid.New()
		if m.Status == "" {
			m.Status = models.MemoryStatusActive
		}
		if m.Content == "" {
			m.Content = "old"
		}
		return &m
	}
	tests := []struct {
		name     string
		chat     *models.Chat
		external bool
		mem      *models.Memory
		args     func(id uuid.UUID) string
		want     string
	}{
		{name: "starred", mem: active(models.Memory{Scope: MemoryScopeUser, Starred: true}), want: "starred"},
		{name: "inactive", mem: active(models.Memory{Scope: MemoryScopeUser, Status: models.MemoryStatusInactive}), want: "out of active memory"},
		{name: "summary", mem: active(models.Memory{Scope: memoryScopeSummary}), want: "summary"},
		{name: "another conversation's", mem: active(models.Memory{Scope: MemoryScopeChat, ChatID: uuid.New()}), want: "another conversation"},
		{name: "pinned to another personality", mem: active(models.Memory{Scope: MemoryScopeUser, PinnedPersonalityID: &otherPersonality}), want: "another personality"},
		{name: "owner's memory in a relay thread", external: true, mem: active(models.Memory{Scope: MemoryScopeUser}), want: "relayed thread"},
		{name: "sandboxed chat", chat: &models.Chat{ID: uuid.New(), UserID: uuid.New(), ContextScope: models.ContextScopeSandbox}, mem: active(models.Memory{Scope: MemoryScopeUser}), want: "sandboxed"},
		{name: "same content", mem: active(models.Memory{Scope: MemoryScopeUser, Content: "new"}), want: "nothing to update"},
		{name: "empty content", mem: active(models.Memory{Scope: MemoryScopeUser}), args: func(id uuid.UUID) string {
			return fmt.Sprintf(`{"memory_id":%q,"content":"  ","reason":"r"}`, id)
		}, want: "content is required"},
		{name: "too long", mem: active(models.Memory{Scope: MemoryScopeUser}), args: func(id uuid.UUID) string {
			return fmt.Sprintf(`{"memory_id":%q,"content":%q,"reason":"r"}`, id, strings.Repeat("x", maxUpdatedMemoryRunes+1))
		}, want: "longer than"},
		{name: "prefix id", mem: active(models.Memory{Scope: MemoryScopeUser}), args: func(id uuid.UUID) string {
			return fmt.Sprintf(`{"memory_id":%q,"content":"new","reason":"r"}`, id.String()[:8])
		}, want: "not a full memory id"},
		{name: "unknown id", mem: active(models.Memory{Scope: MemoryScopeUser}), args: func(uuid.UUID) string {
			return fmt.Sprintf(`{"memory_id":%q,"content":"new","reason":"r"}`, uuid.New())
		}, want: "not found"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := chat
			if tc.chat != nil {
				c = tc.chat
			}
			args := fmt.Sprintf(`{"memory_id":"memory:%s","content":"new","reason":"r"}`, tc.mem.ID)
			if tc.args != nil {
				args = tc.args(tc.mem.ID)
			}
			store := &fakeUpdateMemoryStore{mem: tc.mem}
			res, update := runUpdateMemory(t, store, c, tc.external, args)
			assert.False(t, res.Success)
			assert.Contains(t, res.Error, tc.want)
			assert.Nil(t, update)
			assert.Nil(t, store.patch, "a refused update writes nothing")
		})
	}
}

// With no chat there is no way to tell which memories the call may touch, so it is refused.
func TestUpdateMemory_RefusesWithoutAChat(t *testing.T) {
	mem := &models.Memory{ID: uuid.New(), Scope: MemoryScopeUser, Status: models.MemoryStatusActive, Content: "old"}
	store := &fakeUpdateMemoryStore{mem: mem}
	res, update := runUpdateMemory(t, store, nil, false, fmt.Sprintf(`{"memory_id":"memory:%s","content":"new","reason":"r"}`, mem.ID))
	assert.False(t, res.Success)
	assert.Contains(t, res.Error, "no chat")
	assert.Nil(t, update)
	assert.Nil(t, store.patch, "a refused update writes nothing")
}

func TestUpdateMemory_StoreFailureIsAResult(t *testing.T) {
	chat := &models.Chat{ID: uuid.New(), UserID: uuid.New()}
	mem := &models.Memory{ID: uuid.New(), Content: "old", Scope: MemoryScopeUser, Status: models.MemoryStatusActive}
	store := &fakeUpdateMemoryStore{mem: mem, updateErr: errors.New("db down")}
	res, update := runUpdateMemory(t, store, chat, false, fmt.Sprintf(`{"memory_id":%q,"content":"new","reason":"r"}`, mem.ID))
	assert.False(t, res.Success)
	assert.Contains(t, res.Error, "try again")
	assert.Nil(t, update)
}

// The user can star the memory between the tool's check and its write; the store refuses then.
func TestUpdateMemory_RefusesAMemoryStarredMeanwhile(t *testing.T) {
	chat := &models.Chat{ID: uuid.New(), UserID: uuid.New()}
	mem := &models.Memory{ID: uuid.New(), Content: "old", Scope: MemoryScopeUser, Status: models.MemoryStatusActive}
	args := fmt.Sprintf(`{"memory_id":%q,"content":"new","reason":"r"}`, mem.ID)

	store := &fakeUpdateMemoryStore{mem: mem}
	_, _ = runUpdateMemory(t, store, chat, false, args)
	assert.True(t, store.patch.UnlessStarred, "the store is asked to check the star as it writes")

	store = &fakeUpdateMemoryStore{mem: mem, updateErr: datastore.ErrMemoryStarred}
	res, update := runUpdateMemory(t, store, chat, false, args)
	assert.False(t, res.Success)
	assert.Contains(t, res.Error, "starred")
	assert.Nil(t, update)
	assert.Empty(t, store.embedded)
}
