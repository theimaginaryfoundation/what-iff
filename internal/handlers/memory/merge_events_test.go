package memory

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"go.uber.org/zap"
)

func TestListMemoryMergeEvents_FiltersByMemoryID(t *testing.T) {
	t.Parallel()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, db)))
	ds, err := datastore.NewDatastore(client, db, zap.NewNop(), "12345678901234567890123456789012", nil)
	require.NoError(t, err)

	memoryID := uuid.New()
	mock.ExpectQuery("SELECT COUNT.*survivor_memory_id` = ").
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), memoryID).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectQuery("SELECT .*survivor_memory_id` = ").
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), memoryID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	h := &Handler{logger: zap.NewNop(), ds: ds}
	rr := httptest.NewRecorder()
	h.ListMemoryMergeEvents(rr, requestWithUserBody(t, http.MethodGet, "/memory/merge-events?memory_id="+memoryID.String(), nil))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.NoError(t, mock.ExpectationsWereMet())
}

// The id is checked before any datastore access, so h.ds stays nil here.
func TestListMemoryMergeEvents_InvalidMemoryID(t *testing.T) {
	t.Parallel()
	h := &Handler{logger: zap.NewNop()}
	rr := httptest.NewRecorder()
	h.ListMemoryMergeEvents(rr, requestWithUserBody(t, http.MethodGet, "/memory/merge-events?memory_id=nope", nil))
	require.Equal(t, http.StatusBadRequest, rr.Code)
}
