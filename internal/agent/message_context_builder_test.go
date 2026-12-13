package agent

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
	"go.uber.org/zap"
)

func TestMergeAdditionalContextItems_DedupesByTypeAndContent(t *testing.T) {
	t.Parallel()

	u1 := uuid.New()
	history := []*models.ChatMessage{
		{
			ID:      u1,
			Origin:  models.MessageOriginUser,
			Message: "hi",
			AdditionalContext: []models.AdditionalContextItem{
				{Type: models.AdditionalContextTypeMemory, Content: "from-db"},
				{Type: models.AdditionalContextTypeMemory, Content: "dup"},
			},
		},
	}
	current := &models.ChatMessage{
		ID:     uuid.New(),
		Origin: models.MessageOriginUser,
		AdditionalContext: []models.AdditionalContextItem{
			{Type: models.AdditionalContextTypeMemory, Content: "dup"},
		},
	}
	got := mergeAdditionalContextItems(nil, history, current, []string{"from-fetch", "from-db"}, "", nil, nil)
	require.Len(t, got, 3)
	keys := make(map[string]int)
	for _, it := range got {
		keys[it.Type+"\x00"+it.Content]++
	}
	require.Equal(t, 1, keys[models.AdditionalContextTypeMemory+"\x00"+"from-db"])
	require.Equal(t, 1, keys[models.AdditionalContextTypeMemory+"\x00"+"dup"])
	require.Equal(t, 1, keys[models.AdditionalContextTypeMemory+"\x00"+"from-fetch"])
}

// A memory's rendered form carries metadata recomputed at render time (age_days,
// relevance), so the copy persisted on an earlier turn and the copy rendered this turn are
// different strings for the same fact. Keying dedupe on the raw string let each turn add a
// fresh near-duplicate, and a long thread accumulated one copy per turn — same content,
// same stored_at, a different age_days on each.
func TestMergeAdditionalContextItems_DedupesMemoriesAcrossRerenders(t *testing.T) {
	t.Parallel()

	const stored = "2026-01-02T03:04:05Z"
	const fact = "Prefers metric units"
	stale := fact + " [stored_at=" + stored + " age_days=22]"
	fresh := fact + " [stored_at=" + stored + " age_days=35 relevance=0.81]"

	history := []*models.ChatMessage{
		{
			ID:      uuid.New(),
			Origin:  models.MessageOriginUser,
			Message: "earlier turn",
			AdditionalContext: []models.AdditionalContextItem{
				{Type: models.AdditionalContextTypeMemory, Content: stale},
			},
		},
	}

	got := mergeAdditionalContextItems(nil, history, nil, []string{fresh}, "", nil, nil)

	require.Len(t, got, 1, "the same memory rendered twice must collapse to one entry")
	require.Equal(t, fresh, got[0].Content,
		"the surviving copy must be the current rendering, not the stale one whose age_days is wrong")
}

// Memories persisted on earlier turns must survive rehydration as memory refs. They only do so
// when the stored context item carries its scope, so this pins the whole-segment accumulation the
// merger and compaction audit depend on.
func TestAppendMergedAdditionalContext_KeepsMemoryRefsFromPriorTurns(t *testing.T) {
	t.Parallel()

	priorID := uuid.New()
	currentID := uuid.New()
	items := []models.AdditionalContextItem{
		{Type: models.AdditionalContextTypeMemory, Content: "User prefers dark mode", Scope: "User", MemoryID: &priorID},
		{Type: models.AdditionalContextTypeMemory, Content: "User uses Neovim", Scope: "User", MemoryID: &currentID},
	}

	modelCtx := &provider.ModelContext{}
	appendMergedAdditionalContext(modelCtx, items)

	require.Len(t, modelCtx.MemoryRefs, 2)
	require.Equal(t, priorID.String(), modelCtx.MemoryRefs[0].MemoryID)
	require.Equal(t, "User prefers dark mode", modelCtx.MemoryRefs[0].Content)
	require.Equal(t, currentID.String(), modelCtx.MemoryRefs[1].MemoryID)
}

func TestNewMessageContextBuilder_RequiresTelemetryLogger(t *testing.T) {
	t.Parallel()
	_, err := newMessageContextBuilder(nil, nil, nil, nil, nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "telemetry")

	_, err = newMessageContextBuilder(nil, &telemetry.Telemetry{}, nil, nil, nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "telemetry")
}

func TestMessageContextBuilder_Build_MemoriesAttachmentsAndUserOrder(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	userID := uuid.New()
	chat := &models.Chat{
		ID:           uuid.New(),
		SystemPrompt: "be helpful",
	}
	tel := &telemetry.Telemetry{Logger: zap.NewNop()}
	b, err := newMessageContextBuilder(nil, tel, nil, func(_ context.Context, _, _ uuid.UUID, _ uuid.UUID, _ int, _ *time.Time, _ string) []*models.ChatMessage {
		return nil
	}, nil)
	require.NoError(t, err)

	fid := "file-1"
	atts := []*models.FileAttachment{
		{Name: "a.pdf", FileID: &fid},
	}

	mc, err := b.build(ctx, messageContextBuildRequest{
		UserID:                   userID,
		Chat:                     chat,
		UserPrompt:               "final user text",
		Memories:                 []string{"mem1", "mem2"},
		Attachments:              atts,
		ExpressionsEnabled:       true,
		IncludeAttachmentContext: true,
	})
	require.NoError(t, err)
	require.NotNil(t, mc)

	var kinds []provider.ModelContextSegmentKind
	for _, s := range mc.Segments {
		kinds = append(kinds, s.Kind)
	}
	require.Contains(t, kinds, provider.SegmentKindSystemPrompt)
	require.Contains(t, kinds, provider.SegmentKindMemoryContext)
	require.Contains(t, kinds, provider.SegmentKindAttachmentContext)
	require.Contains(t, kinds, provider.SegmentKindUserMessage)

	last := mc.Segments[len(mc.Segments)-1]
	require.Equal(t, provider.SegmentKindUserMessage, last.Kind)
	require.Equal(t, "final user text", last.Content)

	imgAttID := uuid.New()
	attsWithImage := []*models.FileAttachment{
		{Name: "a.pdf", FileID: &fid},
		{ID: imgAttID, Name: "shot.png", FileType: "image/png"},
	}
	mc2, err := b.build(ctx, messageContextBuildRequest{
		UserID:                   userID,
		Chat:                     chat,
		UserPrompt:               "final user text",
		Attachments:              attsWithImage,
		ImageBytes:               map[uuid.UUID][]byte{imgAttID: []byte("png-bytes")},
		ExpressionsEnabled:       true,
		IncludeAttachmentContext: true,
	})
	require.NoError(t, err)
	last2 := mc2.Segments[len(mc2.Segments)-1]
	require.Len(t, last2.UserImages, 1)
	require.Equal(t, []byte("png-bytes"), last2.UserImages[0].RawBytes)
	require.Equal(t, "image/png", last2.UserImages[0].MediaType)

	var memSeg *provider.ModelContextSegment
	for i := range mc.Segments {
		if mc.Segments[i].Kind == provider.SegmentKindMemoryContext {
			memSeg = &mc.Segments[i]
			break
		}
	}
	require.NotNil(t, memSeg)
	require.Contains(t, memSeg.Content, "mem1")
	require.Contains(t, memSeg.Content, "mem2")
}

func TestMessageContextBuilder_Build_InjectsPersistedToolResults(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	userID := uuid.New()
	chat := &models.Chat{ID: uuid.New(), SystemPrompt: "be helpful"}
	tel := &telemetry.Telemetry{Logger: zap.NewNop()}

	history := []*models.ChatMessage{
		{Origin: models.MessageOriginUser, Message: "find my notes"},
		{
			ID:      uuid.New(),
			Origin:  models.MessageOriginAssistant,
			Message: "here they are",
			ToolCalls: []*models.ToolCall{
				{ToolName: tools.RecallToolSpec.Name, ToolOutput: "chunk: the breathprint doc"},
			},
		},
	}
	b, err := newMessageContextBuilder(nil, tel, nil, func(_ context.Context, _, _ uuid.UUID, _ uuid.UUID, _ int, _ *time.Time, _ string) []*models.ChatMessage {
		return history
	}, nil)
	require.NoError(t, err)

	mc, err := b.build(ctx, messageContextBuildRequest{
		UserID:     userID,
		Chat:       chat,
		UserPrompt: "and summarize them",
	})
	require.NoError(t, err)

	var toolResultSeg *provider.ModelContextSegment
	for i := range mc.Segments {
		if mc.Segments[i].Kind == provider.SegmentKindToolResult {
			toolResultSeg = &mc.Segments[i]
			break
		}
	}
	require.NotNil(t, toolResultSeg, "expected a persisted tool-result segment")

	// The tool-result block must land after the (cacheable) history turns and before
	// the final user message, and must not be marked cacheable.
	var lastHistoryIdx, firstToolResultIdx, userIdx int
	lastHistoryIdx, firstToolResultIdx, userIdx = -1, -1, -1
	for i, s := range mc.Segments {
		switch s.Kind {
		case provider.SegmentKindHistoryTurn:
			lastHistoryIdx = i
		case provider.SegmentKindToolResult:
			if firstToolResultIdx == -1 {
				firstToolResultIdx = i
			}
			require.False(t, s.Cacheable, "tool-result segments must be non-cacheable")
		case provider.SegmentKindUserMessage:
			userIdx = i
		}
	}
	require.Greater(t, firstToolResultIdx, lastHistoryIdx)
	require.Greater(t, userIdx, firstToolResultIdx)

	joined := ""
	for _, s := range mc.Segments {
		if s.Kind == provider.SegmentKindToolResult {
			joined += s.Content + "\n"
		}
	}
	require.Contains(t, joined, "chunk: the breathprint doc")
	require.Contains(t, joined, tools.RecallToolSpec.Name)
}

func TestMessageContextBuilder_Build_AppendsAdditionalDeveloperContextBeforeUser(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	userID := uuid.New()
	chat := &models.Chat{ID: uuid.New(), SystemPrompt: "be helpful"}
	tel := &telemetry.Telemetry{Logger: zap.NewNop()}
	b, err := newMessageContextBuilder(nil, tel, nil, func(_ context.Context, _, _ uuid.UUID, _ uuid.UUID, _ int, _ *time.Time, _ string) []*models.ChatMessage {
		return nil
	}, nil)
	require.NoError(t, err)

	mc, err := b.build(ctx, messageContextBuildRequest{
		UserID:                     userID,
		Chat:                       chat,
		UserPrompt:                 "final user text",
		AdditionalDeveloperContext: "extra shell guidance",
	})
	require.NoError(t, err)

	var devIdx, userIdx int
	devIdx, userIdx = -1, -1
	for i, s := range mc.Segments {
		if s.Kind == provider.SegmentKindDeveloperContext && s.Content == "extra shell guidance" {
			devIdx = i
		}
		if s.Kind == provider.SegmentKindUserMessage {
			userIdx = i
		}
	}
	require.GreaterOrEqual(t, devIdx, 0, "expected injected developer context segment")
	require.GreaterOrEqual(t, userIdx, 0, "expected user message segment")
	require.Less(t, devIdx, userIdx, "developer guidance must be placed before user message")
}

func TestMessageContextBuilder_SelectCarryOverTurns_InvalidMax(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	b, err := newMessageContextBuilder(nil, &telemetry.Telemetry{Logger: zap.NewNop()}, nil, nil, nil)
	require.NoError(t, err)

	uid, cid := uuid.New(), uuid.New()
	_, err = b.selectCarryOverTurns(ctx, uid, cid, nil, 0, 100, 0, nil, nil, "test")
	require.Error(t, err)
	_, err = b.selectCarryOverTurns(ctx, uid, cid, nil, 1, 0, 0, nil, nil, "test")
	require.Error(t, err)
}

func TestMessageContextBuilder_LoadHistoryOverride_UsedAndNotReversed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	uid, cid := uuid.New(), uuid.New()
	excl := uuid.New()
	tel := &telemetry.Telemetry{Logger: zap.NewNop()}

	var gotExcl uuid.UUID
	b, err := newMessageContextBuilder(nil, tel, nil, func(_ context.Context, _, _ uuid.UUID, excludeMessageID uuid.UUID, _ int, minDate *time.Time, _ string) []*models.ChatMessage {
		gotExcl = excludeMessageID
		return []*models.ChatMessage{
			{Origin: models.MessageOriginUser, Message: "first"},
			{Origin: models.MessageOriginAssistant, Message: "second"},
		}
	}, nil)
	require.NoError(t, err)

	msgs := b.loadHistoryMessages(ctx, uid, cid, &excl, 50, nil, "log")
	require.Equal(t, excl, gotExcl)
	require.Len(t, msgs, 2)
	require.Equal(t, "first", msgs[0].Message)
	require.Equal(t, "second", msgs[1].Message)
}

// fetchRecentMessages is best-effort: a datastore error must not propagate,
// it must surface as an empty slice so callers can keep composing context.
func TestFetchRecentMessages_DatastoreErrorReturnsEmptySlice(t *testing.T) {
	t.Parallel()

	ds, _, cleanup := newTestDatastore(t)
	defer cleanup()

	b := &messageContextBuilder{ds: ds, telemetry: &telemetry.Telemetry{Logger: zap.NewNop()}}

	// No sqlmock expectations are configured, so the underlying query fails
	// immediately, exercising the error/best-effort-empty-slice branch.
	msgs := b.fetchRecentMessages(context.Background(), uuid.New(), uuid.New(), nil, 10, models.ChatMessageFilters{}, "test")
	require.NotNil(t, msgs)
	require.Empty(t, msgs)
}

func TestMessageContextBuilder_GuidedRestoreDoesNotReplayPreCheckpointTurns(t *testing.T) {
	t.Parallel()
	cutoff := time.Now().UTC()
	chat := &models.Chat{
		ID:                uuid.New(),
		RestoreGuidance:   "Omit drafts",
		RestoreBoundaryAt: &cutoff,
		CheckpointSummary: "Approved decision",
		LastCheckpointAt:  &cutoff,
		RehydrationState:  models.RehydrationStateReady,
	}
	// The builder has no datastore: any carry-over query would fail this test.
	// The normal history loader must still run with the checkpoint lower bound.
	b, err := newMessageContextBuilder(nil, &telemetry.Telemetry{Logger: zap.NewNop()}, nil,
		func(_ context.Context, _, _ uuid.UUID, _ uuid.UUID, _ int, minDate *time.Time, _ string) []*models.ChatMessage {
			require.NotNil(t, minDate)
			require.Equal(t, cutoff, *minDate)
			return []*models.ChatMessage{{Origin: models.MessageOriginUser, Message: "New post-restore turn", SentAt: cutoff.Add(time.Second)}}
		}, nil)
	require.NoError(t, err)
	mc, carryOver, history, err := b.buildHistoryContext(context.Background(), uuid.New(), chat, resolveContextBudget(chat), nil, false, "", "")
	require.NoError(t, err)
	require.Empty(t, carryOver)
	require.Len(t, history, 1)
	var joined string
	for _, segment := range mc.Segments {
		joined += segment.Content + "\n"
	}
	require.Contains(t, joined, "Approved decision")
	require.Contains(t, joined, "New post-restore turn")
}
