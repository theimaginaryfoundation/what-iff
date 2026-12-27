package server

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/schema"
	"github.com/google/uuid"
	"github.com/gorilla/mux"
	_ "github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"

	// The plugins cmd/api-server links, so their routes are checked with the rest.
	_ "github.com/theimaginaryfoundation/what-iff/internal/buzzplugin"
	_ "github.com/theimaginaryfoundation/what-iff/internal/discordplugin"
	_ "github.com/theimaginaryfoundation/what-iff/internal/remotesyncplugin"
	_ "github.com/theimaginaryfoundation/what-iff/internal/slackplugin"
)

// appOrigin is the one origin the test server lets a browser call it from.
const appOrigin = "https://app.example.com"

// newTestServer builds the whole server with every route it can serve, on an in-memory database
// holding the real schema. The mock LLM backend keeps every provider client off the network.
func newTestServer(t *testing.T) (*Server, *ent.Client) {
	t.Helper()
	t.Setenv("JWT_SECRET", "test-access-secret-0123456789abcdef")
	t.Setenv("JWT_REFRESH_SECRET", "test-refresh-secret-0123456789abcdef")
	t.Setenv("LOCAL_FILE_STORE_DIR", t.TempDir())
	t.Setenv("DISCORD_RELAY_ENABLED", "true")
	t.Setenv("BUZZ_RELAY_ENABLED", "true")
	t.Setenv("SLACK_RELAY_ENABLED", "true")
	t.Setenv("REMOTE_SYNC_ENABLED", "true")
	t.Setenv("REMOTE_SYNC_INTERVAL", "off")
	// The shared browser's routes, with no Chromium behind them: opening one fails.
	t.Setenv("BROWSER_HOST", "chromium")
	t.Setenv("BROWSER_CHROMIUM_URL", "http://127.0.0.1:1")
	t.Setenv("BROWSER_PROXY_LISTEN", "127.0.0.1:0")

	db, err := sql.Open("sqlite3", "file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1")
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, db)))
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, client.Schema.Create(context.Background(), schema.WithHooks(postgresTypesAsText)))

	s := NewServer(&Config{
		LLMBackend:            "mock",
		TokenEncryptionSecret: "12345678901234567890123456789012",
		Environment:           "test",
		AllowedOrigins:        []string{appOrigin},
	}, zap.NewNop(), &telemetry.Telemetry{}, client, db)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = s.Shutdown(ctx)
	})
	return s, client
}

// postgresTypesAsText stores the column types only Postgres has (pgvector) as text.
func postgresTypesAsText(next schema.Creator) schema.Creator {
	return schema.CreateFunc(func(ctx context.Context, tables ...*schema.Table) error {
		for _, tbl := range tables {
			for _, c := range tbl.Columns {
				if c.SchemaType[dialect.Postgres] != "" && c.SchemaType[dialect.SQLite] == "" {
					c.SchemaType[dialect.SQLite] = "text"
				}
			}
		}
		return next.Create(ctx, tables...)
	})
}

// route is one method of one registered path.
type route struct {
	method string
	path   string // the mux template without the /api prefix, e.g. /chat/{id}
}

func (r route) String() string { return r.method + " " + r.path }

// apiRoutes lists every route the server registered under /api, except CORS preflights.
func apiRoutes(t *testing.T, s *Server) []route {
	t.Helper()
	var routes []route
	require.NoError(t, s.router.Walk(func(r *mux.Route, _ *mux.Router, _ []*mux.Route) error {
		if r.GetHandler() == nil {
			return nil // a path prefix that only holds other routes
		}
		path, err := r.GetPathTemplate()
		require.NoError(t, err)
		methods, err := r.GetMethods()
		require.NoError(t, err, "%s is registered without a method, so it answers every one", path)
		for _, m := range methods {
			if m == http.MethodOptions {
				continue
			}
			rest, ok := strings.CutPrefix(path, "/api")
			require.True(t, ok, "%s is outside /api", path)
			routes = append(routes, route{m, rest})
		}
		return nil
	}))
	require.NotEmpty(t, routes)
	slices.SortFunc(routes, func(a, b route) int { return strings.Compare(a.String(), b.String()) })
	return slices.Compact(routes) // the same route on two routers is one route
}

// fillPath replaces each {name} or {name:pattern} in a mux template with what value returns for its
// name. A pattern may itself hold braces.
func fillPath(template string, value func(name string) string) string {
	var out strings.Builder
	for {
		start := strings.IndexByte(template, '{')
		if start < 0 {
			out.WriteString(template)
			return out.String()
		}
		out.WriteString(template[:start])
		depth, end := 0, start
		for ; end < len(template); end++ {
			switch template[end] {
			case '{':
				depth++
			case '}':
				depth--
			}
			if depth == 0 {
				break
			}
		}
		name, _, _ := strings.Cut(template[start+1:end], ":")
		out.WriteString(value(name))
		template = template[end+1:]
	}
}

// uploadBody is a multipart upload of a small text file, under both names the upload routes use.
const uploadBody = "--" + uploadBoundary + uploadFile + "attachment" + uploadContent + uploadBoundary +
	uploadFile + "file" + uploadContent + uploadBoundary + "--\r\n"

const (
	uploadBoundary = "upload-boundary"
	uploadFile     = "\r\nContent-Type: text/markdown\r\nContent-Disposition: form-data; filename=\"new.md\"; name="
	uploadContent  = "\r\n\r\nnew\r\n--"
)

// call sends body, JSON or uploadBody, to /api + path through the real router. An empty token sends no
// credentials.
func call(t *testing.T, s *Server, token, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req := httptest.NewRequest(method, "/api"+path, strings.NewReader(body)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	if body == uploadBody {
		req.Header.Set("Content-Type", "multipart/form-data; boundary="+uploadBoundary)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	s.router.ServeHTTP(rec, req)
	return rec
}
