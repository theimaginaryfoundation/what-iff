package datastore

import (
	"context"
	"errors"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Saves that keep the old scratchpad or prompt read it first, so they lock the row the way an
// agent's append does: otherwise a note appended between the read and the write would be replaced
// without reaching the history. SQLite, which the other tests run on, has no row locks.
func TestPersonalityWritesLockTheRowBeforeReadingIt(t *testing.T) {
	ctx := context.Background()
	userID, id, changeID := uuid.New(), uuid.New(), uuid.New()
	p := models.Personality{ID: id, Name: "Vix", SystemPrompt: "You are Vix.", Scratchpad: "notes"}

	cases := map[string]struct {
		before func(sqlmock.Sqlmock)
		call   func(*Datastore) error
	}{
		"UpdatePersonality": {call: func(ds *Datastore) error {
			_, err := ds.UpdatePersonality(ctx, userID, p)
			return err
		}},
		"UpdatePersonalityWithPromptHistory": {call: func(ds *Datastore) error {
			_, err := ds.UpdatePersonalityWithPromptHistory(ctx, userID, p)
			return err
		}},
		"UpdatePersonalityScratchpad": {call: func(ds *Datastore) error {
			_, err := ds.UpdatePersonalityScratchpad(ctx, userID, p)
			return err
		}},
		"RevertPersonalityPromptChange": {
			before: func(mock sqlmock.Sqlmock) {
				mock.ExpectQuery(`SELECT .* FROM "personality_prompt_changes"`).
					WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "personality_id", "old_prompt", "new_prompt", "action", "created_at"}).
						AddRow(changeID.String(), userID.String(), id.String(), "old", "new", "edit", time.Now()))
			},
			call: func(ds *Datastore) error {
				_, err := ds.RevertPersonalityPromptChange(ctx, userID, id, changeID)
				return err
			},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.Postgres, db)))
			t.Cleanup(func() { _ = client.Close() })
			ds, err := NewDatastore(client, db, zap.NewNop(), "12345678901234567890123456789012", nil)
			require.NoError(t, err)

			mock.ExpectBegin()
			if tc.before != nil {
				tc.before(mock)
			}
			mock.ExpectQuery(`SELECT .* FROM "personalities" .* FOR UPDATE`).WillReturnError(errors.New("stop here"))
			mock.ExpectRollback()
			require.ErrorContains(t, tc.call(ds), "stop here")
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
