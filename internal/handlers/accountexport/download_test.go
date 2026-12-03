package accountexport

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/exportlink"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
)

// presigningStore stands in for S3: it lists and presigns, recording the TTL asked for.
type presigningStore struct {
	keys    map[string]bool
	lastTTL time.Duration
}

func (s *presigningStore) UploadFile(context.Context, string, []byte, string) error { return nil }
func (s *presigningStore) DownloadFile(context.Context, string) ([]byte, error) {
	return nil, errors.New("the download route must never read an export itself")
}
func (s *presigningStore) DeleteFile(context.Context, string) error { return nil }

func (s *presigningStore) ListObjects(_ context.Context, prefix string) ([]storage.ObjectInfo, error) {
	var out []storage.ObjectInfo
	for k := range s.keys {
		if strings.HasPrefix(k, prefix) {
			out = append(out, storage.ObjectInfo{Key: k})
		}
	}
	return out, nil
}

func (s *presigningStore) PresignGetObject(_ context.Context, key string, ttl time.Duration) (string, error) {
	s.lastTTL = ttl
	return "https://bucket.s3.test/" + key + "?X-Amz-Signature=abc", nil
}

// recordingAuditor captures audit actions.
type recordingAuditor struct {
	mu      sync.Mutex
	actions []string
	users   []uuid.UUID
}

func (a *recordingAuditor) AuditAccountExport(_ context.Context, userID uuid.UUID, action, _ string, _ map[string]any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.actions = append(a.actions, action)
	a.users = append(a.users, userID)
}

func download(t *testing.T, h *Handler, token string, header http.Header) *httptest.ResponseRecorder {
	t.Helper()
	router := mux.NewRouter()
	h.RegisterPublicRoutes(router.PathPrefix("/api").Subrouter())
	req := httptest.NewRequest(http.MethodGet, "/api"+exportlink.RoutePrefix+token, nil)
	for k, v := range header {
		req.Header[k] = v
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func tokenFor(t *testing.T, s *exportlink.Signer, key string, expires time.Time) string {
	t.Helper()
	tok, err := s.Token(key, expires)
	require.NoError(t, err)
	return tok
}

func TestDownloadExport_RedirectsToAFreshShortLivedURL(t *testing.T) {
	owner := uuid.New()
	key := "exports/" + owner.String() + "/account-export-20261203-120000.zip"
	store := &presigningStore{keys: map[string]bool{key: true}}
	auditor := &recordingAuditor{}
	h := &Handler{logger: zap.NewNop(), fileStore: store, auditor: auditor}
	links := exportlink.New("secret", "https://app.test/api")
	h.UseDownloadLinks(links)

	rec := download(t, h, tokenFor(t, links, key, time.Now().Add(time.Hour)), nil)

	require.Equal(t, http.StatusFound, rec.Code, rec.Body.String())
	assert.Equal(t, "https://bucket.s3.test/"+key+"?X-Amz-Signature=abc", rec.Header().Get("Location"))
	assert.Equal(t, downloadRedirectTTL, store.lastTTL, "the presign only has to outlive the redirect")
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	assert.Equal(t, "no-referrer", rec.Header().Get("Referrer-Policy"))
	assert.Equal(t, []string{"downloaded"}, auditor.actions, "the owner's activity log shows the link was used")
	assert.Equal(t, []uuid.UUID{owner}, auditor.users)

	// A resumed download (Range) is not a new download.
	download(t, h, tokenFor(t, links, key, time.Now().Add(time.Hour)), http.Header{"Range": {"bytes=100-"}})
	assert.Len(t, auditor.actions, 1)
}

func TestDownloadExport_RefusesWhatItShould(t *testing.T) {
	owner := uuid.New()
	key := "exports/" + owner.String() + "/files-export-20261203-120000-part-01.zip"
	store := &presigningStore{keys: map[string]bool{key: true}}
	links := exportlink.New("secret", "https://app.test/api")
	h := &Handler{logger: zap.NewNop(), fileStore: store}
	h.UseDownloadLinks(links)
	valid := tokenFor(t, links, key, time.Now().Add(time.Hour))

	cases := map[string]struct {
		token string
		want  int
	}{
		"expired":              {tokenFor(t, links, key, time.Now().Add(-time.Minute)), http.StatusGone},
		"tampered":             {valid[:len(valid)-2] + "AA", http.StatusNotFound},
		"another server's":     {tokenFor(t, exportlink.New("other", "https://x.test/api"), key, time.Now().Add(time.Hour)), http.StatusNotFound},
		"outside exports":      {tokenFor(t, links, "users/"+owner.String()+"/images/cat.png", time.Now().Add(time.Hour)), http.StatusNotFound},
		"not an archive":       {tokenFor(t, links, "exports/"+owner.String()+"/notes.txt", time.Now().Add(time.Hour)), http.StatusNotFound},
		"nested path":          {tokenFor(t, links, "exports/"+owner.String()+"/x/../y.zip", time.Now().Add(time.Hour)), http.StatusNotFound},
		"export since removed": {tokenFor(t, links, "exports/"+owner.String()+"/gone.zip", time.Now().Add(time.Hour)), http.StatusGone},
		"malformed":            {"not-a-token", http.StatusNotFound},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			rec := download(t, h, c.token, nil)
			assert.Equal(t, c.want, rec.Code)
			assert.Empty(t, rec.Header().Get("Location"))
			assert.Contains(t, rec.Header().Get("Content-Type"), "text/plain")
		})
	}

	// With download links off, the route serves nothing.
	off := &Handler{logger: zap.NewNop(), fileStore: store}
	assert.Equal(t, http.StatusNotFound, download(t, off, valid, nil).Code)
}

// A self-hosted install's local store "presigns" to a file:// path; the route serves the file.
func TestDownloadExport_ServesLocalExports(t *testing.T) {
	t.Setenv("LOCAL_FILE_STORE_DIR", t.TempDir())
	store, err := storage.NewFileStore(context.Background(), "", "", zap.NewNop())
	require.NoError(t, err)
	owner := uuid.New()
	key := "exports/" + owner.String() + "/account-export-20261203-120000.zip"
	require.NoError(t, store.UploadFile(context.Background(), key, []byte("PK zip bytes"), "application/zip"))

	links := exportlink.New("secret", "http://localhost:8080/api")
	h := &Handler{logger: zap.NewNop(), fileStore: store}
	h.UseDownloadLinks(links)

	rec := download(t, h, tokenFor(t, links, key, time.Now().Add(time.Hour)), nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	body, _ := io.ReadAll(rec.Body)
	assert.Equal(t, "PK zip bytes", string(body))
	assert.Equal(t, "application/zip", rec.Header().Get("Content-Type"))
	assert.Contains(t, rec.Header().Get("Content-Disposition"), "account-export-20261203-120000.zip")

	require.NoError(t, store.DeleteFile(context.Background(), key))
	assert.Equal(t, http.StatusGone, download(t, h, tokenFor(t, links, key, time.Now().Add(time.Hour)), nil).Code)
}

func TestPresignBundle_EmailsAppLinksWhenConfigured(t *testing.T) {
	key := "exports/" + uuid.NewString() + "/account-export.zip"
	store := &presigningStore{keys: map[string]bool{key: true}}
	h := &Handler{logger: zap.NewNop(), fileStore: store}

	url, expires, err := h.presignBundle(context.Background(), key)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(url, "https://bucket.s3.test/"), "without a public API URL the email keeps the presigned URL")
	assert.Equal(t, presignTTL, store.lastTTL)
	assert.WithinDuration(t, time.Now().Add(presignTTL), expires, time.Minute)

	links := exportlink.New("secret", "https://app.test/api")
	h.UseDownloadLinks(links)
	url, expires, err = h.presignBundle(context.Background(), key)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(url, "https://app.test/api"+exportlink.RoutePrefix), url)
	got, err := links.Verify(strings.TrimPrefix(url, "https://app.test/api"+exportlink.RoutePrefix))
	require.NoError(t, err)
	assert.Equal(t, key, got)
	assert.WithinDuration(t, time.Now().Add(presignTTL), expires, time.Minute, "the link keeps the promised 24 hours")
}

func TestExportOwner(t *testing.T) {
	id := uuid.New()
	got, ok := exportOwner("exports/" + id.String() + "/a.zip")
	assert.True(t, ok)
	assert.Equal(t, id, got)
	for _, bad := range []string{"", "exports/", "exports/not-a-uuid/a.zip", "exports/" + id.String() + "/", "exports/" + id.String() + "/.zip", "users/" + id.String() + "/a.zip"} {
		_, ok := exportOwner(bad)
		assert.False(t, ok, bad)
	}
}
