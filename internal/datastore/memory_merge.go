package datastore

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/sql"
	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/embedding"
	"github.com/theimaginaryfoundation/what-iff/ent/memory"
	entmerge "github.com/theimaginaryfoundation/what-iff/ent/memorymergeevent"
	entschema "github.com/theimaginaryfoundation/what-iff/ent/schema"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/i18n"
	"github.com/theimaginaryfoundation/what-iff/internal/memoryutil"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"github.com/google/uuid"
	"github.com/pgvector/pgvector-go"
	"go.uber.org/zap"
)

// MemoryMergeInput is one group of memories that say the same thing, to be stored as one.
type MemoryMergeInput struct {
	ChatID uuid.UUID
	Group  models.MemoryMergeGroupProposal
	// DuplicatesFolded counts every time the fact was seen in the group, the survivor included.
	DuplicatesFolded int
	// SurvivorMemoryID is the stored memory the group is folded into. Without one the group is all
	// new, and is stored as a new memory.
	SurvivorMemoryID *uuid.UUID
	// AbsorbMemoryIDs are the stored duplicates of the survivor, soft-retired by the fold. A starred
	// one is not absorbed, whatever the caller planned: it stays active and is left out of the fold.
	AbsorbMemoryIDs []uuid.UUID
	// Embedding embeds Group.CanonicalContent. With no survivor it embeds the new row. With a
	// survivor it lets the fold adopt the canonical phrasing (see decideSurvivorRewrite); without it
	// the survivor keeps its wording. The datastore never calls the embedding API itself.
	Embedding []float32
	// NewMemberOrigin is the provenance and speaker of the group's new (not yet stored) members,
	// already combined across them (models.MergeOrigins); nil when it has none. A new memory is
	// created with it; a fold combines it with the survivor's and the absorbed members' origins
	// (external if any member is, a speaker only when all agree).
	NewMemberOrigin     *models.MemoryOrigin
	ActivePersonalityID uuid.UUID
	SourceMembers       []models.MemoryMergeSourceMember
	CompactionEventID   *uuid.UUID
	// ChatMemoriesOnly confines the merge to the asking chat. It is the datastore-level guard for
	// sandboxed chats, whatever the caller's plan says:
	//   - it may not fold, rewrite, retire or relink a memory made elsewhere (the owner's, or another
	//     conversation's): any such member makes the call fail with ErrMemoryOutsideChat before
	//     anything is written;
	//   - a memory it creates is Chat-scoped, whatever scope the group asks for.
	ChatMemoriesOnly bool
}

// ensureMemoriesCreatedInChatTx fails with ErrMemoryOutsideChat when any of ids is one of the
// user's memories that is not chatID's own (memoryOfChat: created in it and Chat- or
// Summary-scoped). IDs that do not exist are ignored (the writes that follow treat them as
// no-ops).
func ensureMemoriesCreatedInChatTx(ctx context.Context, tx *ent.Tx, userID, chatID uuid.UUID, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	outside, err := tx.Memory.Query().
		Where(
			memory.IDIn(ids...),
			memory.HasOwnerWith(user.ID(userID)),
			memory.Not(memoryOfChat(chatID)),
		).
		Count(ctx)
	if err != nil {
		return err
	}
	if outside > 0 {
		return ErrMemoryOutsideChat
	}
	return nil
}

// PersistMemoryMergeGroup writes one merge grouping using only known memory IDs from
// thread context (no duplicate scans).
func (d *Datastore) PersistMemoryMergeGroup(ctx context.Context, userID uuid.UUID, in MemoryMergeInput) (*models.Memory, error) {
	if strings.TrimSpace(in.Group.CanonicalContent) == "" {
		return nil, nil
	}
	in.DuplicatesFolded = max(in.DuplicatesFolded, 1)

	return inTxResult(ctx, d, func(tx *ent.Tx) (*models.Memory, error) {
		if in.ChatMemoriesOnly {
			storedIDs := in.AbsorbMemoryIDs
			if isSetID(in.SurvivorMemoryID) {
				storedIDs = append([]uuid.UUID{*in.SurvivorMemoryID}, storedIDs...)
			}
			if err := ensureMemoriesCreatedInChatTx(ctx, tx, userID, in.ChatID, storedIDs); err != nil {
				return nil, err
			}
		}
		if isSetID(in.SurvivorMemoryID) {
			return d.foldIntoSurvivorTx(ctx, tx, userID, in)
		}
		if in.Group.Confidence == "" {
			in.Group.Confidence = models.MemoryConfidenceMedium
		}
		return d.createMergedMemoryTx(ctx, tx, userID, in)
	})
}

func isSetID(id *uuid.UUID) bool {
	return id != nil && *id != uuid.Nil
}

// checkpointScope is where a checkpoint's new memory goes: Chat, unless it was meant for the account
// and may leave the chat.
func checkpointScope(scope string, chatMemoriesOnly bool) memory.Scope {
	if scope == string(memory.ScopeUser) && !chatMemoriesOnly {
		return memory.ScopeUser
	}
	return memory.ScopeChat
}

func (d *Datastore) foldIntoSurvivorTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, in MemoryMergeInput) (*models.Memory, error) {
	if err := lockFoldGroupTx(ctx, tx, userID, *in.SurvivorMemoryID, in.AbsorbMemoryIDs); err != nil {
		return nil, err
	}
	// Lock the survivor for the rest of the transaction so a concurrent user edit or star
	// cannot land between this read and the fold's write (and be overwritten by it).
	survivor, err := tx.Memory.Query().
		Where(
			memory.ID(*in.SurvivorMemoryID),
			memory.HasOwnerWith(user.ID(userID)),
			memory.StatusEQ(memory.StatusActive),
		).
		Modify(lockRowsForUpdate).
		Only(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrMemoryNotFound
	}
	if err != nil {
		return nil, err
	}
	absorb, starred, err := lockAbsorbableMemoriesTx(ctx, tx, userID, survivor.ID, in.AbsorbMemoryIDs)
	if err != nil {
		return nil, err
	}
	sourceMembers := in.SourceMembers
	if len(starred) > 0 {
		d.logger.Info("memory fold left starred memories active",
			zap.Int("starred", len(starred)),
			zap.String("survivor_memory_id", survivor.ID.String()),
			zap.String("user_id", userID.String()),
		)
		if len(absorb) == 0 && in.NewMemberOrigin == nil {
			// Only starred memories were left to absorb, so there is nothing to fold.
			return toMemoryModel(survivor), nil
		}
		sourceMembers = withoutSourceMembers(sourceMembers, starred)
	}

	origins, absorbedConfidence, err := absorbedMemoryTraitsTx(ctx, tx, userID, survivor.ID, absorb)
	if err != nil {
		return nil, err
	}
	if in.NewMemberOrigin != nil {
		origins = append(origins, *in.NewMemberOrigin)
	}
	now := time.Now().UTC()
	absorbed, err := retireAbsorbedMemoriesTx(ctx, tx, userID, survivor.ID, absorb, now)
	if err != nil {
		return nil, err
	}
	return d.writeFoldTx(ctx, tx, userID, survivor, memoryFold{
		canonical:          in.Group.CanonicalContent,
		embedding:          in.Embedding,
		confidence:         in.Group.Confidence, // empty is unknown: the stored values decide
		absorbedConfidence: absorbedConfidence,
		confidenceLowered:  in.Group.ConfidenceLowered,
		// DuplicatesFolded has the survivor in it, whose own count already covers it, and the starred
		// memories that were left out.
		observations:      max(in.DuplicatesFolded-1-len(starred), 0),
		absorbed:          absorbed,
		origins:           origins,
		sourceMembers:     sourceMembers,
		compactionEventID: in.CompactionEventID,
		now:               now,
	})
}

// LinkGroupNewMember is a freshly-extracted memory that will be created and then cross-referenced
// into a link group. Embedding is created by the caller (agent) so the new row stays searchable.
type LinkGroupNewMember struct {
	Content    string
	Confidence models.MemoryConfidence
	Embedding  []float32
	// Origin is the new member's provenance and speaker; the zero value is a user memory. Linking
	// never changes the origin of any existing member.
	Origin models.MemoryOrigin
}

// MemoryLinkInput is one group of memories that belong together but say different things.
type MemoryLinkInput struct {
	ChatID uuid.UUID
	// Scope is the group's, given to the members it creates.
	Scope string
	// Label says what the members have in common.
	Label               string
	ExistingMemberIDs   []uuid.UUID
	NewMembers          []LinkGroupNewMember
	ActivePersonalityID uuid.UUID
	SourceMembers       []models.MemoryMergeSourceMember
	CompactionEventID   *uuid.UUID
	// ChatMemoriesOnly confines the link to the asking chat, as MemoryMergeInput.ChatMemoriesOnly does
	// a merge.
	ChatMemoriesOnly bool
}

// PersistMemoryLinkGroup cross-references related-but-distinct memories — the same topic or event
// accessed through different functional registers (technical / emotional / narrative / question /
// metaphor) — under one shared link_group_id. Unlike a merge, NOTHING is folded or de-indexed:
// new members are created as normal active memories and every member keeps its own surface and
// embedding. Reverting a link only withdraws the cross-reference (see undoLinkGroup); the
// memories themselves persist.
//
// V1 simplifications (documented priors): a memory belongs to at most one link group, so linking
// overwrites any prior link_group_id on existing members, and revert clears to null rather than
// restoring a prior group. New members are auto-pinned to activePersonalityID under the same rule
// as any other new memory (autoPinPersonalityIDTx); existing members are never repinned.
//
// An existing member that is no longer active is left out. When that leaves fewer than two members
// there is nothing to link: a new one is still saved, as an ordinary memory, and no event is
// recorded (the returned event is nil).
func (d *Datastore) PersistMemoryLinkGroup(ctx context.Context, userID uuid.UUID, in MemoryLinkInput) (*models.MemoryMergeEvent, error) {
	if len(in.NewMembers) == 0 && len(in.ExistingMemberIDs) < 2 {
		// A link needs at least two surfaces to relate, and there is no new one to save.
		return nil, nil
	}

	return inTxResult(ctx, d, func(tx *ent.Tx) (*models.MemoryMergeEvent, error) {
		if in.ChatMemoriesOnly {
			if err := ensureMemoriesCreatedInChatTx(ctx, tx, userID, in.ChatID, in.ExistingMemberIDs); err != nil {
				return nil, err
			}
		}
		existing, gone, err := lockLinkableMemoriesTx(ctx, tx, userID, in.ExistingMemberIDs)
		if err != nil {
			return nil, err
		}
		var linkGroupID *uuid.UUID
		if len(existing)+len(in.NewMembers) >= 2 {
			id := uuid.New()
			linkGroupID = &id
		} else if len(in.NewMembers) == 0 {
			return nil, nil
		}

		now := time.Now().UTC()
		created, err := d.createLinkMembersTx(ctx, tx, userID, in, linkGroupID, now)
		if err != nil {
			return nil, err
		}
		var event *ent.MemoryMergeEvent
		if linkGroupID != nil {
			if len(existing) > 0 {
				if err := tx.Memory.Update().
					Where(memory.IDIn(existing...)).
					SetLinkGroupID(*linkGroupID).
					SetUpdatedAt(now).
					Exec(ctx); err != nil {
					return nil, err
				}
			}
			// Anchor the event on the first member; link events retire nothing, so this is only a handle.
			anchor := existing
			if len(created) > 0 {
				anchor = []uuid.UUID{created[0].ID}
			}
			event, err = tx.MemoryMergeEvent.Create().
				SetUserID(userID).
				SetSurvivorMemoryID(anchor[0]).
				SetMergeType(entmerge.MergeTypeLink).
				SetLinkGroupID(*linkGroupID).
				SetContent(in.Label).
				SetDuplicatesFolded(0).
				SetSourceMembers(toEntSourceMembers(withoutSourceMembers(in.SourceMembers, gone))).
				SetNillableCompactionEventID(in.CompactionEventID).
				SetCreatedAt(now).
				SetUpdatedAt(now).
				Save(ctx)
			if err != nil {
				return nil, err
			}
		}
		if err := d.attachCreatedMemoriesTx(ctx, tx, userID, in.CompactionEventID, created); err != nil {
			return nil, err
		}
		return toMemoryMergeEventModel(event), nil
	})
}

// createLinkMembersTx saves the link's new members, in the group when there is one. They follow the
// same auto-pin rule as any other new memory; existing members keep whatever pin they already have.
func (d *Datastore) createLinkMembersTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, in MemoryLinkInput, linkGroupID *uuid.UUID, now time.Time) ([]*ent.Memory, error) {
	if len(in.NewMembers) == 0 {
		return nil, nil
	}
	scope := checkpointScope(in.Scope, in.ChatMemoriesOnly)
	pinned := d.autoPinPersonalityIDTx(ctx, tx, scope, in.ActivePersonalityID)
	created := make([]*ent.Memory, 0, len(in.NewMembers))
	for _, member := range in.NewMembers {
		confidence := member.Confidence
		if confidence == "" {
			confidence = models.MemoryConfidenceMedium
		}
		mem, err := saveCheckpointMemoryTx(ctx, tx, checkpointMemory{
			ownerID:     userID,
			chatID:      in.ChatID,
			scope:       scope,
			pinned:      pinned,
			content:     member.Content,
			embedding:   member.Embedding,
			confidence:  confidence,
			origin:      member.Origin,
			linkGroupID: linkGroupID,
			now:         now,
		})
		if err != nil {
			return nil, err
		}
		created = append(created, mem)
	}
	return created, nil
}

// checkpointMemory is a memory a checkpoint found in the conversation and stores as new.
type checkpointMemory struct {
	ownerID     uuid.UUID
	chatID      uuid.UUID
	scope       memory.Scope
	pinned      *uuid.UUID
	content     string
	embedding   []float32
	confidence  models.MemoryConfidence
	origin      models.MemoryOrigin
	linkGroupID *uuid.UUID
	chain       *entschema.MemoryChainMetadata
	now         time.Time
}

func saveCheckpointMemoryTx(ctx context.Context, tx *ent.Tx, m checkpointMemory) (*ent.Memory, error) {
	create := tx.Memory.Create().
		SetContent(m.content).
		SetScope(m.scope).
		SetType(memory.TypeContext).
		SetStatus(memory.StatusActive).
		SetConfidence(m.confidence.Float()).
		SetProvenance(memory.Provenance(m.origin.Provenance.OrDefault())).
		SetNillableSourceSpeaker(m.origin.SpeakerPtr()).
		SetNillableSourcePlatform(m.origin.PlatformPtr()).
		SetNillablePinnedPersonalityID(m.pinned).
		SetNillableLinkGroupID(m.linkGroupID).
		SetOwnerID(m.ownerID).
		SetCreatedAt(m.now).
		SetUpdatedAt(m.now)
	if m.scope == memory.ScopeChat {
		create.SetChatID(m.chatID)
	}
	if m.chain != nil {
		create.SetChainMetadata(m.chain)
	}
	saved, err := create.Save(ctx)
	if err != nil {
		return nil, err
	}
	if len(m.embedding) > 0 {
		if err := tx.Embedding.Create().
			SetEmbedding(pgvector.NewVector(m.embedding)).
			SetMemoryID(saved.ID).
			Exec(ctx); err != nil {
			return nil, err
		}
	}
	return saved, nil
}

// attachCreatedMemoriesTx adds the new memories to the checkpoint's audit row, when there is one.
// Best effort: the memories are kept even if that row is gone.
func (d *Datastore) attachCreatedMemoriesTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, compactionEventID *uuid.UUID, created []*ent.Memory) error {
	if !isSetID(compactionEventID) || len(created) == 0 {
		return nil
	}
	items := make([]models.CompactionLoadedMemory, len(created))
	for i, mem := range created {
		items[i] = models.CompactionLoadedMemory{
			MemoryID:   &mem.ID,
			Content:    mem.Content,
			Scope:      string(mem.Scope),
			Confidence: mem.Confidence,
		}
	}
	err := d.appendCompactionEventCreatedMemoriesTx(ctx, tx, userID, *compactionEventID, items)
	if errors.Is(err, ErrCompactionEventNotFound) {
		d.logger.Warn("compaction event missing while attaching created memories",
			zap.String("compaction_event_id", compactionEventID.String()),
			zap.Int("memories", len(created)),
			zap.String("user_id", userID.String()),
		)
		return nil
	}
	return err
}

// lockLinkableMemoriesTx locks the memories a link is about to relate for the rest of the transaction
// and returns those that are the user's and still active, once each and in the order given, with the
// rest in gone.
func lockLinkableMemoriesTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, ids []uuid.UUID) (active []uuid.UUID, gone map[uuid.UUID]struct{}, err error) {
	if len(ids) == 0 {
		return nil, nil, nil
	}
	rows, err := tx.Memory.Query().
		Where(
			memory.IDIn(ids...),
			memory.HasOwnerWith(user.ID(userID)),
			memory.StatusEQ(memory.StatusActive),
		).
		Modify(lockRowsForUpdate).
		All(ctx)
	if err != nil {
		return nil, nil, err
	}
	found := make(map[uuid.UUID]bool, len(rows))
	for _, row := range rows {
		found[row.ID] = true
	}
	gone = make(map[uuid.UUID]struct{})
	for _, id := range ids {
		if !found[id] {
			gone[id] = struct{}{}
		} else if !slices.Contains(active, id) {
			active = append(active, id)
		}
	}
	return active, gone, nil
}

// lockRowsForUpdate is a query modifier that locks the selected rows until the transaction ends
// (SELECT ... FOR UPDATE). Only Postgres gets the clause: SQLite, which the datastore tests run
// on, has no row locks and rejects FOR UPDATE, and it serializes writers per database anyway.
func lockRowsForUpdate(s *sql.Selector) {
	if s.Dialect() == dialect.Postgres {
		s.ForUpdate()
	}
}

// memoryFold is what a fold adds to its survivor.
type memoryFold struct {
	canonical string
	// embedding embeds canonical; without it the survivor is never rewritten.
	embedding  []float32
	confidence models.MemoryConfidence
	// absorbedConfidence is the highest stored confidence among the absorbed memories.
	absorbedConfidence float64
	// confidenceLowered says confidence is a deliberate downgrade
	// (models.MemoryMergeGroupProposal.ConfidenceLowered).
	confidenceLowered bool
	// observations is how many more times the fact was seen, the survivor's own not included.
	observations int
	// absorbed are the memories this fold retired (retireAbsorbedMemoriesTx), recorded for undo.
	absorbed []entschema.MemoryMergeAbsorbedMember
	// origins are the origins of the group's other members (absorbed and new); the survivor
	// is external when any of them is.
	origins           []models.MemoryOrigin
	sourceMembers     []models.MemoryMergeSourceMember
	compactionEventID *uuid.UUID
	now               time.Time
}

// survivorRewriteDecision is the outcome of decideSurvivorRewrite; non-rewrite values double as
// log reasons.
type survivorRewriteDecision string

const (
	survivorRewrite            survivorRewriteDecision = "rewrite"
	survivorKeepSameContent    survivorRewriteDecision = "same_content"
	survivorKeepStarred        survivorRewriteDecision = "starred"
	survivorKeepNoNewEmbedding survivorRewriteDecision = "no_embedding"
)

// decideSurvivorRewrite is the fold rewrite rule (#249). A fold replaces the survivor's content
// with the merger's canonical phrasing only when ALL of these hold:
//  1. The canonical content differs from the survivor's after NormalizeContentForDedupe. A
//     difference in case or whitespace alone keeps the stored wording.
//  2. The survivor is not starred. Starring is the user's explicit "keep this" signal, so an
//     automatic merge never rewords a starred memory; the fold still bumps its tally and retires
//     the absorbed duplicates. There is no author field yet; when one exists, user-authored
//     memories should get the same protection here.
//  3. The caller supplied an embedding of the canonical content. Content and embedding change
//     together or not at all, otherwise recall would match the old wording to the new text.
func decideSurvivorRewrite(existing *ent.Memory, canonical string, canonicalEmbedding []float32) survivorRewriteDecision {
	normalized := memoryutil.NormalizeContentForDedupe(canonical)
	if normalized == "" || normalized == memoryutil.NormalizeContentForDedupe(existing.Content) {
		return survivorKeepSameContent
	}
	if existing.Starred {
		return survivorKeepStarred
	}
	if len(canonicalEmbedding) == 0 {
		return survivorKeepNoNewEmbedding
	}
	return survivorRewrite
}

// writeFoldTx updates the survivor and records the fold, with what undoing it needs to put back.
func (d *Datastore) writeFoldTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, survivor *ent.Memory, fold memoryFold) (*models.Memory, error) {
	priorConfidence := models.ClampConfidence(survivor.Confidence)
	snapshot := &entschema.MemoryMergeUndoSnapshot{
		PriorConfidence:          priorConfidence,
		PriorChainMetadata:       survivor.ChainMetadata,
		PriorChainMetadataWasNil: survivor.ChainMetadata == nil,
		Version:                  entschema.MemoryMergeUndoSnapshotVersion,
		CanonicalContent:         strings.TrimSpace(fold.canonical),
		AbsorbedMembers:          fold.absorbed,
	}
	update := tx.Memory.UpdateOneID(survivor.ID).
		SetUpdatedAt(fold.now).
		SetConfidence(d.foldedConfidence(survivor.ID, priorConfidence, fold)).
		SetChainMetadata(foldedChain(survivor.ChainMetadata, fold.observations, fold.now))
	foldOrigin(survivor, fold.origins, update, snapshot)

	switch decision := decideSurvivorRewrite(survivor, fold.canonical, fold.embedding); decision {
	case survivorRewrite:
		priorVector, hadEmbedding, err := replaceMemoryEmbeddingTx(ctx, tx, survivor.ID, fold.embedding)
		if err != nil {
			return nil, err
		}
		snapshot.ContentRewritten = true
		snapshot.PriorContent = survivor.Content
		snapshot.PriorEmbedding = priorVector
		snapshot.PriorEmbeddingMissing = !hadEmbedding
		update.SetContent(snapshot.CanonicalContent)
	case survivorKeepStarred, survivorKeepNoNewEmbedding:
		d.logger.Info("memory fold kept the survivor's wording instead of the canonical content",
			zap.String("reason", string(decision)),
			zap.String("memory_id", survivor.ID.String()),
			zap.String("user_id", userID.String()),
		)
	}
	updated, err := update.Save(ctx)
	if err != nil {
		return nil, err
	}

	// content is the survivor's text AFTER the fold, i.e. the canonical phrasing when rewritten;
	// the snapshot keeps the proposal even when the survivor declined it.
	if err := tx.MemoryMergeEvent.Create().
		SetUserID(userID).
		SetSurvivorMemoryID(survivor.ID).
		SetMergeType(entmerge.MergeTypeFoldLive).
		SetContent(updated.Content).
		SetDuplicatesFolded(fold.observations).
		SetSourceMembers(toEntSourceMembers(fold.sourceMembers)).
		SetSnapshot(snapshot).
		SetNillableCompactionEventID(fold.compactionEventID).
		SetCreatedAt(fold.now).
		SetUpdatedAt(fold.now).
		Exec(ctx); err != nil {
		return nil, err
	}
	return toMemoryModel(updated), nil
}

// foldedConfidence is the survivor's confidence after a fold. Repetition is corroboration, so it keeps
// the highest in its group. Only a merge pass that found the members disagreeing lowers it.
func (d *Datastore) foldedConfidence(survivorID uuid.UUID, prior float64, fold memoryFold) float64 {
	highest := max(prior, models.ClampConfidence(fold.absorbedConfidence))
	if highest == 0 {
		// Saved while saves left confidence unset, by an instance older than
		// database.BackfillMemoryConfidence; a downgrade must not keep it at 0.
		highest = models.DefaultMemoryConfidence
	}
	if !fold.confidenceLowered {
		return models.HigherConfidence(highest, fold.confidence)
	}
	lowered := min(highest, fold.confidence.Float())
	// Logged so how often a real model lowers a group can be watched.
	d.logger.Info("memory fold lowered the survivor's confidence because its members disagree",
		zap.String("survivor_memory_id", survivorID.String()),
		zap.Float64("highest", highest),
		zap.Float64("confidence", lowered),
	)
	return lowered
}

// foldedChain is the survivor's tally after a fold. duplicate_count is the confidence signal (how many
// times this fact has been observed). The survivor itself always stands for at least one observation,
// even a legacy row with no chain metadata. The first and last three times it was seen are kept.
//
// An absorbed member that carried a count of its own is counted as one observation, not as its count.
func foldedChain(prior *entschema.MemoryChainMetadata, observations int, now time.Time) *entschema.MemoryChainMetadata {
	chain := &entschema.MemoryChainMetadata{DuplicateCount: 1 + observations}
	seen := []time.Time{now}
	if prior != nil {
		chain.DuplicateCount = max(prior.DuplicateCount, 1) + observations
		chain.MergedFromMemoryIDs = slices.Clone(prior.MergedFromMemoryIDs)
		seen = slices.Concat(seen, prior.VerifiedTimestampsFirst, prior.VerifiedTimestampsLast)
	}
	slices.SortFunc(seen, time.Time.Compare)
	keep := min(len(seen), 3)
	chain.VerifiedTimestampsFirst = seen[:keep:keep]
	chain.VerifiedTimestampsLast = seen[len(seen)-keep:]
	return chain
}

// foldOrigin makes the survivor external when any member of its group is, and keeps a speaker or
// platform only when every member names the same one (models.MergeOrigins). Without other members
// nothing changes.
func foldOrigin(survivor *ent.Memory, others []models.MemoryOrigin, update *ent.MemoryUpdateOne, snapshot *entschema.MemoryMergeUndoSnapshot) {
	if len(others) == 0 {
		return
	}
	prior := models.OriginFrom(models.MemoryProvenance(survivor.Provenance), survivor.SourceSpeaker, survivor.SourcePlatform)
	folded := models.MergeOrigins(append([]models.MemoryOrigin{prior}, others...)...)
	if folded.Provenance == prior.Provenance &&
		sameString(folded.SpeakerPtr(), prior.SpeakerPtr()) &&
		sameString(folded.PlatformPtr(), prior.PlatformPtr()) {
		return
	}
	snapshot.OriginChanged = true
	snapshot.PriorProvenance = string(prior.Provenance)
	snapshot.PriorSourceSpeaker = prior.SpeakerPtr()
	snapshot.PriorSourcePlatform = prior.PlatformPtr()
	snapshot.FoldedProvenance = string(folded.Provenance)
	setMemoryOrigin(update, folded.Provenance, folded.SpeakerPtr(), folded.PlatformPtr())
}

func setMemoryOrigin(update *ent.MemoryUpdateOne, provenance models.MemoryProvenance, speaker, platform *string) {
	update.SetProvenance(memory.Provenance(provenance))
	if speaker != nil {
		update.SetSourceSpeaker(*speaker)
	} else {
		update.ClearSourceSpeaker()
	}
	if platform != nil {
		update.SetSourcePlatform(*platform)
	} else {
		update.ClearSourcePlatform()
	}
}

// errDuplicateMemoryEmbedding means a memory has more than one embedding row. Embeddings are keyed
// by memory ID, so this is a data bug; replaceMemoryEmbeddingTx refuses to guess which row a fold
// snapshots (and undo restores) and fails the transaction instead.
var errDuplicateMemoryEmbedding = errors.New("memory has more than one embedding row")

// replaceMemoryEmbeddingTx points memoryID's embedding at vector, creating the row when the memory
// had none. It returns the previous vector (nil when there was none) and whether a row existed, so
// a fold can snapshot it for undo. A memory has at most one embedding row; more than one returns
// errDuplicateMemoryEmbedding with nothing written, so the snapshot always matches what is replaced.
func replaceMemoryEmbeddingTx(ctx context.Context, tx *ent.Tx, memoryID uuid.UUID, vector []float32) ([]float32, bool, error) {
	rows, err := tx.Embedding.Query().
		Where(embedding.HasMemoryWith(memory.ID(memoryID))).
		All(ctx)
	if err != nil {
		return nil, false, err
	}
	if len(rows) == 0 {
		// Key the new row by the memory ID (as account import and SetMemoryEmbedding do), so a
		// concurrent writer for the same memory conflicts on the primary key and upserts instead of
		// leaving a second embedding row.
		if err := tx.Embedding.Create().
			SetID(memoryID).
			SetEmbedding(pgvector.NewVector(vector)).
			SetMemoryID(memoryID).
			OnConflictColumns(embedding.FieldID).
			UpdateNewValues().
			Exec(ctx); err != nil {
			return nil, false, err
		}
		return nil, false, nil
	}
	if len(rows) > 1 {
		return nil, false, fmt.Errorf("%w: memory %s has %d", errDuplicateMemoryEmbedding, memoryID, len(rows))
	}
	prior := append([]float32(nil), rows[0].Embedding.Slice()...)
	if _, err := tx.Embedding.Update().
		Where(embedding.HasMemoryWith(memory.ID(memoryID))).
		SetEmbedding(pgvector.NewVector(vector)).
		Save(ctx); err != nil {
		return nil, false, err
	}
	return prior, true, nil
}

// sameString reports whether two stored values (a speaker, a platform) are the same: both nil,
// or equal.
func sameString(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// absorbedMemoryTraitsTx returns what the survivor takes from the memories a fold is about to
// absorb: the origin (provenance and speaker) of each, and the highest confidence among them. It
// reads the user's own rows in ids, never the survivor. The caller holds their locks
// (lockAbsorbableMemoriesTx), so no edit can raise a confidence between this read and the retire.
func absorbedMemoryTraitsTx(ctx context.Context, tx *ent.Tx, userID, survivorID uuid.UUID, ids []uuid.UUID) (origins []models.MemoryOrigin, confidence float64, err error) {
	if len(ids) == 0 {
		return nil, 0, nil
	}
	rows, err := tx.Memory.Query().
		Where(
			memory.IDIn(ids...),
			memory.IDNEQ(survivorID),
			memory.HasOwnerWith(user.ID(userID)),
		).
		Select(memory.FieldProvenance, memory.FieldSourceSpeaker, memory.FieldSourcePlatform, memory.FieldConfidence).
		All(ctx)
	if err != nil {
		return nil, 0, err
	}
	origins = make([]models.MemoryOrigin, 0, len(rows))
	for _, row := range rows {
		confidence = max(confidence, row.Confidence)
		origins = append(origins, models.OriginFrom(models.MemoryProvenance(row.Provenance), row.SourceSpeaker, row.SourcePlatform))
	}
	return origins, confidence, nil
}

// lockFoldGroupTx locks a fold's survivor and other members in ID order, before anything locks them
// one by one. Two transactions over the same memories (merges that chose different survivors, or a
// merge and an undo) then wait for each other instead of deadlocking.
func lockFoldGroupTx(ctx context.Context, tx *ent.Tx, userID, survivorID uuid.UUID, others []uuid.UUID) error {
	if len(others) == 0 {
		return nil // one row has no order
	}
	query := tx.Memory.Query().
		Where(
			memory.IDIn(append([]uuid.UUID{survivorID}, others...)...),
			memory.HasOwnerWith(user.ID(userID)),
		).
		Order(memory.ByID())
	query.Modify(lockRowsForUpdate)
	_, err := query.IDs(ctx)
	return err
}

// lockAbsorbableMemoriesTx locks the memories a fold is about to absorb for the rest of the
// transaction and splits off the starred ones (kept), which a fold never retires. Checking under
// the lock is what respects a star added after the merge was planned.
func lockAbsorbableMemoriesTx(ctx context.Context, tx *ent.Tx, userID, survivorID uuid.UUID, ids []uuid.UUID) (absorb []uuid.UUID, kept map[uuid.UUID]struct{}, err error) {
	if len(ids) == 0 {
		return nil, nil, nil
	}
	rows, err := tx.Memory.Query().
		Where(
			memory.IDIn(ids...),
			memory.IDNEQ(survivorID),
			memory.HasOwnerWith(user.ID(userID)),
		).
		Modify(lockRowsForUpdate).
		All(ctx)
	if err != nil {
		return nil, nil, err
	}
	kept = make(map[uuid.UUID]struct{})
	for _, row := range rows {
		if row.Starred {
			kept[row.ID] = struct{}{}
		}
	}
	for _, id := range ids {
		if _, starred := kept[id]; !starred {
			absorb = append(absorb, id)
		}
	}
	return absorb, kept, nil
}

// withoutSourceMembers returns members without the stored memories in drop.
func withoutSourceMembers(members []models.MemoryMergeSourceMember, drop map[uuid.UUID]struct{}) []models.MemoryMergeSourceMember {
	out := make([]models.MemoryMergeSourceMember, 0, len(members))
	for _, member := range members {
		if member.MemoryID != nil {
			if _, ok := drop[*member.MemoryID]; ok {
				continue
			}
		}
		out = append(out, member)
	}
	return out
}

// retireAbsorbedMemoriesTx sets the memories a fold absorbs to inactive and returns each one's
// prior status for the undo snapshot. Only rows the user owns are touched, and never the survivor.
// Callers pass ids through lockAbsorbableMemoriesTx first, so none is starred.
//
// Embeddings are deliberately KEPT (#250). Recall only searches active memories
// (GetRelatedMemories and GetRelatedSummaryMemories both filter status=active), so an inactive row
// with an embedding is already invisible, and undo can make it visible again exactly, without
// re-embedding.
func retireAbsorbedMemoriesTx(ctx context.Context, tx *ent.Tx, userID, survivorID uuid.UUID, ids []uuid.UUID, now time.Time) ([]entschema.MemoryMergeAbsorbedMember, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := tx.Memory.Query().
		Where(
			memory.IDIn(ids...),
			memory.IDNEQ(survivorID),
			memory.HasOwnerWith(user.ID(userID)),
		).
		All(ctx)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	priorStatus := make(map[uuid.UUID]memory.Status, len(rows))
	for _, row := range rows {
		priorStatus[row.ID] = row.Status
	}
	// Keep the caller's order (stable audit rows) and drop repeats.
	absorbed := make([]entschema.MemoryMergeAbsorbedMember, 0, len(rows))
	retiredIDs := make([]uuid.UUID, 0, len(rows))
	for _, id := range ids {
		status, ok := priorStatus[id]
		if !ok {
			continue
		}
		delete(priorStatus, id)
		absorbed = append(absorbed, entschema.MemoryMergeAbsorbedMember{MemoryID: id, PriorStatus: string(status)})
		retiredIDs = append(retiredIDs, id)
	}
	if _, err := tx.Memory.Update().
		Where(memory.IDIn(retiredIDs...)).
		SetStatus(memory.StatusInactive).
		SetUpdatedAt(now).
		Save(ctx); err != nil {
		return nil, err
	}
	return absorbed, nil
}

// createMergedMemoryTx stores a group with no survivor. It is not a merge interaction: no stored
// memory changed. So it writes no merge event, and is listed with the memories the checkpoint created.
func (d *Datastore) createMergedMemoryTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, in MemoryMergeInput) (*models.Memory, error) {
	scope := checkpointScope(in.Group.Scope, in.ChatMemoriesOnly)
	mem := checkpointMemory{
		ownerID:    userID,
		chatID:     in.ChatID,
		scope:      scope,
		pinned:     d.autoPinPersonalityIDTx(ctx, tx, scope, in.ActivePersonalityID),
		content:    in.Group.CanonicalContent,
		embedding:  in.Embedding,
		confidence: in.Group.Confidence,
		now:        time.Now().UTC(),
	}
	if in.NewMemberOrigin != nil {
		mem.origin = *in.NewMemberOrigin
	}
	if in.DuplicatesFolded > 1 {
		mem.chain = foldedChain(nil, in.DuplicatesFolded-1, mem.now)
	}
	saved, err := saveCheckpointMemoryTx(ctx, tx, mem)
	if err != nil {
		return nil, err
	}
	if err := d.attachCreatedMemoriesTx(ctx, tx, userID, in.CompactionEventID, []*ent.Memory{saved}); err != nil {
		return nil, err
	}
	return toMemoryModel(saved), nil
}

func (d *Datastore) ListMemoryMergeEvents(ctx context.Context, userID uuid.UUID, pageNum, pageSize int, filters models.MemoryMergeEventFilters) (*models.PaginatedResponse, error) {
	if pageNum < 1 {
		pageNum = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}

	// Merge history is relationships that changed existing agent state (folds + links).
	// Legacy create-type rows are hidden; new memories belong on CompactionEvent.created_memories.
	query := d.dbClient.MemoryMergeEvent.Query().
		Where(
			entmerge.UserIDEQ(userID),
			entmerge.MergeTypeNEQ(entmerge.MergeTypeCreate),
		).
		// The id breaks ties between events of one merge, so paging neither skips nor repeats one.
		Order(ent.Desc(entmerge.FieldCreatedAt, entmerge.FieldID))

	if filters.Query != nil && *filters.Query != "" {
		query = query.Where(entmerge.ContentContainsFold(*filters.Query))
	}
	if filters.SurvivorMemoryID != nil {
		query = query.Where(entmerge.SurvivorMemoryIDEQ(*filters.SurvivorMemoryID))
	}
	if filters.MinDate != nil {
		query = query.Where(entmerge.CreatedAtGTE(*filters.MinDate))
	}
	if filters.MaxDate != nil {
		query = query.Where(entmerge.CreatedAtLTE(*filters.MaxDate))
	}
	if filters.ExcludeReverted {
		query = query.Where(entmerge.RevertedAtIsNil())
	}
	if filters.OnlyChatID != nil {
		// Only folds whose survivor memory is the chat's own (created in it and Chat-scoped, as
		// memoryOfChat): a link's members can come from anywhere, so link events are left out. The
		// survivor id is a plain column (no edge), hence the subquery on the memories table.
		chatID := *filters.OnlyChatID
		query = query.Where(
			entmerge.MergeTypeEQ(entmerge.MergeTypeFoldLive),
			func(s *sql.Selector) {
				t := sql.Table(memory.Table)
				s.Where(sql.In(
					s.C(entmerge.FieldSurvivorMemoryID),
					sql.Select(t.C(memory.FieldID)).From(t).Where(sql.And(
						sql.EQ(t.C(memory.ChatColumn), chatID),
						sql.In(t.C(memory.FieldScope), memory.ScopeChat, memory.ScopeSummary),
					)),
				))
			},
		)
	}

	totalCount, err := query.Clone().Count(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("count.failed", "Entity", "memory_merge_events"), zap.Error(err))
		return nil, err
	}

	offset := (pageNum - 1) * pageSize
	rows, err := query.Offset(offset).Limit(pageSize).All(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "memory_merge_events"), zap.Error(err))
		return nil, err
	}

	results := make([]any, len(rows))
	for i, row := range rows {
		results[i] = toMemoryMergeEventModel(row)
	}

	return &models.PaginatedResponse{
		Results:    results,
		TotalCount: totalCount,
		Page:       pageNum,
	}, nil
}

func toMemoryMergeEventModel(row *ent.MemoryMergeEvent) *models.MemoryMergeEvent {
	if row == nil {
		return nil
	}
	event := &models.MemoryMergeEvent{
		ID:               row.ID,
		SurvivorMemoryID: row.SurvivorMemoryID,
		MergeType:        models.MemoryMergeType(row.MergeType),
		Content:          row.Content,
		DuplicatesFolded: row.DuplicatesFolded,
		CreatedAt:        row.CreatedAt,
		UpdatedAt:        row.UpdatedAt,
	}
	if row.RevertedAt != nil {
		t := row.RevertedAt.UTC()
		event.RevertedAt = &t
	}
	if row.LinkGroupID != nil {
		lg := *row.LinkGroupID
		event.LinkGroupID = &lg
	}
	if row.CompactionEventID != nil {
		ce := *row.CompactionEventID
		event.CompactionEventID = &ce
	}
	if len(row.SourceMembers) > 0 {
		event.SourceMembers = sourceMembersToModel(row.SourceMembers)
	}
	if row.Snapshot != nil && row.Snapshot.Archival != nil {
		// An archive event's snapshot holds only the archival; there is no fold state to show.
		r := row.Snapshot.Archival
		event.Archival = &models.MemoryArchival{PersonalityID: r.PersonalityID, ChatID: r.ChatID, Reason: r.Reason}
	} else if row.Snapshot != nil {
		event.Snapshot = &models.MemoryMergeUndoSnapshot{
			PriorConfidence:          row.Snapshot.PriorConfidence,
			PriorChainMetadataWasNil: row.Snapshot.PriorChainMetadataWasNil,
		}
		if row.Snapshot.PriorChainMetadata != nil {
			event.Snapshot.PriorChainMetadata = chainMetadataToModel(row.Snapshot.PriorChainMetadata)
		}
	}
	return event
}

var ErrMemoryMergeEventNotFound = fmt.Errorf("memory merge event not found")
var ErrMemoryMergeAlreadyReverted = fmt.Errorf("memory merge event already reverted")

func (d *Datastore) UndoMemoryMergeEvent(ctx context.Context, userID, eventID uuid.UUID) (*models.MemoryMergeEvent, error) {
	return inTxResult(ctx, d, func(tx *ent.Tx) (*models.MemoryMergeEvent, error) {
		event, err := tx.MemoryMergeEvent.Query().
			Where(entmerge.ID(eventID), entmerge.UserIDEQ(userID)).
			Only(ctx)
		if ent.IsNotFound(err) {
			return nil, ErrMemoryMergeEventNotFound
		}
		if err != nil {
			return nil, err
		}
		if event.RevertedAt != nil {
			return nil, ErrMemoryMergeAlreadyReverted
		}

		now := time.Now().UTC()
		switch event.MergeType {
		case entmerge.MergeTypeCreate:
			err = undoCreateMerge(ctx, tx, userID, event.SurvivorMemoryID)
		case entmerge.MergeTypeFoldLive:
			err = d.undoFoldLiveMerge(ctx, tx, userID, event)
		case entmerge.MergeTypeLink:
			err = undoLinkGroup(ctx, tx, userID, event)
		case entmerge.MergeTypeArchive:
			err = undoArchiveMemory(ctx, tx, userID, event)
		default:
			err = fmt.Errorf("unsupported merge type: %s", event.MergeType)
		}
		if err != nil {
			return nil, err
		}

		reverted, err := tx.MemoryMergeEvent.UpdateOneID(event.ID).
			SetRevertedAt(now).
			SetUpdatedAt(now).
			Save(ctx)
		if err != nil {
			return nil, err
		}
		return toMemoryMergeEventModel(reverted), nil
	})
}

// undoLinkGroup withdraws the cross-reference created by a link event: every member carrying this
// link_group_id is unlinked (set back to null). The memories themselves — including any created by
// the link — remain as standalone rows; only the relationship is removed.
func undoLinkGroup(ctx context.Context, tx *ent.Tx, userID uuid.UUID, event *ent.MemoryMergeEvent) error {
	if event.LinkGroupID == nil {
		return fmt.Errorf("link event missing link_group_id")
	}
	_, err := tx.Memory.Update().
		Where(
			memory.LinkGroupID(*event.LinkGroupID),
			memory.HasOwnerWith(user.ID(userID)),
		).
		ClearLinkGroupID().
		SetUpdatedAt(time.Now().UTC()).
		Save(ctx)
	return err
}

func undoCreateMerge(ctx context.Context, tx *ent.Tx, userID, survivorID uuid.UUID) error {
	exists, err := tx.Memory.Query().
		Where(
			memory.ID(survivorID),
			memory.HasOwnerWith(user.ID(userID)),
		).
		Exist(ctx)
	if err != nil {
		return err
	}
	if !exists {
		return ErrMemoryNotFound
	}

	if _, err := tx.Embedding.Delete().
		Where(embedding.HasMemoryWith(memory.ID(survivorID))).
		Exec(ctx); err != nil {
		return err
	}
	return tx.Memory.DeleteOneID(survivorID).Exec(ctx)
}

// undoFoldLiveMerge reverts a fold_live event: the survivor gets back its confidence, chain
// metadata and, when the fold rewrote it, its content and embedding; every absorbed memory gets
// back its prior status.
//
// Events written before the snapshot was versioned (Version 0) carry no absorbed-member list, so
// the absorbed set is read from source_members (stored rows other than the survivor) and only rows
// still inactive are reactivated. Those older folds hard-deleted the absorbed embeddings, so a
// reactivated row may have none; it is logged so a backfill can re-embed it, rather than failing
// the undo or calling the embedding API from the datastore.
func (d *Datastore) undoFoldLiveMerge(ctx context.Context, tx *ent.Tx, userID uuid.UUID, event *ent.MemoryMergeEvent) error {
	snap := event.Snapshot
	if snap == nil {
		return fmt.Errorf("merge event missing undo snapshot")
	}

	var others []uuid.UUID
	for _, member := range snap.AbsorbedMembers {
		others = append(others, member.MemoryID)
	}
	for _, member := range event.SourceMembers { // where a legacy event keeps them
		if member.MemoryID != nil {
			others = append(others, *member.MemoryID)
		}
	}
	if err := lockFoldGroupTx(ctx, tx, userID, event.SurvivorMemoryID, others); err != nil {
		return err
	}

	survivorQuery := tx.Memory.Query().
		Where(
			memory.ID(event.SurvivorMemoryID),
			memory.HasOwnerWith(user.ID(userID)),
		)
	survivorQuery.Modify(lockRowsForUpdate)
	entMemory, err := survivorQuery.Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return ErrMemoryNotFound
		}
		return err
	}

	// A 0 was recorded while saves left confidence unset (database.BackfillMemoryConfidence); do
	// not bring it back.
	priorConfidence := snap.PriorConfidence
	if priorConfidence == 0 {
		priorConfidence = models.DefaultMemoryConfidence
	}

	now := time.Now().UTC()
	update := tx.Memory.UpdateOneID(entMemory.ID).
		SetUpdatedAt(now).
		SetConfidence(priorConfidence)

	// Put the survivor's provenance, speaker and platform back, unless the user re-labelled the
	// memory since.
	if snap.OriginChanged && snap.FoldedProvenance != "" &&
		string(entMemory.Provenance) == snap.FoldedProvenance &&
		memory.ProvenanceValidator(memory.Provenance(snap.PriorProvenance)) == nil {
		setMemoryOrigin(update, models.MemoryProvenance(snap.PriorProvenance), snap.PriorSourceSpeaker, snap.PriorSourcePlatform)
	}

	if !snap.PriorChainMetadataWasNil && snap.PriorChainMetadata != nil {
		update.SetChainMetadata(snap.PriorChainMetadata)
	} else {
		update.ClearChainMetadata()
	}

	if snap.ContentRewritten {
		// Only put the prior wording back while the survivor still holds the fold's text
		// (event.Content). If the user edited it, or a later fold rewrote it, that newer text wins:
		// the rest of the fold is still undone, but the content and its embedding are left alone.
		if entMemory.Content == event.Content {
			update.SetContent(snap.PriorContent)
			if err := restoreSurvivorEmbeddingTx(ctx, tx, entMemory.ID, snap); err != nil {
				return err
			}
		} else {
			d.logger.Warn("fold undo kept the survivor's content: it changed after the fold",
				zap.String("merge_event_id", event.ID.String()),
				zap.String("memory_id", entMemory.ID.String()),
				zap.String("user_id", userID.String()),
			)
		}
	}

	if _, err := update.Save(ctx); err != nil {
		return err
	}

	return d.restoreAbsorbedMemoriesTx(ctx, tx, userID, event, string(entMemory.Scope), now)
}

// restoreSurvivorEmbeddingTx puts back the survivor's pre-rewrite embedding from the snapshot, or
// removes the rewrite's embedding when the survivor had none before.
func restoreSurvivorEmbeddingTx(ctx context.Context, tx *ent.Tx, memoryID uuid.UUID, snap *entschema.MemoryMergeUndoSnapshot) error {
	if snap.PriorEmbeddingMissing || len(snap.PriorEmbedding) == 0 {
		_, err := tx.Embedding.Delete().
			Where(embedding.HasMemoryWith(memory.ID(memoryID))).
			Exec(ctx)
		return err
	}
	_, _, err := replaceMemoryEmbeddingTx(ctx, tx, memoryID, snap.PriorEmbedding)
	return err
}

// restoreAbsorbedMemoriesTx returns each memory the fold retired to its prior status.
// survivorScope is the survivor's current scope, used only to pick a legacy event's absorbed set.
func (d *Datastore) restoreAbsorbedMemoriesTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, event *ent.MemoryMergeEvent, survivorScope string, now time.Time) error {
	byStatus := make(map[memory.Status][]uuid.UUID)
	legacy := event.Snapshot.Version < entschema.MemoryMergeUndoSnapshotVersion
	if legacy {
		// Pre-versioned events: absorbed rows were active candidates when folded.
		for _, id := range legacyAbsorbedMemoryIDs(event, survivorScope) {
			byStatus[memory.StatusActive] = append(byStatus[memory.StatusActive], id)
		}
	} else {
		for _, member := range event.Snapshot.AbsorbedMembers {
			status := memory.Status(member.PriorStatus)
			if memory.StatusValidator(status) != nil {
				status = memory.StatusActive
			}
			byStatus[status] = append(byStatus[status], member.MemoryID)
		}
	}

	var reactivated []uuid.UUID
	for status, ids := range byStatus {
		q := tx.Memory.Update().
			Where(
				memory.IDIn(ids...),
				memory.HasOwnerWith(user.ID(userID)),
			)
		if legacy {
			// Without a recorded prior status, only undo the fold's own effect.
			q = q.Where(memory.StatusEQ(memory.StatusInactive))
		}
		q = q.SetStatus(status).SetUpdatedAt(now)
		if status == memory.StatusActive {
			// An active memory carries no agent-archive marks (ADR 0x036): a member an agent
			// archived after this fold comes back as an ordinary active memory, and its archive
			// event is closed so Merge history can't undo it on top of the fold undo.
			q = q.ClearArchivedAt().ClearArchivedByPersonalityID().ClearArchivedByChatID()
		} else {
			// The user brought it back and starred it since; undo does not retire it again.
			q = q.Where(memory.Starred(false))
		}
		if _, err := q.Save(ctx); err != nil {
			return err
		}
		if status == memory.StatusActive {
			for _, id := range ids {
				if err := closeArchiveEventsTx(ctx, tx, userID, id, now); err != nil {
					return err
				}
			}
			reactivated = append(reactivated, ids...)
		}
	}
	if len(reactivated) == 0 {
		return nil
	}
	return d.warnOfMissingEmbeddingsTx(ctx, tx, userID, event.ID, reactivated)
}

// warnOfMissingEmbeddingsTx logs the reactivated memories that have no embedding. Folds before #250
// hard-deleted absorbed embeddings, and a memory without one is active but invisible to recall until
// something re-embeds it.
func (d *Datastore) warnOfMissingEmbeddingsTx(ctx context.Context, tx *ent.Tx, userID, eventID uuid.UUID, reactivated []uuid.UUID) error {
	unembedded, err := tx.Memory.Query().
		Where(
			memory.IDIn(reactivated...),
			memory.HasOwnerWith(user.ID(userID)),
			memory.StatusEQ(memory.StatusActive),
			memoryHasNoEmbedding(),
		).
		IDs(ctx)
	if err != nil {
		return err
	}
	if len(unembedded) > 0 {
		d.logger.Warn("fold undo reactivated memories that have no embedding; they need a backfill re-embed before recall can find them",
			zap.String("merge_event_id", eventID.String()),
			zap.String("user_id", userID.String()),
			zap.Stringers("memory_ids", unembedded),
		)
	}
	return nil
}

// legacyAbsorbedMemoryIDs derives the absorbed set of a pre-versioned fold_live event from its
// source_members. It mirrors the old fold's rule (survivorMemoryIDForGroup in the agent): only
// stored members in the group's scope were absorbed, and the survivor's scope is the group's scope.
// That scope is read from the survivor's own source member, falling back to fallbackScope (the
// survivor row's current scope) when the event did not list it.
func legacyAbsorbedMemoryIDs(event *ent.MemoryMergeEvent, fallbackScope string) []uuid.UUID {
	groupScope := fallbackScope
	for _, member := range event.SourceMembers {
		if member.MemoryID != nil && *member.MemoryID == event.SurvivorMemoryID && member.Scope != "" {
			groupScope = member.Scope
			break
		}
	}
	seen := map[uuid.UUID]struct{}{event.SurvivorMemoryID: {}}
	var ids []uuid.UUID
	for _, member := range event.SourceMembers {
		if member.IsNew || member.MemoryID == nil || *member.MemoryID == uuid.Nil {
			continue
		}
		if !strings.EqualFold(member.Scope, groupScope) {
			continue
		}
		if _, dup := seen[*member.MemoryID]; dup {
			continue
		}
		seen[*member.MemoryID] = struct{}{}
		ids = append(ids, *member.MemoryID)
	}
	return ids
}

func toEntSourceMembers(members []models.MemoryMergeSourceMember) []entschema.MemoryMergeSourceMember {
	if len(members) == 0 {
		return nil
	}
	out := make([]entschema.MemoryMergeSourceMember, len(members))
	for i, member := range members {
		out[i] = entschema.MemoryMergeSourceMember{
			Content:    member.Content,
			Scope:      member.Scope,
			Confidence: string(member.Confidence),
			MemoryID:   member.MemoryID,
			IsNew:      member.IsNew,
		}
	}
	return out
}

func sourceMembersToModel(members []entschema.MemoryMergeSourceMember) []models.MemoryMergeSourceMember {
	if len(members) == 0 {
		return nil
	}
	out := make([]models.MemoryMergeSourceMember, len(members))
	for i, member := range members {
		out[i] = models.MemoryMergeSourceMember{
			Content:    member.Content,
			Scope:      member.Scope,
			Confidence: models.MemoryConfidence(member.Confidence),
			MemoryID:   member.MemoryID,
			IsNew:      member.IsNew,
		}
	}
	return out
}
