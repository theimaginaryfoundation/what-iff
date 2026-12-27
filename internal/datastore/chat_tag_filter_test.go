package datastore

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// The tag filter uses Postgres JSON functions, which SQLite lacks, so this checks the SQL and its
// arguments. A search is plain text: % and _ in it must reach the tag comparison as themselves, not
// as LIKE wildcards that match every tag.
func TestListChats_TagSearchTakesWildcardsLiterally(t *testing.T) {
	ds, mock, captured, cleanup := newCapturingMockDatastore(t)
	defer cleanup()
	userID := uuid.New()
	stop := errors.New("the count query is all this test needs")
	query, tag := "A_b%", " Work "

	mock.ExpectBegin()
	mock.ExpectQuery("SELECT COUNT").
		// The owner, then the name and summary searches with their escape characters, then the tags.
		WithArgs(userID, sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), "a_b%", "work").
		WillReturnError(stop)
	mock.ExpectRollback()

	_, err := ds.ListChats(context.Background(), userID, 1, 10, models.ChatFilters{Query: &query, Tag: &tag})
	require.ErrorIs(t, err, stop)
	require.NoError(t, mock.ExpectationsWereMet())
	sql := (*captured)[len(*captured)-1]
	require.Contains(t, sql, "strpos(lower(_chat_tags.tag_value), ")
	require.Contains(t, sql, "lower(_chat_tags.tag_value) = ")
}
