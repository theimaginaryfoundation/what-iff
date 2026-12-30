package datastore

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	entchatgroup "github.com/theimaginaryfoundation/what-iff/ent/chatgroup"
	entchatgroupscratchpad "github.com/theimaginaryfoundation/what-iff/ent/chatgroupscratchpad"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	entjob "github.com/theimaginaryfoundation/what-iff/ent/job"
	entmemory "github.com/theimaginaryfoundation/what-iff/ent/memory"
	entmood "github.com/theimaginaryfoundation/what-iff/ent/mood"
	"github.com/theimaginaryfoundation/what-iff/ent/personality"
	entsandboxscratchpad "github.com/theimaginaryfoundation/what-iff/ent/sandboxscratchpad"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/exporter"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// accountExportBatchSize bounds per-query rows when walking a user's chats and messages.
const accountExportBatchSize = 200

// HasRecentAccountImport reports whether the user started an account import at or
// after `since`. Used to space out imports, which stage a large upload and run
// expensive expansion/embedding work in the background. An import that failed
// before it restored anything (AccountImportProgress.Result is unset) doesn't
// count, so a user who picked the wrong file can try again right away.
func (d *Datastore) HasRecentAccountImport(ctx context.Context, userID uuid.UUID, since time.Time) (bool, error) {
	jobs, err := d.dbClient.Job.Query().
		Where(
			entjob.JobTypeEQ(models.JobTypeAccountImport),
			entjob.CreatedAtGTE(since),
			entjob.HasOwnerWith(user.ID(userID)),
		).
		Select(entjob.FieldID, entjob.FieldStatus, entjob.FieldProgress).
		All(ctx)
	if err != nil {
		return false, err
	}
	for _, j := range jobs {
		var progress models.AccountImportProgress
		if j.Status != entjob.Status(string(models.JobStatusFailed)) || json.Unmarshal([]byte(j.Progress), &progress) != nil ||
			progress.Phase != models.AccountImportPhaseFailed || progress.Result != nil {
			return true, nil
		}
	}
	return false, nil
}

// ExportConversationInputs assembles all of a user's chats as clean, id-stripped
// exporter.ConversationInput values (the round-trippable conversations.json projection). It holds
// every conversation at once; the account export streams with ForEachExportConversation instead.
func (d *Datastore) ExportConversationInputs(ctx context.Context, userID uuid.UUID) ([]exporter.ConversationInput, error) {
	convs := make([]exporter.ConversationInput, 0)
	err := d.ForEachExportConversation(ctx, userID, func(c exporter.ConversationInput) error {
		convs = append(convs, c)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return convs, nil
}

// ForEachExportConversation calls fn with each of a user's chats as a clean, id-stripped
// exporter.ConversationInput, in (created_at, id) order. Unlike the admin backup, this carries no
// Postgres identity beyond chat.ID (used only as the importer's dedup key), and no
// response_id / read_status / message ids. Chats are paged, so only one page of chat rows and one
// conversation's messages are held at a time. An error from fn stops the walk and is returned.
func (d *Datastore) ForEachExportConversation(ctx context.Context, userID uuid.UUID, fn func(exporter.ConversationInput) error) error {
	var lastCreatedAt time.Time
	var lastChatID uuid.UUID
	hasCursor := false
	for {
		query := d.dbClient.Chat.Query().
			Where(entchat.HasOwnerWith(user.ID(userID)))
		if hasCursor {
			// Keyset on the export order, with the ID tie-breaker for chats created together.
			query = query.Where(
				entchat.Or(
					entchat.CreatedAtGT(lastCreatedAt),
					entchat.And(
						entchat.CreatedAtEQ(lastCreatedAt),
						entchat.IDGT(lastChatID),
					),
				),
			)
		}
		chats, err := query.
			WithPersonality().
			WithModel().
			WithActiveMood(selectMoodID).
			WithGroup().
			Order(ent.Asc(entchat.FieldCreatedAt), ent.Asc(entchat.FieldID)).
			Limit(accountExportBatchSize).
			All(ctx)
		if err != nil {
			return err
		}
		for _, c := range chats {
			conv, err := d.exportConversationInput(ctx, c)
			if err != nil {
				return err
			}
			if err := fn(conv); err != nil {
				return err
			}
		}
		if len(chats) < accountExportBatchSize {
			return nil
		}
		last := chats[len(chats)-1]
		lastCreatedAt = last.CreatedAt
		lastChatID = last.ID
		hasCursor = true
	}
}

// selectMoodID loads only a mode's id: its portrait is stored on the row.
func selectMoodID(q *ent.MoodQuery) { q.Select(entmood.FieldID) }

// exportConversationInput loads one chat's messages and projects it for export.
func (d *Datastore) exportConversationInput(ctx context.Context, c *ent.Chat) (exporter.ConversationInput, error) {
	var personalityID *uuid.UUID
	if c.Edges.Personality != nil {
		id := c.Edges.Personality.ID
		personalityID = &id
	}
	msgs := make([]exporter.MessageInput, 0)
	var last *ent.ChatMessage
	for {
		// Superseded messages (past versions) are left out: the archive has no field for them, so
		// an import would bring them back as live messages.
		query := d.dbClient.ChatMessage.Query().
			Where(chatmessage.HasChatWith(entchat.ID(c.ID)), chatmessage.SupersededAtIsNil())
		if last != nil {
			// A cursor, as an OFFSET scan gets slower as a conversation grows.
			query = query.Where(afterInTranscript(last))
		}
		batch, err := query.
			WithGenerationMood(selectMoodID).
			Order(transcriptOrder()...).
			Limit(accountExportBatchSize).
			All(ctx)
		if err != nil {
			return exporter.ConversationInput{}, err
		}
		if len(batch) == 0 {
			break
		}
		for _, m := range batch {
			msgs = append(msgs, exporter.MessageInput{
				Origin: models.MessageOrigin(m.Origin),
				Text:   m.Message,
				SentAt: m.SentAt,
				MessageExtras: exporter.MessageExtras{
					ExcludeFromMemory:  m.ExcludeFromMemory != nil && *m.ExcludeFromMemory,
					Bookmarked:         m.Bookmarked,
					Model:              m.GenerationModel,
					Personality:        m.GenerationPersonality,
					ModeID:             moodID(m.Edges.GenerationMood),
					FinalRoundOffset:   m.FinalRoundOffset,
					PreambleCommentary: m.PreambleCommentary,
				},
			})
		}
		last = batch[len(batch)-1]
		if len(batch) < accountExportBatchSize {
			break
		}
	}

	sandboxScratchpads, err := d.exportSandboxScratchpads(ctx, c)
	if err != nil {
		return exporter.ConversationInput{}, err
	}

	effort, loop := turnSettingsFromEnt(c.ReasoningEffort, c.AgentLoop).Strings()
	modelName := ""
	if c.Edges.Model != nil {
		modelName = c.Edges.Model.Name
	}
	return exporter.ConversationInput{
		ID:                         c.ID,
		Title:                      c.Name,
		CreatedAt:                  c.CreatedAt,
		Messages:                   msgs,
		PersonalityID:              personalityID,
		CheckpointSummary:          c.CheckpointSummary,
		CheckpointUserMessageCount: c.CheckpointUserMessageCount,
		LastCheckpointAt:           c.LastCheckpointAt,
		DisabledTools:              c.DisabledTools,
		Tags:                       c.Tags,
		IsFavorite:                 c.IsFavorite,
		IsAutoMood:                 c.IsAutoMood,
		ContextScope:               string(models.ContextScope(c.ContextScope).OrDefault()),
		ReasoningEffort:            effort,
		AgentLoop:                  loop,
		SandboxScratchpads:         sandboxScratchpads,
		Folder:                     exportFolder(c.Edges.Group),
		Archived:                   c.Archived,
		NeedsSummary:               c.Source != "" && c.CheckpointSummary == "" && c.RehydrationState != models.RehydrationStateReady,
		VoiceAutoplay:              c.VoiceAutoplay,
		ContextDepth:               contextDepthString(contextDepthFromEnt(c.ContextDepth)),
		Model:                      modelName,
		ActiveModeID:               moodID(c.Edges.ActiveMood),
	}, nil
}

// exportSandboxScratchpads returns the scratchpads a sandboxed chat reads: its own, or its shared
// sandbox's. c has its group loaded.
func (d *Datastore) exportSandboxScratchpads(ctx context.Context, c *ent.Chat) ([]exporter.SandboxScratchpadInput, error) {
	if c.ContextScope != entchat.ContextScopeSandbox {
		return nil, nil
	}
	var out []exporter.SandboxScratchpadInput
	if group := c.Edges.Group; group != nil && group.ContextScope == entchatgroup.ContextScopeSandbox {
		rows, err := d.dbClient.ChatGroupScratchpad.Query().
			Where(entchatgroupscratchpad.GroupID(group.ID)).
			Order(ent.Asc(entchatgroupscratchpad.FieldPersonalityID)).
			All(ctx)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			out = append(out, exporter.SandboxScratchpadInput{PersonalityID: r.PersonalityID, Content: r.Content})
		}
		return out, nil
	}
	rows, err := d.dbClient.SandboxScratchpad.Query().
		Where(entsandboxscratchpad.ChatID(c.ID)).
		Order(ent.Asc(entsandboxscratchpad.FieldPersonalityID)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out = append(out, exporter.SandboxScratchpadInput{PersonalityID: r.PersonalityID, Content: r.Content})
	}
	return out, nil
}

func exportFolder(group *ent.ChatGroup) *exporter.Folder {
	if group == nil {
		return nil
	}
	folder := &exporter.Folder{ID: group.ID, Name: group.Name, Hidden: group.Hidden}
	if group.ContextScope == entchatgroup.ContextScopeSandbox {
		folder.ContextScope = string(group.ContextScope)
	}
	return folder
}

func moodID(m *ent.Mood) *uuid.UUID {
	if m == nil {
		return nil
	}
	return &m.ID
}

func contextDepthString(d *models.ContextDepth) string {
	if d == nil {
		return ""
	}
	return string(*d)
}

// ImportedChatIDsByHash returns destination chat IDs for the supplied stable import hashes. It
// includes chats created by this request and matching chats from an earlier additive import, which
// lets account-memory references be remapped safely in either case.
func (d *Datastore) ImportedChatIDsByHash(ctx context.Context, userID uuid.UUID, hashes []string) (map[string]uuid.UUID, error) {
	out := make(map[string]uuid.UUID, len(hashes))
	for _, chunk := range distinctChunks(hashes) {
		rows, err := d.dbClient.Chat.Query().
			Where(
				entchat.HasOwnerWith(user.ID(userID)),
				entchat.ImportHashIn(chunk...),
			).
			All(ctx)
		if err != nil {
			return nil, err
		}
		for _, c := range rows {
			if c.ImportHash != "" {
				out[c.ImportHash] = c.ID
			}
		}
	}
	return out, nil
}

// ExportPersonalityInputs returns the user's personalities as allowlisted projection inputs
// (the scratchpad with its earlier states; images are in the files export).
func (d *Datastore) ExportPersonalityInputs(ctx context.Context, userID uuid.UUID) ([]exporter.PersonalityInput, error) {
	rows, err := d.dbClient.Personality.Query().
		Where(personality.HasUserWith(user.ID(userID))).
		WithCard().
		Order(ent.Asc(personality.FieldCreatedAt), ent.Asc(personality.FieldID)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	var modelIDs []uuid.UUID
	for _, p := range rows {
		if p.VoiceModelID != nil {
			modelIDs = append(modelIDs, *p.VoiceModelID)
		}
		if p.BackgroundModelID != nil {
			modelIDs = append(modelIDs, *p.BackgroundModelID)
		}
	}
	modelNames, err := d.modelNames(ctx, modelIDs)
	if err != nil {
		return nil, err
	}
	out := make([]exporter.PersonalityInput, 0, len(rows))
	for _, p := range rows {
		m := toPersonalityModel(p)
		in := exporter.PersonalityInput{
			ID:              p.ID,
			Name:            p.Name,
			SystemPrompt:    p.SystemPrompt,
			Scratchpad:      p.Scratchpad,
			AutoPinMemories: p.AutoPinMemories,
			CreatedAt:       p.CreatedAt,
			UpdatedAt:       p.UpdatedAt,

			ScratchpadUpdatePrompt: p.ScratchpadUpdatePrompt,
			AccentColor:            m.AccentColor,
			ThumbnailCircle:        m.ThumbnailCircle,
			ExpressionsEnabled:     p.ExpressionsEnabled,
			ImageStyle:             p.ImageStyle,
			ContextDepth:           contextDepthString(m.ContextDepth),
		}
		// A voice whose model row is gone has no name to travel by.
		if v := m.Voice; v != nil && modelNames[v.ModelID] != "" {
			in.Voice = &exporter.PersonalityVoice{Model: modelNames[v.ModelID], Voice: v.Voice, Style: v.Style, Autoplay: v.Autoplay}
		}
		if p.BackgroundModelID != nil {
			in.BackgroundModel = modelNames[*p.BackgroundModelID]
		}
		in.ReasoningEffort, in.AgentLoop = turnSettingsFromEnt(p.ReasoningEffort, p.AgentLoop).Strings()
		if p.Edges.Card != nil {
			in.CharacterCard = p.Edges.Card.Data
			in.OmittedCardFields = p.Edges.Card.OmittedFields
		}
		out = append(out, in)
	}
	return out, nil
}

// ExportMemoryRecords returns all of a user's memories as clean records (no embeddings). Reuses
// toMemoryRecord so the exported memory files match the memory-ZIP export shape.
func (d *Datastore) ExportMemoryRecords(ctx context.Context, userID uuid.UUID) ([]models.MemoryRecord, error) {
	rows, err := d.dbClient.Memory.Query().
		Where(entmemory.HasOwnerWith(user.ID(userID))).
		WithChat().
		Order(ent.Asc(entmemory.FieldCreatedAt), ent.Asc(entmemory.FieldID)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]models.MemoryRecord, 0, len(rows))
	for _, m := range rows {
		out = append(out, toMemoryRecord(m))
	}
	return out, nil
}

// ExportAccountIdentity returns the email and username for a user, used to stamp the export manifest
// and address the completion email.
func (d *Datastore) ExportAccountIdentity(ctx context.Context, userID uuid.UUID) (email, username string, err error) {
	u, err := d.dbClient.User.Query().Where(user.ID(userID)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return "", "", ErrUserNotFound
		}
		return "", "", err
	}
	return u.Email, u.Username, nil
}
