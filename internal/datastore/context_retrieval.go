package datastore

import (
	"context"
	"fmt"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	"github.com/pgvector/pgvector-go"
	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/agententity"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	entchatmessage "github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	entchatmessagecontextitem "github.com/theimaginaryfoundation/what-iff/ent/chatmessagecontextitem"
	"github.com/theimaginaryfoundation/what-iff/ent/embedding"
	entfileattachment "github.com/theimaginaryfoundation/what-iff/ent/fileattachment"
	"github.com/theimaginaryfoundation/what-iff/ent/memory"
	entpersonality "github.com/theimaginaryfoundation/what-iff/ent/personality"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// Reads behind pre-turn retrieval (ADR 0x056). Each applies the same visibility rules as the agent
// tool that would fetch the item in full (entity_get, find_context, agent_file_read), so retrieval
// never shows a conversation more than its tools could.

// agentEntityKeysMax bounds the keys one GetVisibleAgentEntitiesByKeys call looks up.
const agentEntityKeysMax = 50

// GetVisibleAgentEntitiesByKeys returns, with their bodies, the live entities a conversation with
// activePersonalityID sees whose normalized key is in keys (normalized here; invalid keys are
// skipped). A key held both globally and by the personality returns the pinned entity, the one
// entity_get reads. Missing keys are simply absent. The result follows the order of keys.
func (d *Datastore) GetVisibleAgentEntitiesByKeys(ctx context.Context, userID, activePersonalityID uuid.UUID, keys []string) ([]*models.AgentEntity, error) {
	norm := make([]string, 0, min(len(keys), agentEntityKeysMax))
	seen := make(map[string]bool, len(keys))
	for _, k := range keys {
		n, err := models.NormalizeEntityKey(k)
		if err != nil || seen[n] {
			continue
		}
		seen[n] = true
		norm = append(norm, n)
		if len(norm) == agentEntityKeysMax {
			break
		}
	}
	if len(norm) == 0 {
		return nil, nil
	}
	rows, err := d.dbClient.AgentEntity.Query().
		Where(visibleAgentEntities(userID, activePersonalityID), agententity.KeyIn(norm...)).
		All(ctx)
	if err != nil {
		d.logger.Error("failed to get entities by key", zap.Error(err))
		return nil, err
	}
	byKey := make(map[string]*ent.AgentEntity, len(rows))
	for _, row := range rows {
		if cur, ok := byKey[row.Key]; !ok || (cur.PinnedPersonalityID == nil && row.PinnedPersonalityID != nil) {
			byKey[row.Key] = row
		}
	}
	out := make([]*models.AgentEntity, 0, len(byKey))
	for _, k := range norm {
		if row, ok := byKey[k]; ok {
			m := toAgentEntityModel(row)
			m.UserID = userID
			out = append(out, m)
		}
	}
	return out, nil
}

// GetRelatedPersonalitySummaries returns checkpoint summaries of the personality's other
// conversations, ranked by vector distance to queryEmbedding and above the memory relevance
// floor, at most limit (clamped to [1, 5]). It leaves out excludeChatID (the conversation
// asking, whose own summary is already in its context), sandboxed conversations (strangers may
// talk in them), and summaries of relay threads (what other people said, unverified): find_context
// can still reach those when the agent chooses to. A personality of uuid.Nil returns nothing:
// another persona's conversations are never surfaced unasked (ADR 0x056 §6).
func (d *Datastore) GetRelatedPersonalitySummaries(ctx context.Context, userID, personalityID, excludeChatID uuid.UUID, queryEmbedding []float32, limit int) ([]*models.Memory, error) {
	if personalityID == uuid.Nil || len(queryEmbedding) == 0 {
		return nil, nil
	}
	limit = max(1, min(limit, 5))
	vectorStr := pgvector.NewVector(queryEmbedding).String()
	chatFilter := entchat.And(
		entchat.HasPersonalityWith(entpersonality.ID(personalityID)),
		entchat.ContextScopeEQ(entchat.ContextScopeAccount),
	)
	if excludeChatID != uuid.Nil {
		chatFilter = entchat.And(chatFilter, entchat.IDNEQ(excludeChatID))
	}
	rows, err := d.dbClient.Embedding.Query().
		Where(embedding.HasMemoryWith(
			memory.HasOwnerWith(user.ID(userID)),
			memory.StatusEQ(memory.StatusActive),
			memory.ScopeEQ(memory.ScopeSummary),
			memory.ProvenanceEQ(memory.ProvenanceUser),
			memory.HasChatWith(chatFilter),
		)).
		Where(func(s *sql.Selector) {
			s.Where(sql.ExprP(fmt.Sprintf("embedding <-> '%s' <= %f", vectorStr, MemoryRelevanceThreshold)))
		}).
		Order(func(s *sql.Selector) {
			s.OrderExpr(sql.Expr(fmt.Sprintf("embedding <-> '%s'", vectorStr)))
		}).
		Limit(limit).
		WithMemory(func(q *ent.MemoryQuery) { q.WithChat() }).
		All(ctx)
	if err != nil {
		d.logger.Error("failed to search personality summaries", zap.Error(err))
		return nil, err
	}
	out := make([]*models.Memory, 0, len(rows))
	for _, row := range rows {
		if row.Edges.Memory == nil {
			continue
		}
		m := toMemoryModel(row.Edges.Memory)
		if rel, ok := embeddingCosineRelevance(queryEmbedding, row.Embedding); ok {
			m.Relevance = &rel
		}
		out = append(out, m)
	}
	return out, nil
}

// agentFilePointerScanMax bounds the agent files ListPersonalityAgentFiles reads.
const agentFilePointerScanMax = 200

// ListPersonalityAgentFiles returns the agent files the personality wrote (or, for a conversation
// with no personality, that chatID wrote), most recently changed first, at most limit (clamped to
// [1, 200]). Only the row is read, never the content.
func (d *Datastore) ListPersonalityAgentFiles(ctx context.Context, userID, personalityID, chatID uuid.UUID, limit int) ([]*models.FileAttachment, error) {
	limit = max(1, min(limit, agentFilePointerScanMax))
	q := d.dbClient.FileAttachment.Query().
		Where(entfileattachment.HasOwnerWith(user.ID(userID)), entfileattachment.OriginEQ(entfileattachment.OriginAgent))
	switch {
	case personalityID != uuid.Nil:
		q = q.Where(entfileattachment.CreatedByPersonalityID(personalityID))
	case chatID != uuid.Nil:
		q = q.Where(entfileattachment.CreatedByPersonalityIDIsNil(), entfileattachment.CreatedByChatID(chatID))
	default:
		return nil, nil
	}
	rows, err := q.
		Order(func(s *sql.Selector) {
			s.OrderExpr(sql.Expr(fmt.Sprintf("COALESCE(%s, %s) DESC", s.C(entfileattachment.FieldUpdatedAt), s.C(entfileattachment.FieldCreatedAt))))
		}).
		Limit(limit).
		WithOwner().
		All(ctx)
	if err != nil {
		d.logger.Error("failed to list personality agent files", zap.Error(err))
		return nil, err
	}
	out := make([]*models.FileAttachment, 0, len(rows))
	for _, row := range rows {
		out = append(out, toFileAttachmentModel(row))
	}
	return out, nil
}

// ListChatRetrievedRefs returns the refs of the retrieved context items (ADR 0x056) on the chat's
// newest messageLimit messages sent at or after since (all of them when since is nil), skipping
// superseded ones: the same window the turn's history replays. Pre-turn retrieval leaves these out,
// so its budget goes to material the conversation does not already carry.
func (d *Datastore) ListChatRetrievedRefs(ctx context.Context, userID, chatID uuid.UUID, since *time.Time, messageLimit int, exclude uuid.UUID) ([]string, error) {
	if messageLimit <= 0 {
		return nil, nil
	}
	q := d.dbClient.ChatMessage.Query().Where(
		entchatmessage.HasChatWith(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID))),
		entchatmessage.SupersededAtIsNil(),
	)
	if since != nil {
		q = q.Where(entchatmessage.SentAtGTE(*since))
	}
	// The turn's own message isn't history: a retry would otherwise count the items it already
	// carries as in the window, fetch none, and save the message without them.
	if exclude != uuid.Nil {
		q = q.Where(entchatmessage.IDNEQ(exclude))
	}
	ids, err := q.Order(ent.Desc(entchatmessage.FieldSentAt), ent.Desc(entchatmessage.FieldID)).Limit(messageLimit).IDs(ctx)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	return d.dbClient.ChatMessageContextItem.Query().
		Where(
			entchatmessagecontextitem.HasChatMessageWith(entchatmessage.IDIn(ids...)),
			entchatmessagecontextitem.RefNEQ(""),
		).
		Unique(true).
		Select(entchatmessagecontextitem.FieldRef).
		Strings(ctx)
}
