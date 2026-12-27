package server

import (
	"database/sql"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/ent"
)

// recordAt says which kind of record (see newAccount) each id in a route's path names. The key is
// the path up to that parameter, or the whole path where one route needs another kind.
var recordAt = map[string]string{
	"/account/export/{id}":       "export",
	"/account/files-export/{id}": "files export",
	"/account/import/{id}":       "import",

	"/agent-job/{id}":                    "scheduled job",
	"/agent-job/{id}/rituals/{ritualId}": "ritual",

	"/chat/{id}":                                   "chat",
	"/chat/{chatId}":                               "chat",
	"/chat/chat-message/{id}":                      "message",
	"/chat/{chatId}/chat-message/{messageId}":      "message",
	"/chat/{chatId}/background-notices/{noticeId}": "background notice",
	"/chat/{chatId}/tool-calls/{toolCallId}":       "tool call",
	"/chat/{chatId}/prompts/{promptId}":            "prompt",
	"/chat/{chatId}/file-edit-grants/{fileId}":     "file",
	"/chat/{chatId}/loaded-skills/{ritualId}":      "ritual",
	"/chat/{chatId}/mcp-server/{mcpServerId}":      "connector",
	"/chat/{chatId}/mcp-servers/{mcpServerId}":     "connector",

	"/chat-groups/{id}": "folder",

	"/file-attachment/{id}":       "file",
	"/image-gallery/{id}":         "image",
	"/share-links/files/{fileId}": "file",

	"/job/{id}":         "job",
	"/mcp-server/{id}":  "connector",
	"/mcp-servers/{id}": "connector",

	"/memory/{id}":                   "memory",
	"/memory/entities/{id}/restore":  "archived entity",
	"/memory/entities/{id}":          "entity",
	"/memory/snapshots/{id}":         "snapshot",
	"/memory/compaction-events/{id}": "compaction event",
	"/memory/merge-events/{id}":      "merge event",

	"/mood/{id}":        "mood",
	"/personality/{id}": "personality",
	"/personality/{id}/prompt-changes/{change_id}": "prompt change",
	"/personality/generate/{id}":                   "personality draft",
	"/provider-connections/{id}":                   "provider connection",
	"/ritual/{id}":                                 "ritual",
	"/ritual/{id}/files/{fileId}":                  "ritual file",

	"/speech/messages/{id}": "message",
	"/speech/tracks/{id}":   "speech track",
	"/speech/chats/{id}":    "chat",

	"/webhook-tokens/{id}":             "webhook token",
	"/webhooks/chat/chat-message/{id}": "message",
	"/webhooks/chat/{chatId}":          "chat",
	"/webhooks/job/{id}":               "job",

	"/buzz/agents/{id}":                           "buzz agent",
	"/buzz/bindings/{id}":                         "buzz binding",
	"/buzz/chats/{chatId}":                        "chat",
	"/buzz/chats/{chatId}/pending/{bindingId}":    "buzz binding",
	"/buzz/communities/{id}":                      "buzz community",
	"/discord/bindings/{id}":                      "discord binding",
	"/discord/bots/{id}":                          "discord bot",
	"/discord/chats/{chatId}":                     "chat",
	"/discord/chats/{chatId}/pending/{bindingId}": "discord binding",
	"/slack/apps/{id}":                            "slack app",
	"/slack/bindings/{id}":                        "slack binding",
	"/slack/chats/{chatId}":                       "chat",
	"/slack/chats/{chatId}/pending/{bindingId}":   "slack binding",
}

// otherPathValues fill the path parameters that do not name a record.
var otherPathValues = map[string]string{
	"channelId":      "00000000-0000-0000-0000-000000000001",
	"expression_key": "joy",
	"guildId":        "1",
	"provider":       "openai",
	"role":           "simple",
	"seq":            "0",
}

// requestBodies get a request past a route's validation, to the check of whose record it is.
// <kind> stands for the id of the owner's record of that kind. A route not listed gets "{}".
var requestBodies = map[string]string{
	"PATCH /buzz/agents/{id}":                                    `{"enabled":false}`,
	"PATCH /chat/{id}":                                           `{"name":"new"}`,
	"PATCH /chat/{id}/context":                                   `{"active_scratchpad":"new"}`,
	"PATCH /chat-groups/{id}":                                    `{"name":"new"}`,
	"PATCH /image-gallery/{id}":                                  `{"name":"new.png"}`,
	"PATCH /memory/entities/{id}":                                `{"body":"new"}`,
	"POST /chat/{chatId}/chat-message":                           `{"message":"new","origin":"User"}`,
	"POST /chat/{chatId}/file-attachment":                        uploadBody,
	"POST /chat/{chatId}/prompts/{promptId}/answer":              `{"action":"accept"}`,
	"POST /chat/{chatId}/tool-calls/{toolCallId}/app/tools/call": `{"name":"refresh"}`,
	"POST /chat/{id}/fork":                                       `{"message_id":"<message>"}`,
	"POST /memory/{id}/scope":                                    `{"level":"global"}`,
	"POST /personality/{id}/expressions/generate-candidates":     `{"expressions":["a","b","c","d","e","f","g","h","i"]}`,
	"POST /personality/{id}/file-attachment":                     uploadBody,
	"POST /ritual/{id}/files":                                    uploadBody,
	"POST /webhooks/chat/{chatId}/messages":                      `{"mode":"user","message":"new"}`,
	"PUT /agent-job/{id}/status":                                 `{"status":"paused"}`,
	"PUT /chat/{id}":                                             `{"name":"new"}`,
	"PUT /file-attachment/{id}/comments":                         `{"content_version":1,"threads":[]}`,
	"PUT /job/{id}/result":                                       `{"result_id":"<message>"}`,
	"PUT /job/{id}/status":                                       `{"status":"complete"}`,
	"PUT /mood/{id}":                                             `{"name":"new"}`,
	"PUT /personality/{id}":                                      `{"name":"new","system_prompt":"new"}`,
	"PUT /personality/{id}/background-model":                     `{"model_id":"<job>"}`,
	"PUT /personality/{id}/expressions/{expression_key}":         `{"label":"new"}`,
	"PUT /personality/{id}/voice":                                `{"model_id":"<job>","voice":"alloy"}`,
	"PUT /provider-connections/{id}/models":                      `{"models":[{"id":"m","enabled":true}]}`,
	"PUT /ritual/{id}":                                           `{"name":"new","description":"new","content":"new"}`,
}

// answersWithoutTheRecord are the routes that answer another account with a success without reading
// or changing the owner's record. The test still checks that the answer holds nothing of the owner's
// and that the owner's rows stay the same.
var answersWithoutTheRecord = map[string]string{
	"GET /buzz/chats/{chatId}":                               "an empty list",
	"GET /discord/chats/{chatId}":                            "an empty list",
	"GET /slack/chats/{chatId}":                              "an empty list",
	"GET /chat/{chatId}/background-notices":                  "an empty list",
	"GET /chat/{chatId}/bookmarks":                           "an empty list",
	"GET /chat/{chatId}/expression-runs":                     "an empty list",
	"GET /chat/{chatId}/file-edit-grants":                    "an empty list",
	"GET /speech/chats/{id}/pending":                         "an empty list",
	"GET /chat/{chatId}/active-job":                          "no active job",
	"GET /personality/generate/{id}/active-job":              "no active job",
	"GET /chat/{chatId}/file-edit-grants/{fileId}":           "not granted, for the caller's own file",
	"PATCH /chat/{chatId}/chat-message/{messageId}/bookmark": "finds the caller's own message whatever the chat",
	"DELETE /chat/{chatId}/file-edit-grants/{fileId}":        "nothing to delete",
	"DELETE /chat/{chatId}/loaded-skills/{ritualId}":         "nothing to delete",
	"DELETE /buzz/chats/{chatId}/pending/{bindingId}":        "nothing to delete",
	"DELETE /discord/chats/{chatId}/pending/{bindingId}":     "nothing to delete",
	"DELETE /slack/chats/{chatId}/pending/{bindingId}":       "nothing to delete",
	"POST /chat/{chatId}/file-attachment":                    "stores the caller's own file",
	"POST /speech/tracks/{id}/skip":                          "nothing to skip",
}

func TestRoutesDoNotReachAnotherAccountsRecordsByID(t *testing.T) {
	s, client := newTestServer(t)
	owner, stranger := newAccount(t, s, client, "owner"), newAccount(t, s, client, "stranger")
	untouched := accountRows(t, s.sqlDB, owner)

	type refusal struct {
		route  route
		params []recordParam
		answer string
	}
	var refusals []refusal
	listed := maps.Clone(answersWithoutTheRecord)
	for _, r := range apiRoutes(t, s) {
		params := recordParams(t, r)
		if len(params) == 0 {
			continue
		}
		// First every id is the owner's, then only one of them, with the stranger's own for the rest.
		tries := [][]account{slices.Repeat([]account{owner}, len(params))}
		for i := range params {
			if len(params) > 1 {
				mixed := slices.Repeat([]account{stranger}, len(params))
				mixed[i] = owner
				tries = append(tries, mixed)
			}
		}
		delete(listed, r.String())
		for i, from := range tries {
			rec := callWithRecords(t, s, stranger, r, params, from, owner)
			answer := outcome(rec)
			if i == 0 {
				refusals = append(refusals, refusal{r, params, answer})
			}
			if _, ok := answersWithoutTheRecord[r.String()]; !ok {
				assert.GreaterOrEqual(t, rec.Code, http.StatusBadRequest, "%s answered another account: %s", r, answer)
			}
			assert.NotContains(t, answer, owner.secret, "%s showed another account's record", r)
			after := accountRows(t, s.sqlDB, owner)
			assert.Equal(t, untouched, after, "%s changed another account's record", r)
			untouched = after // so one bad route is reported once
		}
	}
	assert.Empty(t, listed, "answersWithoutTheRecord lists routes the server does not serve")

	for i, refused := range refusals {
		requireOwnerGetsAnotherAnswer(t, s, client, i, refused.route.String(), refused.answer, func(owner account) string {
			from := slices.Repeat([]account{owner}, len(refused.params))
			return outcome(callWithRecords(t, s, owner, refused.route, refused.params, from, owner))
		})
	}
}

// requireOwnerGetsAnotherAnswer makes a refused request again, as the owner of the records it names.
// The refusal shows an ownership check only if the owner gets another answer, or if the request
// changes something of theirs. Each owner is a fresh account, since many of these requests change or
// delete records.
func requireOwnerGetsAnotherAnswer(t *testing.T, s *Server, client *ent.Client, n int, request, refusal string, do func(owner account) string) {
	t.Helper()
	owner := newAccount(t, s, client, fmt.Sprint("owner", n))
	succeeded := strings.HasPrefix(refusal, "2")
	before := ""
	if succeeded {
		before = accountRows(t, s.sqlDB, owner)
	}
	if answer := do(owner); answer == refusal && (!succeeded || accountRows(t, s.sqlDB, owner) == before) {
		t.Errorf("%s gives its owner the answer it gives anyone else (%s), so this test does not show that it checks the owner. "+
			"Give it a body that passes validation, or the record it needs in newAccount", request, answer)
	}
}

// foreignIDRequests name a record in the query or the body, where <kind> stands for its id. The ids
// in their paths are always the caller's own.
var foreignIDRequests = []struct {
	method, path, query, body string
}{
	{"GET", "/chat", "personality_id=<personality>", ""},
	{"GET", "/chat", "group_id=<folder>", ""},
	{"POST", "/chat", "", `{"name":"new","group_id":"<folder>"}`},
	{"PUT", "/chat/{id}", "", `{"name":"new","group_id":"<folder>"}`},
	{"PATCH", "/chat/{id}", "", `{"group_id":"<folder>"}`},
	{"POST", "/chat", "", `{"name":"new","personality_id":"<personality>"}`},
	{"PUT", "/chat/{id}", "", `{"name":"new","personality_id":"<personality>"}`},
	{"PATCH", "/chat/{id}", "", `{"personality_id":"<personality>"}`},
	{"PATCH", "/chat/{id}", "", `{"active_mood_id":"<mood>"}`},
	{"POST", "/chat/{id}/fork", "", `{"message_id":"<message>"}`},
	{"POST", "/chat/{chatId}/chat-message", "", `{"message":"new","origin":"User","attachments":[{"id":"<file>"}]}`},
	{"POST", "/chat/{chatId}/chat-message", "", `{"message":"new","origin":"User","rituals":[{"id":"<ritual>"}]}`},
	{"POST", "/chat/{chatId}/chat-message", "", `{"message":"new","origin":"User","comment":{"file_id":"<file>","thread_id":"t"}}`},

	{"GET", "/personality", "personality_ids=<personality>", ""},
	{"POST", "/personality", "", `{"name":"new","system_prompt":"new","cover_image_id":"<image>"}`},
	{"PUT", "/personality/{id}", "", `{"name":"new","system_prompt":"new","cover_image_id":"<image>"}`},
	{"PUT", "/personality/generate/{id}", "", `{"current_step":1,"answers":{},"image_style":"new","reference_image_id":"<image>"}`},
	{"POST", "/personality/generate/{id}/accept", "", `{"name":"new","cover_image_id":"<image>"}`},
	{"PUT", "/personality/{id}/expressions/{expression_key}", "", `{"image_id":"<image>"}`},
	{"PUT", "/user/preferences", "", `{"default_model_id":"<model>","default_personality_id":"<personality>"}`},
	{"POST", "/mood", "", `{"name":"new","description":"new","prompt_snippet":"new","image_ids":["<image>"]}`},
	{"POST", "/mood", "", `{"name":"new","description":"new","prompt_snippet":"new","ritual_ids":["<ritual>"]}`},
	{"PUT", "/mood/{id}", "", `{"name":"new","description":"new","prompt_snippet":"new","image_ids":["<image>"]}`},
	{"PUT", "/mood/{id}", "", `{"name":"new","description":"new","prompt_snippet":"new","ritual_ids":["<ritual>"]}`},
	{"POST", "/mood/{id}/personalities", "", `{"personality_ids":["<personality>"]}`},

	{"GET", "/memory", "chat_id=<chat>", ""},
	{"GET", "/memory", "pinned_personality_id=<personality>", ""},
	{"POST", "/memory", "", `{"content":"new","level":"thread","chat_id":"<chat>"}`},
	{"POST", "/memory", "", `{"content":"new","level":"personality","pinned_personality_id":"<personality>"}`},
	{"PATCH", "/memory/{id}", "", `{"level":"personality","pinned_personality_id":"<personality>"}`},
	{"POST", "/memory/{id}/scope", "", `{"level":"thread","chat_id":"<chat>"}`},
	{"POST", "/memory/{id}/scope", "", `{"level":"personality","personality_id":"<personality>"}`},
	{"PUT", "/memory/{id}/pin", "", `{"pinned_personality_id":"<personality>"}`},
	{"POST", "/memory/batch", "", `{"items":[{"content":"new","level":"thread","chat_id":"<chat>"}]}`},
	{"POST", "/memory/batch/patch", "", `{"ids":["<memory>"],"patch":{"content":"new"}}`},
	{"POST", "/memory/batch/delete", "", `{"ids":["<memory>"]}`},

	{"POST", "/ritual", "", `{"name":"new","description":"new","content":"new","personality_id":"<personality>"}`},
	{"POST", "/ritual", "", `{"name":"new","description":"new","content":"new","mcp_server_ids":["<connector>"]}`},
	{"PUT", "/ritual/{id}", "", `{"name":"new","description":"new","content":"new","personality_id":"<personality>"}`},
	{"PUT", "/ritual/{id}", "", `{"name":"new","description":"new","content":"new","mcp_server_ids":["<connector>"]}`},
	{"PATCH", "/mcp-servers/{id}", "", `{"ritual_ids":["<ritual>"]}`},
	{"PUT", "/agent-job/{id}", "", `{"chat_id":"<chat>"}`},
	{"GET", "/job", "reference=<message>", ""},

	{"GET", "/file-attachment", "chat_message_id=<message>", ""},
	{"PUT", "/file-attachment/{id}/content", "chat_id=<chat>", "new"},
	{"POST", "/image-gallery/move", "", `{"ids":["<image>"],"folder":"new"}`},
	{"POST", "/image-gallery/delete", "", `{"ids":["<image>"]}`},

	{"POST", "/buzz/agents", "", `{"personality_id":"<personality>"}`},
	{"POST", "/buzz/bindings", "", `{"community_id":"<buzz community>","channel_id":"00000000-0000-0000-0000-000000000001"}`},
	{"PATCH", "/buzz/bindings/{id}", "", `{"chat_id":"<chat>"}`},
	{"POST", "/discord/bindings", "", `{"bot_id":"<discord bot>","guild_id":"1","channel_id":"2"}`},
	{"PATCH", "/discord/bindings/{id}", "", `{"chat_id":"<chat>"}`},
	{"GET", "/slack/manifest", "personality_id=<personality>", ""},
	{"POST", "/slack/bindings", "", `{"app_id":"<slack app>","channel_id":"C1"}`},
	{"PATCH", "/slack/bindings/{id}", "", `{"chat_id":"<chat>"}`},
}

func TestRequestsCannotNameAnotherAccountsRecords(t *testing.T) {
	s, client := newTestServer(t)
	owner, stranger := newAccount(t, s, client, "owner"), newAccount(t, s, client, "stranger")
	untouched := accountRows(t, s.sqlDB, owner)
	served := apiRoutes(t, s)

	for i, req := range foreignIDRequests {
		r := route{req.method, req.path}
		require.Contains(t, served, r)
		// send makes the request as caller, naming the records of named.
		send := func(caller, named account) string {
			path := fillPath(r.path, func(param string) string {
				for _, p := range recordParams(t, r) {
					if p.name == param {
						return caller.ids[p.kind]
					}
				}
				return otherPathValues[param]
			})
			if req.query != "" {
				path += "?" + named.fill(req.query)
			}
			return outcome(call(t, s, caller.token, r.method, path, named.fill(req.body)))
		}
		request := fmt.Sprintf("%s %s %s", r, req.query, req.body)

		answer := send(stranger, owner)
		assert.NotContains(t, answer, owner.secret, "%s showed another account's record", request)
		after := accountRows(t, s.sqlDB, owner)
		assert.Equal(t, untouched, after, "%s changed another account's record, or stored a link to it", request)
		untouched = after
		requireOwnerGetsAnotherAnswer(t, s, client, i, request, answer, func(owner account) string { return send(owner, owner) })
	}
}

func TestReadsShowOnlyTheCallersRecords(t *testing.T) {
	s, client := newTestServer(t)
	other, caller := newAccount(t, s, client, "other"), newAccount(t, s, client, "caller")
	shown := map[string]bool{}
	for _, r := range apiRoutes(t, s) {
		_, public := publicRoutes[r.String()]
		if r.method != http.MethodGet || public || strings.HasPrefix(r.path, "/v1/") {
			continue
		}
		params := recordParams(t, r)
		answer := outcome(callWithRecords(t, s, caller, r, params, slices.Repeat([]account{caller}, len(params)), caller))
		assert.NotContains(t, answer, other.secret, "%s showed another account's record", r)
		for kind, id := range other.ids {
			if kind != "model" { // every account picks from the same models
				assert.NotContains(t, answer, id, "%s showed the id of another account's %s", r, kind)
			}
		}
		shown[r.path] = strings.Contains(answer, caller.secret)
	}
	for _, list := range []string{"/chat", "/chat-groups", "/file-attachment", "/image-gallery", "/mcp-servers", "/memory", "/memory/entities",
		"/mood", "/personality", "/ritual", "/webhook-tokens", "/webhooks/chat"} {
		assert.True(t, shown[list], "GET %s did not show the caller's own record, so the check above proves nothing for it", list)
	}
}

// callWithRecords calls r as caller. The i-th record its path names is from[i]'s; a body's are
// owner's.
func callWithRecords(t *testing.T, s *Server, caller account, r route, params []recordParam, from []account, owner account) *httptest.ResponseRecorder {
	t.Helper()
	path := fillPath(r.path, func(name string) string {
		if i := slices.IndexFunc(params, func(p recordParam) bool { return p.name == name }); i >= 0 {
			return from[i].ids[params[i].kind]
		}
		return otherPathValues[name]
	})
	token := caller.token
	if strings.HasPrefix(r.path, "/webhooks/") {
		token = caller.webhookToken
	}
	body, ok := requestBodies[r.String()]
	if !ok {
		body = "{}"
	}
	return call(t, s, token, r.method, path, owner.fill(body))
}

func outcome(rec *httptest.ResponseRecorder) string {
	return fmt.Sprintf("%d %s", rec.Code, strings.TrimSpace(rec.Body.String()))
}

// recordParam is one path parameter that names a record.
type recordParam struct{ name, kind string }

// recordParams lists the parameters of r's path that name an account's record.
func recordParams(t *testing.T, r route) []recordParam {
	t.Helper()
	if _, public := publicRoutes[r.String()]; public || strings.HasPrefix(r.path, "/v1/") {
		return nil // open to anyone, or staff only: see routes_auth_test.go
	}
	var out []recordParam
	done := ""
	for _, segment := range strings.Split(r.path, "/")[1:] {
		done += "/" + segment
		name, isParam := strings.CutPrefix(strings.TrimSuffix(segment, "}"), "{")
		if _, other := otherPathValues[name]; !isParam || other {
			continue
		}
		kind, ok := recordAt[done]
		if whole, listed := recordAt[r.path]; listed && !strings.Contains(r.path[len(done):], "{") {
			kind, ok = whole, true
		}
		require.True(t, ok, "%s: add %q to recordAt, so this test can try another account's id there", r, done)
		out = append(out, recordParam{name, kind})
	}
	return out
}

// storagePath is a stored file's key. It starts with the id of the file's owner, and the ids after
// that only name folders.
var storagePath = regexp.MustCompile(`users/[^|\s]+`)

// accountRows is every database row that holds the id of the account or of one of its records.
func accountRows(t *testing.T, db *sql.DB, a account) string {
	t.Helper()
	ids := append(slices.Collect(maps.Values(a.ids)), a.userID.String())
	var out []string
	for _, table := range queryText(t, db, `SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name`) {
		for _, row := range queryText(t, db, `SELECT * FROM "`+table+`"`) {
			withoutPaths := storagePath.ReplaceAllString(row, "")
			if slices.ContainsFunc(ids, func(id string) bool { return strings.Contains(withoutPaths, id) }) {
				out = append(out, table+": "+row)
			}
		}
	}
	return strings.Join(out, "\n")
}

func queryText(t *testing.T, db *sql.DB, query string) []string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), query)
	require.NoError(t, err)
	defer rows.Close()
	columns, err := rows.Columns()
	require.NoError(t, err)
	var out []string
	for rows.Next() {
		values, targets := make([]sql.NullString, len(columns)), make([]any, len(columns))
		for i := range values {
			targets[i] = &values[i]
		}
		require.NoError(t, rows.Scan(targets...))
		row := make([]string, len(columns))
		for i, v := range values {
			row[i] = v.String
		}
		out = append(out, strings.Join(row, "|"))
	}
	require.NoError(t, rows.Err())
	return out
}
