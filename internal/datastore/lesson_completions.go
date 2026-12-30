package datastore

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/lessoncompletion"
)

// ListLessonCompletions returns the ids of the lessons the account finished, oldest first.
func (d *Datastore) ListLessonCompletions(ctx context.Context, userID uuid.UUID) ([]string, error) {
	ids, err := d.dbClient.LessonCompletion.Query().
		Where(lessoncompletion.UserID(userID)).
		Order(ent.Asc(lessoncompletion.FieldCreatedAt), ent.Asc(lessoncompletion.FieldLessonID)).
		Select(lessoncompletion.FieldLessonID).
		Strings(ctx)
	if err != nil {
		return nil, fmt.Errorf("list lesson completions: %w", err)
	}
	return ids, nil
}

// AddLessonCompletion records that the account finished the lesson. A lesson already recorded
// keeps its row, so it is safe to repeat and to call twice at once.
func (d *Datastore) AddLessonCompletion(ctx context.Context, userID uuid.UUID, lessonID string) error {
	err := d.dbClient.LessonCompletion.Create().
		SetUserID(userID).
		SetLessonID(lessonID).
		OnConflictColumns(lessoncompletion.FieldUserID, lessoncompletion.FieldLessonID).
		// Not DoNothing: it returns no row for a duplicate, which ent reports as sql.ErrNoRows.
		Ignore().
		Exec(ctx)
	if err != nil {
		return fmt.Errorf("add lesson completion: %w", err)
	}
	return nil
}
