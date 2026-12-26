package datastore

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	entfileattachment "github.com/theimaginaryfoundation/what-iff/ent/fileattachment"
	"github.com/theimaginaryfoundation/what-iff/ent/mood"
	"github.com/theimaginaryfoundation/what-iff/ent/personality"
	"github.com/theimaginaryfoundation/what-iff/ent/personalityexpression"
	"github.com/theimaginaryfoundation/what-iff/ent/personalitygenflow"
	"github.com/theimaginaryfoundation/what-iff/ent/sharelink"
)

// ImagesInUse returns the subset of ids that something shows: an expression or the cover of any
// personality, a mode, a personality draft's reference, a share link, or another file row that
// shares the stored object (a chat copy). Those references are cleared, not refused, when the file
// is deleted, so a clean-up that deletes files on its own must ask first.
func (d *Datastore) ImagesInUse(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	out := map[uuid.UUID]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	isOne := entfileattachment.IDIn(ids...)
	uses := []struct {
		name string
		ids  func() ([]uuid.UUID, error)
	}{
		{"expressions", func() ([]uuid.UUID, error) {
			return d.dbClient.PersonalityExpression.Query().Where(personalityexpression.HasImageWith(isOne)).QueryImage().IDs(ctx)
		}},
		{"personality covers", func() ([]uuid.UUID, error) {
			return d.dbClient.Personality.Query().Where(personality.HasCoverImageWith(isOne)).QueryCoverImage().IDs(ctx)
		}},
		{"modes", func() ([]uuid.UUID, error) {
			return d.dbClient.Mood.Query().Where(mood.HasImagesWith(isOne)).QueryImages().IDs(ctx)
		}},
		{"personality drafts", func() ([]uuid.UUID, error) {
			return d.dbClient.PersonalityGenFlow.Query().Where(personalitygenflow.HasReferenceImageWith(isOne)).QueryReferenceImage().IDs(ctx)
		}},
		{"share links", func() ([]uuid.UUID, error) {
			return d.dbClient.ShareLink.Query().Where(sharelink.HasFileAttachmentWith(isOne)).QueryFileAttachment().IDs(ctx)
		}},
		{"copies", func() ([]uuid.UUID, error) { return d.filesSharingObjects(ctx, ids) }},
	}
	for _, u := range uses {
		used, err := u.ids()
		if err != nil {
			return nil, fmt.Errorf("look up images used by %s: %w", u.name, err)
		}
		for _, id := range used {
			out[id] = true
		}
	}
	return out, nil
}

// filesSharingObjects returns the subset of ids whose stored object a row outside ids also uses.
func (d *Datastore) filesSharingObjects(ctx context.Context, ids []uuid.UUID) ([]uuid.UUID, error) {
	rows, err := d.dbClient.FileAttachment.Query().
		Where(entfileattachment.IDIn(ids...), entfileattachment.S3KeyNEQ("")).
		Select(entfileattachment.FieldID, entfileattachment.FieldS3Key).
		All(ctx)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	keys := make([]string, 0, len(rows))
	for _, r := range rows {
		keys = append(keys, r.S3Key)
	}
	found, err := d.dbClient.FileAttachment.Query().
		Where(entfileattachment.IDNotIn(ids...), entfileattachment.S3KeyIn(keys...)).
		Unique(true).
		Select(entfileattachment.FieldS3Key).
		Strings(ctx)
	if err != nil {
		return nil, err
	}
	shared := make(map[string]bool, len(found))
	for _, k := range found {
		shared[k] = true
	}
	var out []uuid.UUID
	for _, r := range rows {
		if shared[r.S3Key] {
			out = append(out, r.ID)
		}
	}
	return out, nil
}
