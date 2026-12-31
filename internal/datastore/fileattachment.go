package datastore

import (
	"context"
	"regexp"
	"sort"
	"strings"

	"entgo.io/ent/dialect/sql"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/chat"
	entchatmessage "github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	entfileattachment "github.com/theimaginaryfoundation/what-iff/ent/fileattachment"
	"github.com/theimaginaryfoundation/what-iff/ent/personality"
	"github.com/theimaginaryfoundation/what-iff/ent/personalityexpression"
	"github.com/theimaginaryfoundation/what-iff/ent/predicate"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/i18n"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// Convert from Ent FileAttachment to model
func toFileAttachmentModel(e *ent.FileAttachment) *models.FileAttachment {
	if e == nil {
		return nil
	}

	userID := uuid.Nil
	if e.Edges.Owner != nil {
		userID = e.Edges.Owner.ID
	}

	fileAttachmentModel := models.FileAttachment{
		ID:          e.ID,
		UserID:      userID,
		Name:        e.Name,
		FileType:    e.FileType,
		Description: e.Description,
		S3Key:       e.S3Key,
		Folder:      e.Folder,
		ContextOnly: e.ContextOnly,
		OriginalID:  e.OriginalID,
		CreatedAt:   e.CreatedAt,

		Origin:                 models.FileOrigin(e.Origin),
		SkillID:                e.SkillID,
		SizeBytes:              e.SizeBytes,
		CreatedByPersonalityID: e.CreatedByPersonalityID,
		CreatedByChatID:        e.CreatedByChatID,
		UpdatedAt:              e.UpdatedAt,
		ContentVersion:         e.ContentVersion,
		ContentSHA256:          e.ContentSha256,
	}

	if e.FileID != "" {
		fileAttachmentModel.FileID = &e.FileID
	}
	if e.ChunkStatus != nil {
		fileAttachmentModel.ChunkStatus = string(*e.ChunkStatus)
	}

	if e.Edges.ChatMessage != nil {
		chatMessageID := e.Edges.ChatMessage.ID
		fileAttachmentModel.ChatMessageID = &chatMessageID
		if e.Edges.ChatMessage.Edges.Chat != nil {
			chatID := e.Edges.ChatMessage.Edges.Chat.ID
			fileAttachmentModel.ChatID = &chatID
		}
	}
	if e.Edges.Personality != nil {
		personalityID := e.Edges.Personality.ID
		fileAttachmentModel.PersonalityID = &personalityID
		fileAttachmentModel.Personalities = []models.FileAttachmentPersonalityRef{
			{
				ID:   e.Edges.Personality.ID,
				Name: e.Edges.Personality.Name,
			},
		}
	}
	fileAttachmentModel.Source = classifyFileAttachmentSource(e)

	return &fileAttachmentModel
}

// generatedUnlinkedImageName matches the fixed names used by generation
// pipelines that persist images without a chat message: expression grid cells
// (expression_grid_generation.go) and personality portraits
// (personality_portrait_generation.go).
var generatedUnlinkedImageName = regexp.MustCompile(`(?i)^(expression-[a-z0-9_-]+|personality-portrait)\.png$`)

// classifyFileAttachmentSource derives the gallery Generated/Imported class.
// A linked chat message is decisive: assistant-origin messages carry tool and
// ritual output, user-origin messages carry the user's own uploads. Unlinked
// rows are generated only when they carry a generation pipeline's fixed name;
// everything else (gallery imports, personality uploads) is imported. Returns
// "" when the chat message edge was not eager-loaded, since the origin is then
// unknown.
func classifyFileAttachmentSource(e *ent.FileAttachment) models.FileAttachmentSource {
	msg, err := e.Edges.ChatMessageOrErr()
	if ent.IsNotLoaded(err) {
		return ""
	}
	if msg != nil {
		if msg.Origin == entchatmessage.OriginAssistant {
			return models.FileAttachmentSourceGenerated
		}
		return models.FileAttachmentSourceImported
	}
	if e.Origin == entfileattachment.OriginAgent {
		return models.FileAttachmentSourceGenerated
	}
	if strings.HasPrefix(strings.ToLower(e.FileType), models.ImageMIMEPrefix) &&
		generatedUnlinkedImageName.MatchString(strings.TrimSpace(e.Name)) {
		return models.FileAttachmentSourceGenerated
	}
	return models.FileAttachmentSourceImported
}

// excludeReferenceCopies keeps only the earliest row per (owner, s3_key).
// CreateFileAttachmentReference clones s3_key onto a new row each time a
// gallery image is reused in a chat; without this the gallery lists those
// clones (whose chat/personality links differ from the original, so they
// classify differently) and per-page dedupe cannot see across page boundaries.
// Rows with an empty/NULL s3_key never match and are always kept.
//
// Context-only rows (CreateContextReference) are reference copies by definition and are always
// left out, even once the original is deleted and they are the earliest row for their key. For the
// same reason they never count as the earlier row: the surviving chat copy is the file then.
func excludeReferenceCopies() predicate.FileAttachment {
	notACopy := func(s *sql.Selector) {
		s.Where(sql.P(func(b *sql.Builder) {
			b.WriteString("NOT EXISTS (SELECT 1 FROM ")
			b.WriteString(entfileattachment.Table)
			b.WriteString(" AS fa_orig WHERE fa_orig.")
			b.WriteString(entfileattachment.OwnerColumn)
			b.WriteString(" = ")
			b.WriteString(s.C(entfileattachment.OwnerColumn))
			b.WriteString(" AND fa_orig.")
			b.WriteString(entfileattachment.FieldS3Key)
			b.WriteString(" = ")
			b.WriteString(s.C(entfileattachment.FieldS3Key))
			b.WriteString(" AND ")
			b.WriteString(s.C(entfileattachment.FieldS3Key))
			b.WriteString(" <> '' AND NOT fa_orig.")
			b.WriteString(entfileattachment.FieldContextOnly)
			b.WriteString(" AND (fa_orig.")
			b.WriteString(entfileattachment.FieldCreatedAt)
			b.WriteString(" < ")
			b.WriteString(s.C(entfileattachment.FieldCreatedAt))
			b.WriteString(" OR (fa_orig.")
			b.WriteString(entfileattachment.FieldCreatedAt)
			b.WriteString(" = ")
			b.WriteString(s.C(entfileattachment.FieldCreatedAt))
			b.WriteString(" AND fa_orig.")
			b.WriteString(entfileattachment.FieldID)
			b.WriteString(" < ")
			b.WriteString(s.C(entfileattachment.FieldID))
			b.WriteString(")))")
		}))
	}
	return entfileattachment.And(entfileattachment.ContextOnly(false), notACopy)
}

// CreateFileAttachment persists a new file attachment to the datastore
func (d *Datastore) CreateFileAttachment(ctx context.Context, userID uuid.UUID, fileAttachment models.FileAttachment) (*models.FileAttachment, error) {
	return inTxResult(ctx, d, func(tx *ent.Tx) (*models.FileAttachment, error) {
		if err := d.ensureUserExistsTx(ctx, tx, userID); err != nil {
			return nil, err
		}
		folder, err := newFileFolder(fileAttachment)
		if err != nil {
			return nil, err
		}
		if fileAttachment.PersonalityID != nil {
			if err := ensureUserOwnsPersonality(ctx, tx, userID, *fileAttachment.PersonalityID); err != nil {
				return nil, err
			}
		}

		saved, err := newFileAttachmentCreate(tx, userID, fileAttachment, folder).Save(ctx)
		if err != nil {
			d.logger.Error(i18n.T1("create.failed", "Entity", "file attachment"), zap.Error(err))
			return nil, err
		}
		row, err := tx.FileAttachment.Query().
			Where(entfileattachment.ID(saved.ID)).
			WithOwner().
			WithChatMessage().
			WithPersonality().
			Only(ctx)
		if err != nil {
			d.logger.Error(i18n.T("file_attachment.relationships_load_failed"), zap.Error(err))
			return nil, err
		}
		return d.fileWithPersonalitiesTx(ctx, tx, userID, row)
	})
}

// newFileFolder returns the folder a new file is stored under. Only a skill's own bundle files live
// under skills/ (ADR 0x035 §3); refusing here covers every writer (uploads, generated images, agent
// tools, imports).
func newFileFolder(file models.FileAttachment) (string, error) {
	if file.Folder == "" {
		return "", nil
	}
	folder, err := models.NormalizeFolder(file.Folder)
	if err != nil {
		return "", err
	}
	if models.IsReservedFolder(folder) && !file.IsSkillFile() {
		return "", models.ErrReservedFolder
	}
	return folder, nil
}

func newFileAttachmentCreate(tx *ent.Tx, userID uuid.UUID, file models.FileAttachment, folder string) *ent.FileAttachmentCreate {
	create := tx.FileAttachment.Create().
		SetName(file.Name).
		SetFileType(file.FileType).
		SetOwnerID(userID).
		SetFolder(folder).
		SetContextOnly(file.ContextOnly).
		SetNillableDescription(file.Description).
		SetNillableOriginalID(file.OriginalID).
		SetNillableFileID(file.FileID).
		SetNillableChatMessageID(file.ChatMessageID).
		SetNillablePersonalityID(file.PersonalityID)
	if file.S3Key != "" {
		create.SetS3Key(file.S3Key)
	}
	if file.Origin != "" {
		create.SetOrigin(entfileattachment.Origin(file.Origin))
	}
	if file.IsSkillFile() {
		create.SetNillableSkillID(file.SkillID)
		create.SetNillableSizeBytes(file.SizeBytes)
	}
	if file.AgentAuthored() {
		create.SetNillableCreatedByPersonalityID(file.CreatedByPersonalityID).
			SetNillableCreatedByChatID(file.CreatedByChatID)
	}
	return create
}

// fileWithPersonalitiesTx converts one file, with every personality that uses it.
func (d *Datastore) fileWithPersonalitiesTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, row *ent.FileAttachment) (*models.FileAttachment, error) {
	file := toFileAttachmentModel(row)
	if err := d.populateAttachmentPersonalities(ctx, tx, userID, []*ent.FileAttachment{row}, map[uuid.UUID]*models.FileAttachment{
		file.ID: file,
	}); err != nil {
		d.logger.Error("failed to populate file attachment personalities", zap.Error(err))
		return nil, err
	}
	return file, nil
}

// GetFileAttachment retrieves a file attachment from the datastore by ID
func (d *Datastore) GetFileAttachment(ctx context.Context, userID, id uuid.UUID) (*models.FileAttachment, error) {
	return inTxResult(ctx, d, func(tx *ent.Tx) (*models.FileAttachment, error) {
		// WithChatMessage + WithChat lets callers derive FileKeyForChat for gallery fallback.
		row, err := tx.FileAttachment.Query().
			Where(entfileattachment.ID(id), entfileattachment.HasOwnerWith(user.ID(userID))).
			WithOwner().
			WithChatMessage(func(q *ent.ChatMessageQuery) {
				q.WithChat()
			}).
			WithPersonality().
			Only(ctx)
		if ent.IsNotFound(err) {
			d.logger.Error(i18n.T2("file_attachment.not_found_or_unauthorized", "FileAttachmentID", id.String(), "UserID", userID.String()))
			return nil, ErrFileAttachmentNotFound
		}
		if err != nil {
			d.logger.Error(i18n.T1("query.failed", "Entity", "file attachment"), zap.Error(err))
			return nil, err
		}
		return d.fileWithPersonalitiesTx(ctx, tx, userID, row)
	})
}

// ListFileAttachments returns a paginated list of file attachments for a user that match optional filter criteria
func (d *Datastore) ListFileAttachments(ctx context.Context, userID uuid.UUID, pageNum, pageSize int, filters models.FileAttachmentFilters) (*models.PaginatedResponse, error) {
	pageNum = max(pageNum, 1)
	if pageSize < 1 {
		pageSize = 10
	}

	return inTxResult(ctx, d, func(tx *ent.Tx) (*models.PaginatedResponse, error) {
		where, err := d.fileAttachmentFiltersTx(ctx, tx, userID, filters)
		if err != nil {
			return nil, err
		}
		query := tx.FileAttachment.Query().
			Where(entfileattachment.HasOwnerWith(user.ID(userID))).
			Where(where...)
		totalCount, err := query.Clone().Count(ctx)
		if err != nil {
			d.logger.Error(i18n.T1("count.failed", "Entity", "file attachments"), zap.Error(err))
			return nil, err
		}

		rows, err := query.
			WithOwner().
			WithChatMessage().
			WithPersonality().
			Offset((pageNum - 1) * pageSize).
			Limit(pageSize).
			// The id breaks ties between files saved together, so paging neither skips nor repeats one.
			Order(ent.Desc(entfileattachment.FieldCreatedAt, entfileattachment.FieldID)).
			Select(listedFileFields...).
			All(ctx)
		if err != nil {
			d.logger.Error(i18n.T1("list.failed", "Entity", "file attachments"), zap.Error(err))
			return nil, err
		}

		results := make([]any, len(rows))
		filesByID := make(map[uuid.UUID]*models.FileAttachment, len(rows))
		for i, row := range rows {
			file := toFileAttachmentModel(row)
			results[i] = file
			filesByID[file.ID] = file
		}
		if err := d.populateAttachmentPersonalities(ctx, tx, userID, rows, filesByID); err != nil {
			d.logger.Error("failed to populate file attachment personalities", zap.Error(err))
			return nil, err
		}
		return &models.PaginatedResponse{
			Results:    results,
			TotalCount: totalCount,
			Page:       pageNum,
		}, nil
	})
}

// listedFileFields leaves out file_content, which a list has no use for and which can be large.
var listedFileFields = []string{
	entfileattachment.FieldID,
	entfileattachment.FieldName,
	entfileattachment.FieldFileType,
	entfileattachment.FieldDescription,
	entfileattachment.FieldFileID,
	entfileattachment.FieldS3Key,
	entfileattachment.FieldFolder,
	entfileattachment.FieldCreatedAt,
	// What a list shows changes by: a diagram tile's preview URL and a page's files
	// (ADR 0x050 §6) are keyed by the content version.
	entfileattachment.FieldContentVersion,
	entfileattachment.FieldUpdatedAt,
	// Who wrote the file: Source is worked out from the origin.
	entfileattachment.FieldOrigin,
	entfileattachment.FieldSkillID,
	entfileattachment.FieldSizeBytes,
	entfileattachment.FieldCreatedByPersonalityID,
	entfileattachment.FieldCreatedByChatID,
}

// fileAttachmentFiltersTx turns the filters into conditions. It reads the database because an
// expression image belongs to a personality through its expression, not through a column of its own.
func (d *Datastore) fileAttachmentFiltersTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, filters models.FileAttachmentFilters) ([]predicate.FileAttachment, error) {
	where := fileColumnFilters(filters)

	if filters.Name != nil && *filters.Name != "" {
		search := *filters.Name
		expressionImageIDs, err := expressionImagesTx(ctx, tx, personality.HasUserWith(user.ID(userID)), personality.NameContainsFold(search))
		if err != nil {
			d.logger.Error("failed to list expression image ids for search filter", zap.Error(err))
			return nil, err
		}
		where = append(where, entfileattachment.Or(
			entfileattachment.NameContainsFold(search),
			entfileattachment.DescriptionContainsFold(search),
			entfileattachment.HasChatMessageWith(entchatmessage.HasChatWith(chat.NameContainsFold(search))),
			entfileattachment.HasPersonalityWith(personality.NameContainsFold(search)),
			entfileattachment.IDIn(expressionImageIDs...),
		))
	}

	if filters.PersonalityID != nil {
		ofPersonality := entfileattachment.HasPersonalityWith(personality.ID(*filters.PersonalityID))
		if filters.DocsOnly != nil && *filters.DocsOnly {
			// The documents uploaded for the personality to search. Its expression images and cover
			// photo carry its id too, and an upload here cannot be an image, so the type tells them apart.
			where = append(where, ofPersonality, entfileattachment.Not(entfileattachment.FileTypeHasPrefix(models.ImageMIMEPrefix)))
		} else {
			expressionImageIDs, err := expressionImagesTx(ctx, tx, personality.ID(*filters.PersonalityID))
			if err != nil {
				d.logger.Error("failed to list expression image ids for personality filter", zap.Error(err))
				return nil, err
			}
			where = append(where, entfileattachment.Or(ofPersonality, entfileattachment.IDIn(expressionImageIDs...)))
		}
	}

	if filters.GlobalOnly != nil && *filters.GlobalOnly {
		expressionImageIDs, err := expressionImagesTx(ctx, tx, personality.HasUserWith(user.ID(userID)))
		if err != nil {
			d.logger.Error("failed to list expression image ids for global filter", zap.Error(err))
			return nil, err
		}
		where = append(where,
			entfileattachment.Not(entfileattachment.HasPersonality()),
			entfileattachment.IDNotIn(expressionImageIDs...),
		)
	}
	return where, nil
}

// expressionImagesTx returns the files used as expression images by the personalities that match.
func expressionImagesTx(ctx context.Context, tx *ent.Tx, of ...predicate.Personality) ([]uuid.UUID, error) {
	return tx.PersonalityExpression.Query().
		Where(personalityexpression.HasPersonalityWith(of...)).
		QueryImage().
		IDs(ctx)
}

// fileColumnFilters holds the filters that need nothing but the file's own row and its message.
func fileColumnFilters(filters models.FileAttachmentFilters) []predicate.FileAttachment {
	// A context-only row is a file already listed in its own right, shown again on a reply that
	// fetched it; it loads with that reply, never as a file of its own.
	where := []predicate.FileAttachment{entfileattachment.ContextOnly(false)}

	if filters.ExactName != nil {
		where = append(where, entfileattachment.NameEqualFold(*filters.ExactName))
	}
	if filters.FileType != nil && *filters.FileType != "" {
		where = append(where, entfileattachment.FileTypeContainsFold(*filters.FileType))
	}
	if kind := galleryKindPredicate(filters.Kind); kind != nil {
		where = append(where, kind)
	}
	if filters.ChatMessageID != nil {
		where = append(where, entfileattachment.HasChatMessageWith(entchatmessage.ID(*filters.ChatMessageID)))
	}
	if filters.Folder != nil {
		where = append(where, entfileattachment.FolderEQ(*filters.Folder))
	}
	if filters.FolderPrefix != nil && *filters.FolderPrefix != "" {
		where = append(where, inFolder(*filters.FolderPrefix))
	}
	if filters.Origin != "" {
		where = append(where, entfileattachment.OriginEQ(entfileattachment.Origin(filters.Origin)))
	} else if !listingUnderSkillsFolder(filters) {
		// Skill bundle files live under the reserved skills folder and are managed by the skill
		// editor; a gallery listing leaves them out unless it looks inside that folder.
		where = append(where, entfileattachment.OriginNEQ(entfileattachment.OriginSkill))
	}
	if filters.ExcludeReferenceCopies {
		where = append(where, excludeReferenceCopies())
	}
	if filters.MinDate != nil {
		where = append(where, entfileattachment.CreatedAtGTE(*filters.MinDate))
	}
	if filters.MaxDate != nil {
		where = append(where, entfileattachment.CreatedAtLTE(*filters.MaxDate))
	}
	return where
}

// inFolder matches the files in a folder or anywhere beneath it. The slash keeps "charts" from
// matching "charts-old".
func inFolder(folder string) predicate.FileAttachment {
	return entfileattachment.Or(
		entfileattachment.FolderEQ(folder),
		entfileattachment.FolderHasPrefix(folder+"/"),
	)
}

func (d *Datastore) populateAttachmentPersonalities(
	ctx context.Context,
	tx *ent.Tx,
	userID uuid.UUID,
	entAttachments []*ent.FileAttachment,
	modelsByID map[uuid.UUID]*models.FileAttachment,
) error {
	if len(entAttachments) == 0 || len(modelsByID) == 0 {
		return nil
	}

	perAttachment := make(map[uuid.UUID]map[uuid.UUID]models.FileAttachmentPersonalityRef, len(entAttachments))
	attachmentIDs := make([]uuid.UUID, 0, len(entAttachments))
	for _, attachment := range entAttachments {
		attachmentIDs = append(attachmentIDs, attachment.ID)
		perAttachment[attachment.ID] = map[uuid.UUID]models.FileAttachmentPersonalityRef{}
		if attachment.Edges.Personality != nil {
			perAttachment[attachment.ID][attachment.Edges.Personality.ID] = models.FileAttachmentPersonalityRef{
				ID:   attachment.Edges.Personality.ID,
				Name: attachment.Edges.Personality.Name,
			}
		}
	}

	expressions, err := tx.PersonalityExpression.Query().
		Where(
			personalityexpression.HasImageWith(entfileattachment.IDIn(attachmentIDs...)),
			personalityexpression.HasPersonalityWith(personality.HasUserWith(user.ID(userID))),
		).
		WithImage(func(q *ent.FileAttachmentQuery) {
			q.Select(entfileattachment.FieldID)
		}).
		WithPersonality(func(q *ent.PersonalityQuery) {
			q.Select(personality.FieldID, personality.FieldName)
		}).
		All(ctx)
	if err != nil {
		return err
	}

	for _, expression := range expressions {
		if expression.Edges.Image == nil || expression.Edges.Personality == nil {
			continue
		}
		attachmentMap, ok := perAttachment[expression.Edges.Image.ID]
		if !ok {
			continue
		}
		attachmentMap[expression.Edges.Personality.ID] = models.FileAttachmentPersonalityRef{
			ID:   expression.Edges.Personality.ID,
			Name: expression.Edges.Personality.Name,
		}
	}

	for attachmentID, personalitiesByID := range perAttachment {
		model, ok := modelsByID[attachmentID]
		if !ok {
			continue
		}
		personalities := make([]models.FileAttachmentPersonalityRef, 0, len(personalitiesByID))
		for _, ref := range personalitiesByID {
			personalities = append(personalities, ref)
		}
		sort.Slice(personalities, func(i, j int) bool {
			if personalities[i].Name == personalities[j].Name {
				return personalities[i].ID.String() < personalities[j].ID.String()
			}
			return personalities[i].Name < personalities[j].Name
		})
		model.Personalities = personalities
		if model.PersonalityID == nil && len(personalities) > 0 {
			fallbackID := personalities[0].ID
			model.PersonalityID = &fallbackID
		}
	}

	return nil
}

// DeleteFileAttachment deletes a file attachment by ID
func (d *Datastore) DeleteFileAttachment(ctx context.Context, userID, id uuid.UUID) error {
	return d.inTx(ctx, func(tx *ent.Tx) error {
		exists, err := tx.FileAttachment.Query().
			Where(entfileattachment.ID(id), entfileattachment.HasOwnerWith(user.ID(userID))).
			Exist(ctx)
		if err != nil {
			d.logger.Error(i18n.T1("query.failed", "Entity", "file attachment"), zap.Error(err))
			return err
		}
		if !exists {
			d.logger.Error(i18n.T2("file_attachment.not_found_or_unauthorized", "FileAttachmentID", id.String(), "UserID", userID.String()))
			return ErrFileAttachmentNotFound
		}
		if err := handOverCopies(ctx, tx, userID, id, nil); err != nil {
			d.logger.Error("failed to hand a file's copies to a new original", zap.Error(err))
			return err
		}
		if err := tx.FileAttachment.DeleteOneID(id).Exec(ctx); err != nil {
			d.logger.Error(i18n.T1("delete.failed", "Entity", "file attachment"), zap.Error(err))
			return err
		}
		return nil
	})
}

// SetFileAttachmentS3Key sets the s3_key on an existing file attachment record.
// When it fails the file may not be found again, so the caller must not treat the upload as stored;
// storage.SaveAttachmentObject does this for a new attachment and cleans up after a failure.
func (d *Datastore) SetFileAttachmentS3Key(ctx context.Context, userID, id uuid.UUID, s3Key string) error {
	updated, err := d.dbClient.FileAttachment.Update().
		Where(
			entfileattachment.ID(id),
			entfileattachment.HasOwnerWith(user.ID(userID)),
		).
		SetS3Key(s3Key).
		Save(ctx)
	if err != nil {
		return err
	}
	if updated == 0 {
		return ErrFileAttachmentNotFound
	}
	return nil
}

// CreateFileAttachmentReference creates a lightweight file_attachment row that
// references the same S3 object as srcID. Used when attaching a gallery image
// to a new chat without copying the S3 object.
func (d *Datastore) CreateFileAttachmentReference(ctx context.Context, userID, srcID uuid.UUID) (*models.FileAttachment, error) {
	src, err := d.GetFileAttachment(ctx, userID, srcID)
	if err != nil {
		return nil, err
	}

	// A copy of a copy is a copy of the same original.
	original := src.ID
	if src.OriginalID != nil {
		original = *src.OriginalID
	}
	ref := models.FileAttachment{
		UserID:     userID,
		Name:       src.Name,
		FileType:   src.FileType,
		FileID:     src.FileID,
		S3Key:      src.S3Key,
		OriginalID: &original,
	}
	if ref.S3Key == "" {
		ref.S3Key = d.legacyReferenceKey(userID, src)
	}

	return d.CreateFileAttachment(ctx, userID, ref)
}

// legacyReferenceKey derives the object key of a legacy record that predates the s3_key column,
// for a reference row to share. It prefers the original chat path when available, otherwise the
// image path. Only the new reference row gets it; the source attachment remains unchanged.
func (d *Datastore) legacyReferenceKey(userID uuid.UUID, src *models.FileAttachment) string {
	var key string
	if src.ChatID != nil && *src.ChatID != uuid.Nil {
		key = storage.FileKeyForChat(userID, *src.ChatID, src.ID, src.Name)
	} else {
		key = storage.FileKeyForImage(userID, src.ID, src.Name)
	}
	d.logger.Warn("file attachment reference: synthesized legacy s3_key",
		zap.String("source_attachment_id", src.ID.String()),
		zap.String("synthesized_s3_key", key))
	return key
}

// CreateContextReference saves the user's existing file srcID onto the assistant reply
// chatMessageID as a context-only reference row (see models.FileAttachment.ContextOnly): it
// shares srcID's stored object, so the reply shows the file the agent fetched without uploading
// a copy, and it never appears in the gallery or the Discord relay.
func (d *Datastore) CreateContextReference(ctx context.Context, userID, srcID, chatMessageID uuid.UUID) (*models.FileAttachment, error) {
	src, err := d.GetFileAttachment(ctx, userID, srcID)
	if err != nil {
		return nil, err
	}
	key := src.S3Key
	if key == "" {
		key = d.legacyReferenceKey(userID, src)
	}
	return d.CreateFileAttachment(ctx, userID, models.FileAttachment{
		UserID:        userID,
		Name:          src.Name,
		FileType:      src.FileType,
		S3Key:         key,
		ChatMessageID: &chatMessageID,
		ContextOnly:   true,
	})
}

// ChatHasSearchableFiles reports whether a chat has files successfully indexed in pgvector.
func (d *Datastore) ChatHasSearchableFiles(ctx context.Context, userID, chatID uuid.UUID) (bool, error) {
	exists, err := d.dbClient.FileAttachment.Query().
		Where(
			entfileattachment.HasOwnerWith(user.ID(userID)),
			entfileattachment.HasChatMessageWith(
				entchatmessage.HasChatWith(chat.ID(chatID)),
			),
			entfileattachment.ChunkStatusEQ("chunked"),
		).
		Exist(ctx)

	if err != nil {
		d.logger.Error(i18n.T2("file_attachment.searchable_chat_check_failed", "ChatID", chatID.String(), "UserID", userID.String()), zap.Error(err))
		return false, err
	}
	return exists, nil
}

// PersonalityHasSearchableFiles reports whether a personality has files successfully indexed in pgvector.
func (d *Datastore) PersonalityHasSearchableFiles(ctx context.Context, personalityID uuid.UUID) (bool, error) {
	exists, err := d.dbClient.FileAttachment.Query().
		Where(
			entfileattachment.HasPersonalityWith(personality.ID(personalityID)),
			entfileattachment.ChunkStatusEQ("chunked"),
		).
		Exist(ctx)

	if err != nil {
		d.logger.Error(i18n.T1("file_attachment.searchable_personality_check_failed", "PersonalityID", personalityID.String()), zap.Error(err))
		return false, err
	}
	return exists, nil
}

// listingUnderSkillsFolder reports whether a file listing is scoped to the reserved skills folder,
// in which case the skill bundle files there are what the caller wants.
func listingUnderSkillsFolder(filters models.FileAttachmentFilters) bool {
	if filters.Folder != nil && models.IsReservedFolder(*filters.Folder) {
		return true
	}
	return filters.FolderPrefix != nil && models.IsReservedFolder(*filters.FolderPrefix)
}

// FileAttachmentVersions are the user's files among ids, with only their id, name, folder and
// content version: what a check of many files' versions needs (a page picture's sources, ADR 0x050
// §8), in one query. An id that is not one of the user's files is absent from the result.
func (d *Datastore) FileAttachmentVersions(ctx context.Context, userID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]*models.FileAttachment, error) {
	out := make(map[uuid.UUID]*models.FileAttachment, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := d.dbClient.FileAttachment.Query().
		Where(entfileattachment.IDIn(ids...), entfileattachment.HasOwnerWith(user.ID(userID))).
		Select(entfileattachment.FieldID, entfileattachment.FieldName, entfileattachment.FieldFolder, entfileattachment.FieldContentVersion).
		All(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.ID] = &models.FileAttachment{ID: r.ID, Name: r.Name, Folder: r.Folder, ContentVersion: r.ContentVersion}
	}
	return out, nil
}
