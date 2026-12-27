package tools

import (
	"context"
	"database/sql/driver"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// CreateMemoryTool's cheapest branch is the invalid-JSON-args guard, which
// fires before any embedding call or datastore access, so ds/oaiClient can
// stay nil.
func TestCreateMemoryTool_InvalidArgsReturnsErrorResult(t *testing.T) {
	t.Parallel()

	tool := &VectorStoreMemoryTool{logger: zap.NewNop()}
	chat := &models.Chat{ID: uuid.New(), UserID: uuid.New()}

	out, err := tool.CreateMemoryTool(context.Background(), chat, []byte(`not json`))
	require.NoError(t, err)
	require.Contains(t, out, "invalid arguments")
	require.Contains(t, out, `"success":false`)
}

// newCreateMemoryTestTool wires CreateMemoryTool to a sqlmock-backed datastore and an embeddings
// stub. Expected SQL is a regexp; a "NOT " prefix means the statement must NOT match it, so a test
// can assert the memory INSERT omits pinned_personality_id.
func newCreateMemoryTestTool(t *testing.T) (*VectorStoreMemoryTool, sqlmock.Sqlmock) {
	t.Helper()
	return newCreateMemoryTestToolSeeing(t, func(any) {})
}

// newCreateMemoryTestToolSeeing also shows see every value sent to the database.
func newCreateMemoryTestToolSeeing(t *testing.T, see func(v any)) (*VectorStoreMemoryTool, sqlmock.Sqlmock) {
	t.Helper()
	matcher := sqlmock.QueryMatcherFunc(func(expected, actual string) error {
		if rest, ok := strings.CutPrefix(expected, "NOT "); ok {
			if regexp.MustCompile(rest).MatchString(actual) {
				return fmt.Errorf("sql %q unexpectedly matches %q", actual, rest)
			}
			return nil
		}
		return sqlmock.QueryMatcherRegexp.Match(expected, actual)
	})
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(matcher), sqlmock.ValueConverterOption(seenValues(see)))
	require.NoError(t, err)
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, db)))
	t.Cleanup(func() { _ = client.Close() })
	ds, err := datastore.NewDatastore(client, db, zap.NewNop(), "12345678901234567890123456789012", nil)
	require.NoError(t, err)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.1]}],"model":"m","usage":{"prompt_tokens":1,"total_tokens":1}}`))
	}))
	t.Cleanup(server.Close)
	oai := openai.NewClient(option.WithBaseURL(server.URL), option.WithAPIKey("test-key"), option.WithMaxRetries(0))
	return NewVectorStoreMemoryTool(ds, &oai, zap.NewNop()), mock
}

type seenValues func(v any)

func (see seenValues) ConvertValue(v any) (driver.Value, error) {
	see(v)
	return driver.DefaultParameterConverter.ConvertValue(v)
}

// The confidence is the agent's when it gives one, and anything else saves the memory at the default.
func TestCreateMemoryTool_SavesTheConfidenceGiven(t *testing.T) {
	t.Parallel()
	for arg, want := range map[string]float64{
		``:                      models.DefaultMemoryConfidence,
		`,"confidence":"high"`:  0.9,
		`,"confidence":" Low "`: 0.3,
		`,"confidence":"sure"`:  models.DefaultMemoryConfidence,
		`,"confidence":0.95`:    models.DefaultMemoryConfidence,
		`,"confidence":null`:    models.DefaultMemoryConfidence,
	} {
		t.Run(arg, func(t *testing.T) {
			t.Parallel()
			var floats []float64
			tool, mock := newCreateMemoryTestToolSeeing(t, func(v any) {
				if f, ok := v.(float64); ok {
					floats = append(floats, f)
				}
			})
			chat := &models.Chat{ID: uuid.New(), UserID: uuid.New()}
			mock.ExpectBegin()
			mock.ExpectQuery("SELECT .* FROM `chats`").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(chat.ID))
			mock.ExpectExec("INSERT INTO `memories`").WillReturnResult(sqlmock.NewResult(1, 1))
			mock.ExpectExec("INSERT INTO `embeddings`").WillReturnResult(sqlmock.NewResult(1, 1))
			mock.ExpectCommit()

			out, err := tool.CreateMemoryTool(context.Background(), chat, []byte(`{"content":"Prefers oolong","scope":"Chat"`+arg+`}`))
			require.NoError(t, err)
			require.Contains(t, out, `"success":true`)
			require.NotEmpty(t, floats)
			for _, f := range floats {
				require.InDelta(t, want, f, 1e-9)
			}
		})
	}
}

// create_memory passes the chat's personality to persistence, so a User-scoped memory is pinned
// exactly when that personality has auto-pin on; a Chat-scoped memory never consults it.
func TestCreateMemoryTool_AppliesChatPersonalityAutoPin(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		scope      string
		autoPin    bool
		wantPinned bool
	}{
		{name: "User scope, auto-pin on", scope: MemoryScopeUser, autoPin: true, wantPinned: true},
		{name: "User scope, auto-pin off", scope: MemoryScopeUser, autoPin: false},
		{name: "Chat scope", scope: MemoryScopeChat},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tool, mock := newCreateMemoryTestTool(t)
			chat := &models.Chat{ID: uuid.New(), UserID: uuid.New(), PersonalityID: uuid.New()}

			mock.ExpectBegin()
			mock.ExpectQuery("SELECT .* FROM `chats`").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(chat.ID))
			if tc.scope == MemoryScopeUser {
				mock.ExpectQuery("SELECT .* FROM `personalities`").
					WithArgs(chat.PersonalityID).
					WillReturnRows(sqlmock.NewRows([]string{"id", "auto_pin_memories"}).AddRow(chat.PersonalityID, tc.autoPin))
			}
			if tc.wantPinned {
				mock.ExpectExec("INSERT INTO `memories` .*`pinned_personality_id`").WillReturnResult(sqlmock.NewResult(1, 1))
			} else {
				mock.ExpectExec("NOT pinned_personality_id").WillReturnResult(sqlmock.NewResult(1, 1))
			}
			mock.ExpectExec("INSERT INTO `embeddings`").WillReturnResult(sqlmock.NewResult(1, 1))
			mock.ExpectCommit()

			out, err := tool.CreateMemoryTool(context.Background(), chat, []byte(`{"content":"Prefers oolong","scope":"`+tc.scope+`"}`))
			require.NoError(t, err)
			require.Contains(t, out, `"success":true`)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

// In a Discord relay thread every memory is external and attributed: the speaker argument
// wins over the default (the author of the message being answered). Elsewhere the argument is
// ignored and nothing is attributed.
func TestCreateMemoryToolWithOrigin_RecordsProvenanceAndSpeaker(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name        string
		origin      models.MemoryOrigin
		args        string
		wantSpeaker string
	}{
		{name: "relay thread, speaker argument", origin: models.MemoryOrigin{Provenance: models.MemoryProvenanceExternal, Speaker: "alice"}, args: `,"speaker":"bob"`, wantSpeaker: "bob"},
		{name: "relay thread, default speaker", origin: models.MemoryOrigin{Provenance: models.MemoryProvenanceExternal, Speaker: "alice"}, wantSpeaker: "alice"},
		{name: "own chat ignores the argument", origin: models.MemoryOrigin{Provenance: models.MemoryProvenanceUser}, args: `,"speaker":"bob"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tool, mock := newCreateMemoryTestTool(t)
			chat := &models.Chat{ID: uuid.New(), UserID: uuid.New()}

			mock.ExpectBegin()
			mock.ExpectQuery("SELECT .* FROM `chats`").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(chat.ID))
			if tc.wantSpeaker != "" {
				mock.ExpectExec("INSERT INTO `memories` .*`provenance`.*`source_speaker`").
					WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(),
						"external", tc.wantSpeaker, sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg()).
					WillReturnResult(sqlmock.NewResult(1, 1))
			} else {
				mock.ExpectExec("NOT source_speaker").WillReturnResult(sqlmock.NewResult(1, 1))
			}
			mock.ExpectExec("INSERT INTO `embeddings`").WillReturnResult(sqlmock.NewResult(1, 1))
			mock.ExpectCommit()

			out, err := tool.CreateMemoryToolWithOrigin(context.Background(), chat, tc.origin, []byte(`{"content":"Likes tea","scope":"Chat"`+tc.args+`}`))
			require.NoError(t, err)
			require.Contains(t, out, `"success":true`)
			if tc.wantSpeaker != "" {
				require.Contains(t, out, `"provenance":"external"`)
				require.Contains(t, out, `"speaker":"`+tc.wantSpeaker+`"`)
			} else {
				require.NotContains(t, out, "provenance")
			}
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

// A sandboxed chat saves the memory thread-scoped and names no page, and the result says why
// (ADR 0x059: the about subjects are reported, not silently dropped).
func TestCreateMemoryTool_SandboxReportsNoEntityPages(t *testing.T) {
	t.Parallel()
	tool, mock := newCreateMemoryTestTool(t)
	chat := &models.Chat{ID: uuid.New(), UserID: uuid.New(), ContextScope: models.ContextScopeSandbox}

	mock.ExpectBegin()
	mock.ExpectQuery("SELECT .* FROM `chats`").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(chat.ID))
	mock.ExpectExec("INSERT INTO `memories`").WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec("INSERT INTO `embeddings`").WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	out, err := tool.CreateMemoryTool(context.Background(), chat, []byte(`{"content":"Dana likes tea","scope":"User","about":["Dana"]}`))
	require.NoError(t, err)
	require.Contains(t, out, `"success":true`)
	require.Contains(t, out, `"scope":"Chat"`)
	require.Contains(t, out, `"note":"a sandboxed thread does not write entity pages"`)
	require.NotContains(t, out, `"entities"`)
	require.NoError(t, mock.ExpectationsWereMet())
}

// The user and the personality never get an entity page: with SaveNames, a memory filed only under
// them is saved with a note and no page lookup at all.
func TestCreateMemoryToolAs_UserAndAssistantGetNoPage(t *testing.T) {
	t.Parallel()
	tool, mock := newCreateMemoryTestTool(t)
	chat := &models.Chat{ID: uuid.New(), UserID: uuid.New()}

	mock.ExpectBegin()
	mock.ExpectQuery("SELECT .* FROM `chats`").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(chat.ID))
	mock.ExpectExec("INSERT INTO `memories`").WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec("INSERT INTO `embeddings`").WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	out, err := tool.CreateMemoryToolAs(context.Background(), chat, models.MemoryOrigin{Provenance: models.MemoryProvenanceUser},
		SaveNames{User: "Sam Carter", Assistant: "Wren"},
		[]byte(`{"content":"Sam prefers blunt code reviews","scope":"User","about":["Sam","Wren"]}`))
	require.NoError(t, err)
	require.Contains(t, out, `"success":true`)
	require.Contains(t, out, `"note":"facts about the user or yourself need no subject, so it is kept as a memory only"`)
	require.NotContains(t, out, `"entities"`)
	require.NoError(t, mock.ExpectationsWereMet(), "no entity page is read or written")
}
