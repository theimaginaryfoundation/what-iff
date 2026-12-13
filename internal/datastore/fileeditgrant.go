package datastore

import (
	"context"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	entfileattachment "github.com/theimaginaryfoundation/what-iff/ent/fileattachment"
	"github.com/theimaginaryfoundation/what-iff/ent/fileeditgrant"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// File edit grants (ADR 0x046): a chat's agent may change one of the user's files once the user
// mentions it in a comment on the file from that chat. A grant is on the file's original, so it
// covers the file's chat copies too, and it is for the personality the chat had when it was made.

// GrantFileEdit lets the agent of the user's chat (the personality the chat has now) change the
// user's file fileID (any row of it), and says what it changed (UndoFileEditGrant puts it back).
// Granting it again records the chat's current personality.
func (d *Datastore) GrantFileEdit(ctx context.Context, userID, chatID, fileID uuid.UUID) (models.FileEditGrantChange, error) {
	change := models.FileEditGrantChange{ChatID: chatID, FileID: fileID}
	original, err := d.CommentFileID(ctx, userID, fileID)
	if err != nil {
		return change, err
	}
	chat, err := d.dbClient.Chat.Query().Where(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID))).WithPersonality().Only(ctx)
	if ent.IsNotFound(err) {
		return change, ErrChatNotFound
	}
	if err != nil {
		return change, err
	}
	personality := chatPersonality(chat)
	existing, err := d.dbClient.FileEditGrant.Query().
		Where(fileeditgrant.FileAttachmentID(original), fileeditgrant.ChatID(chatID)).
		Only(ctx)
	if err == nil {
		if samePersonality(existing.PersonalityID, personality) {
			return change, nil
		}
		change.Moved, change.PreviousPersonality = true, existing.PersonalityID
		return change, d.setGrantPersonality(ctx, existing, personality)
	}
	if !ent.IsNotFound(err) {
		return change, err
	}
	err = d.dbClient.FileEditGrant.Create().SetFileAttachmentID(original).SetChatID(chatID).SetNillablePersonalityID(personality).Exec(ctx)
	if ent.IsConstraintError(err) {
		return change, nil
	}
	change.Created = err == nil
	return change, err
}

// UndoFileEditGrant puts back what GrantFileEdit changed: removes a grant it made, or gives a grant
// it moved its personality back.
func (d *Datastore) UndoFileEditGrant(ctx context.Context, userID uuid.UUID, change models.FileEditGrantChange) error {
	switch {
	case change.Created:
		return d.RevokeFileEdit(ctx, userID, change.ChatID, change.FileID)
	case change.Moved:
		original, err := d.CommentFileID(ctx, userID, change.FileID)
		if err != nil {
			return err
		}
		grant, err := d.dbClient.FileEditGrant.Query().
			Where(
				fileeditgrant.FileAttachmentID(original),
				fileeditgrant.ChatID(change.ChatID),
				fileeditgrant.HasChatWith(entchat.HasOwnerWith(user.ID(userID))),
			).
			Only(ctx)
		if ent.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		return d.setGrantPersonality(ctx, grant, change.PreviousPersonality)
	}
	return nil
}

func (d *Datastore) setGrantPersonality(ctx context.Context, grant *ent.FileEditGrant, personality *uuid.UUID) error {
	if personality == nil {
		return d.dbClient.FileEditGrant.UpdateOne(grant).ClearPersonalityID().Exec(ctx)
	}
	return d.dbClient.FileEditGrant.UpdateOne(grant).SetPersonalityID(*personality).Exec(ctx)
}

func samePersonality(a, b *uuid.UUID) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

// chatPersonality is the chat's personality id, nil for a chat with none.
func chatPersonality(chat *ent.Chat) *uuid.UUID {
	if chat.Edges.Personality == nil {
		return nil
	}
	id := chat.Edges.Personality.ID
	return &id
}

// HasFileEditGrant reports whether the agent of the user's chat may change the user's file fileID
// (any row of it): the chat holds a grant on it, made while the chat had the personality it has now.
func (d *Datastore) HasFileEditGrant(ctx context.Context, userID, chatID, fileID uuid.UUID) (bool, error) {
	original, err := d.CommentFileID(ctx, userID, fileID)
	if err != nil {
		return false, err
	}
	grant, err := d.dbClient.FileEditGrant.Query().
		Where(
			fileeditgrant.FileAttachmentID(original),
			fileeditgrant.ChatID(chatID),
			fileeditgrant.HasChatWith(entchat.HasOwnerWith(user.ID(userID))),
		).
		WithChat(func(q *ent.ChatQuery) { q.WithPersonality() }).
		Only(ctx)
	if ent.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	now := chatPersonality(grant.Edges.Chat)
	switch {
	case now == nil && grant.PersonalityID == nil:
		return true, nil
	case now != nil && grant.PersonalityID != nil:
		return *now == *grant.PersonalityID, nil
	default:
		return false, nil
	}
}

// ListFileEditGrants is the files the agent of the user's chat may change, newest first.
func (d *Datastore) ListFileEditGrants(ctx context.Context, userID, chatID uuid.UUID) ([]models.FileEditGrant, error) {
	rows, err := d.dbClient.FileEditGrant.Query().
		Where(fileeditgrant.ChatID(chatID), fileeditgrant.HasChatWith(entchat.HasOwnerWith(user.ID(userID)))).
		WithFileAttachment().
		Order(ent.Desc(fileeditgrant.FieldCreatedAt)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]models.FileEditGrant, 0, len(rows))
	for _, r := range rows {
		g := models.FileEditGrant{FileID: r.FileAttachmentID, CreatedAt: r.CreatedAt}
		if r.Edges.FileAttachment != nil {
			g.FileName = r.Edges.FileAttachment.Name
		}
		out = append(out, g)
	}
	return out, nil
}

// RevokeFileEdit takes back the grant of the user's file fileID (any row of it) from the agent of
// the user's chat. Revoking one that is not there changes nothing.
func (d *Datastore) RevokeFileEdit(ctx context.Context, userID, chatID, fileID uuid.UUID) error {
	original, err := d.CommentFileID(ctx, userID, fileID)
	if err != nil {
		return err
	}
	_, err = d.dbClient.FileEditGrant.Delete().
		Where(
			fileeditgrant.FileAttachmentID(original),
			fileeditgrant.ChatID(chatID),
			fileeditgrant.HasChatWith(entchat.HasOwnerWith(user.ID(userID))),
		).
		Exec(ctx)
	return err
}

// PageFilesWithin is those of ids (the files a page loaded; a chat copy stands for its original)
// that are the user's gallery files in folder or the folders inside it: originals, and no skill's
// files. In the order given, each once, at most limit. It is what a comment on the page's element
// grants the agent (ADR 0x050 §5); the top level is no project folder, and gives none.
func (d *Datastore) PageFilesWithin(ctx context.Context, userID uuid.UUID, folder string, ids []uuid.UUID, limit int) ([]uuid.UUID, error) {
	if folder == "" || len(ids) == 0 || limit <= 0 {
		return nil, nil
	}
	rows, err := d.dbClient.FileAttachment.Query().
		Where(entfileattachment.IDIn(ids...), entfileattachment.HasOwnerWith(user.ID(userID))).
		Select(entfileattachment.FieldID, entfileattachment.FieldOriginalID).
		All(ctx)
	if err != nil {
		return nil, err
	}
	original := make(map[uuid.UUID]uuid.UUID, len(rows))
	candidates := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		o := r.ID
		if r.OriginalID != nil {
			o = *r.OriginalID
		}
		original[r.ID] = o
		candidates = append(candidates, o)
	}
	within, err := d.dbClient.FileAttachment.Query().
		Where(galleryMutableFiles(userID, models.GalleryKindAll)...).
		Where(
			entfileattachment.IDIn(candidates...),
			entfileattachment.Or(entfileattachment.FolderEQ(folder), entfileattachment.FolderHasPrefix(folder+"/")),
		).
		IDs(ctx)
	if err != nil {
		return nil, err
	}
	ok := make(map[uuid.UUID]bool, len(within))
	for _, id := range within {
		ok[id] = true
	}
	out := make([]uuid.UUID, 0, len(within))
	seen := map[uuid.UUID]bool{}
	for _, id := range ids {
		o, found := original[id]
		if !found || !ok[o] || seen[o] {
			continue
		}
		seen[o] = true
		out = append(out, o)
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

// GrantFileEdits is GrantFileEdit for several of the user's files at once, which must be
// originals (PageFilesWithin's): one read of the chat and of its grants, then a write for each
// grant made or moved. It returns what changed, for UndoFileEditGrant.
func (d *Datastore) GrantFileEdits(ctx context.Context, userID, chatID uuid.UUID, ids []uuid.UUID) ([]models.FileEditGrantChange, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	chat, err := d.dbClient.Chat.Query().Where(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID))).WithPersonality().Only(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrChatNotFound
	}
	if err != nil {
		return nil, err
	}
	personality := chatPersonality(chat)
	existing, err := d.dbClient.FileEditGrant.Query().
		Where(fileeditgrant.FileAttachmentIDIn(ids...), fileeditgrant.ChatID(chatID)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	byFile := make(map[uuid.UUID]*ent.FileEditGrant, len(existing))
	for _, g := range existing {
		byFile[g.FileAttachmentID] = g
	}
	var changes []models.FileEditGrantChange
	for _, id := range ids {
		change := models.FileEditGrantChange{ChatID: chatID, FileID: id}
		if g := byFile[id]; g != nil {
			if samePersonality(g.PersonalityID, personality) {
				continue
			}
			change.Moved, change.PreviousPersonality = true, g.PersonalityID
			if err := d.setGrantPersonality(ctx, g, personality); err != nil {
				return changes, err
			}
			changes = append(changes, change)
			continue
		}
		err := d.dbClient.FileEditGrant.Create().SetFileAttachmentID(id).SetChatID(chatID).SetNillablePersonalityID(personality).Exec(ctx)
		if ent.IsConstraintError(err) {
			continue // granted meanwhile
		}
		if err != nil {
			return changes, err
		}
		change.Created = true
		changes = append(changes, change)
	}
	return changes, nil
}
