package accountexport

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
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

// download requests the file address behind an emailed link.
func download(t *testing.T, h *Handler, token string, header http.Header) *httptest.ResponseRecorder {
	t.Helper()
	return serveLink(t, h, http.MethodGet, token+"/file", header)
}

// serveLink requests an emailed link, or an address below it, through the public routes.
func serveLink(t *testing.T, h *Handler, method, link string, header http.Header) *httptest.ResponseRecorder {
	t.Helper()
	router := mux.NewRouter()
	h.RegisterPublicRoutes(router.PathPrefix("/api").Subrouter())
	req := httptest.NewRequest(method, "/api"+exportlink.RoutePrefix+link, nil)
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

	// Nor is a HEAD, which still answers with the redirect.
	head := serveLink(t, h, http.MethodHead, tokenFor(t, links, key, time.Now().Add(time.Hour))+"/file", nil)
	assert.Equal(t, http.StatusFound, head.Code)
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
			for _, link := range []string{c.token, c.token + "/file"} {
				rec := serveLink(t, h, http.MethodGet, link, nil)
				assert.Equal(t, c.want, rec.Code)
				assert.Empty(t, rec.Header().Get("Location"))
				assert.Contains(t, rec.Header().Get("Content-Type"), "text/plain")
				assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
				assert.Equal(t, "no-referrer", rec.Header().Get("Referrer-Policy"))
			}
		})
	}

	// With download links off, neither address serves anything.
	off := &Handler{logger: zap.NewNop(), fileStore: store}
	assert.Equal(t, http.StatusNotFound, download(t, off, valid, nil).Code)
	assert.Equal(t, http.StatusNotFound, serveLink(t, off, http.MethodGet, valid, nil).Code)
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

	page := serveLink(t, h, http.MethodGet, tokenFor(t, links, key, time.Now().Add(time.Hour)), nil)
	require.Equal(t, http.StatusOK, page.Code, page.Body.String())
	assert.Contains(t, page.Header().Get("Content-Security-Policy"), "frame-src 'self';")
	assert.NotContains(t, page.Body.String(), "file://", "the server's paths stay out of the page")

	require.NoError(t, store.DeleteFile(context.Background(), key))
	assert.Equal(t, http.StatusGone, download(t, h, tokenFor(t, links, key, time.Now().Add(time.Hour)), nil).Code)
}

// The emailed link opens a page that starts the download, so a browser that blocks the jump to file
// storage still shows something (#679).
func TestExportDownloadPage(t *testing.T) {
	owner := uuid.New()
	key := "exports/" + owner.String() + "/files-export-20261203-120000-part-01.zip"
	links := exportlink.New("secret", "https://app.test/api")
	token := tokenFor(t, links, key, time.Now().Add(time.Hour))
	auditor := &recordingAuditor{}
	h := &Handler{logger: zap.NewNop(), fileStore: &presigningStore{keys: map[string]bool{key: true}}, auditor: auditor}
	h.UseDownloadLinks(links)

	rec := serveLink(t, h, http.MethodGet, token, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Empty(t, rec.Header().Get("Location"))
	assert.Equal(t, "text/html; charset=utf-8", rec.Header().Get("Content-Type"))
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	assert.Equal(t, "no-referrer", rec.Header().Get("Referrer-Policy"))
	assert.Equal(t, "noindex", rec.Header().Get("X-Robots-Tag"))

	body := rec.Body.String()
	assert.Contains(t, body, `<a class="button" href="`+token+`/file">Download</a>`, "a plain link, so it works without JavaScript")
	assert.Contains(t, body, `src="`+token+`/file"></iframe>`, "the download starts by itself")
	assert.Contains(t, body, "files-export-20261203-120000-part-01.zip")
	assert.NotContains(t, body, "X-Amz-Signature", "the presigned URL is not put in the page")
	assert.NotContains(t, body, "<script")

	csp := rec.Header().Get("Content-Security-Policy")
	assert.Contains(t, csp, "default-src 'none'")
	assert.Contains(t, csp, "frame-src 'self' https://bucket.s3.test;", "the frame may follow the redirect to storage, and nowhere else")
	assert.Contains(t, csp, "frame-ancestors 'none'")
	_, rest, _ := strings.Cut(body, "<style>")
	style, _, _ := strings.Cut(rest, "</style>")
	sum := sha256.Sum256([]byte(style))
	assert.Contains(t, csp, "style-src 'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'", "the hash is of the style as served")

	head := serveLink(t, h, http.MethodHead, token, nil)
	assert.Equal(t, http.StatusOK, head.Code)
	assert.Equal(t, csp, head.Header().Get("Content-Security-Policy"))
	assert.Empty(t, auditor.actions, "opening the page is not a download")
}

// presignFunc is a store that only presigns, and cannot list.
type presignFunc struct {
	storage.FileStore
	presign func() (string, error)
}

func (s presignFunc) PresignGetObject(context.Context, string, time.Duration) (string, error) {
	return s.presign()
}

// When storage gives no usable address, the page says so rather than offering a dead button, and
// the file address records no download.
func TestExportDownload_StorageFailures(t *testing.T) {
	key := "exports/" + uuid.NewString() + "/account-export.zip"
	links := exportlink.New("secret", "https://app.test/api")
	token := tokenFor(t, links, key, time.Now().Add(time.Hour))
	for name, presign := range map[string]func() (string, error){
		"presign fails":      func() (string, error) { return "", errors.New("no credentials") },
		"unusable URL":       func() (string, error) { return "https://bucket.s3.test/%zz", nil },
		"unsupported scheme": func() (string, error) { return "ftp://bucket.s3.test/a.zip", nil },
	} {
		t.Run(name, func(t *testing.T) {
			auditor := &recordingAuditor{}
			h := &Handler{logger: zap.NewNop(), fileStore: presignFunc{presign: presign}, auditor: auditor}
			h.UseDownloadLinks(links)
			for _, link := range []string{token, token + "/file"} {
				rec := serveLink(t, h, http.MethodGet, link, nil)
				assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
				assert.Contains(t, rec.Body.String(), msgDownloadFailed)
			}
			assert.Empty(t, auditor.actions)
		})
	}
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
	assert.WithinDuration(t, time.Now().Add(72*time.Hour), expires, time.Minute, "emailed links last three days")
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
