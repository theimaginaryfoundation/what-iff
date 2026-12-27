package sharelink

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
	"go.uber.org/zap"
)

const testKey = "AAAAAAAAAAAAAAAAAAAAAA" // 22 characters

// fakeStore is one owner's gallery and one share, with attempts and bans in memory.
type fakeStore struct {
	memGate
	owner    uuid.UUID
	files    []models.FileAttachment
	shared   *models.FileAttachment
	passcode string
	gen      int
	root     string // the folder the share was made from
	sealed   error  // what decrypting the passcode fails with, if it does
}

func (f *fakeStore) SharedItemByKey(_ context.Context, key string) (*models.SharedItem, error) {
	if key != testKey || f.shared == nil {
		return nil, models.ErrShareLinkNotFound
	}
	ct := ""
	if f.passcode != "" {
		ct = "sealed"
	}
	return &models.SharedItem{Key: key, OwnerID: f.owner, File: f.shared, PasscodeCiphertext: ct, PasscodeGeneration: f.gen, RootFolder: f.root}, nil
}
func (f *fakeStore) SharePasscode(*models.SharedItem) (string, error) { return f.passcode, f.sealed }
func (f *fakeStore) SharedProjectFiles(_ context.Context, owner uuid.UUID, root string) ([]models.FileAttachment, error) {
	var out []models.FileAttachment
	for _, file := range f.files {
		if owner == f.owner && models.FolderIsWithin(file.Folder, root) {
			out = append(out, file)
		}
	}
	return out, nil
}
func (f *fakeStore) SharedProjectFile(_ context.Context, owner uuid.UUID, root, folder, name string) (*models.FileAttachment, error) {
	for i, file := range f.files {
		if owner == f.owner && models.FolderIsWithin(folder, root) && file.Folder == folder && file.Name == name {
			return &f.files[i], nil
		}
	}
	return nil, datastore.ErrFileAttachmentNotFound
}
func (f *fakeStore) ShareScope(context.Context, uuid.UUID, uuid.UUID) (models.ShareScope, error) {
	return models.ShareScope{FileName: "index.html", WebApp: true, Folder: "site"}, nil
}
func (f *fakeStore) ShareLinkForFile(context.Context, uuid.UUID, uuid.UUID) (*models.ShareLink, error) {
	return nil, models.ErrShareLinkNotFound
}
func (f *fakeStore) CreateShareLink(context.Context, uuid.UUID, uuid.UUID, bool) (*models.ShareLink, bool, error) {
	return nil, false, nil
}
func (f *fakeStore) UpdateShareLink(context.Context, uuid.UUID, uuid.UUID, *bool, bool) (*models.ShareLink, error) {
	return nil, nil
}
func (f *fakeStore) DeleteShareLink(context.Context, uuid.UUID, uuid.UUID) error { return nil }
func (f *fakeStore) ListShareLinks(context.Context, uuid.UUID) ([]models.ShareLink, error) {
	return nil, nil
}

// memFiles holds each file's bytes under its key.
type memFiles map[string][]byte

func (m memFiles) UploadFile(_ context.Context, key string, b []byte, _ string) error {
	m[key] = b
	return nil
}
func (m memFiles) DownloadFile(_ context.Context, key string) ([]byte, error) { return m[key], nil }
func (m memFiles) DeleteFile(_ context.Context, key string) error             { delete(m, key); return nil }

func setup(t *testing.T) (*fakeStore, http.Handler) {
	t.Helper()
	owner := uuid.New()
	file := func(folder, name string) models.FileAttachment {
		return models.FileAttachment{ID: uuid.New(), Folder: folder, Name: name, FileType: "text/plain", S3Key: folder + "/" + name, ContentVersion: 1}
	}
	page := file("site", "index.html")
	page.FileType = "text/html"
	s := &fakeStore{
		owner:    owner,
		passcode: "Abc123Def456",
		gen:      1,
		files: []models.FileAttachment{
			page,
			file("site/css", "app.css"),
			file("other", "secret.txt"),
			file("sites", "lookalike.txt"),
		},
	}
	s.shared = &s.files[0]
	s.root = "site"
	files := memFiles{"site/index.html": []byte("<h1>hi</h1>"), "site/css/app.css": []byte("h1{}"), "other/secret.txt": []byte("secret")}
	h := NewHandler(s, func() storage.FileStore { return files }, zap.NewNop(), Config{Secret: "test-secret"})
	r := mux.NewRouter()
	h.RegisterPublicRoutes(r.PathPrefix("/api").Subrouter())
	return s, r
}

func call(h http.Handler, method, path, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.RemoteAddr = "203.0.113.7:1234"
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestSharedWebApp_LockedUntilUnlocked_AndConfinedToItsFolder(t *testing.T) {
	s, h := setup(t)
	base := "/api/shared/" + testKey

	// Locked: nothing about the share.
	rec := call(h, "GET", base, "")
	require.Equal(t, http.StatusUnauthorized, rec.Code)
	require.JSONEq(t, `{"locked":true}`, rec.Body.String())
	require.Equal(t, http.StatusUnauthorized, call(h, "GET", base+"/files/index.html", "").Code)

	// A wrong passcode says how many tries are left; the right one gives the share's cookie.
	rec = call(h, "POST", base+"/unlock", `{"passcode":"abc123def456"}`)
	require.Equal(t, http.StatusUnauthorized, rec.Code, "passcodes are case-sensitive")
	require.Contains(t, rec.Body.String(), `"attempts_left":4`)
	rec = call(h, "POST", base+"/unlock", `{"passcode":"Abc123Def456"}`)
	require.Equal(t, http.StatusNoContent, rec.Code)
	cookie := rec.Result().Cookies()[0]

	rec = call(h, "GET", base, "", cookie)
	require.Equal(t, http.StatusOK, rec.Code)
	require.JSONEq(t, `{"name":"index.html","file_type":"text/html","content_version":1,"web_app":true,"page":"index.html","project_name":"site"}`, rec.Body.String())

	rec = call(h, "GET", base+"/files", "", cookie)
	require.Equal(t, http.StatusOK, rec.Code)
	var listing struct{ Files []sharedFile }
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &listing))
	var paths []string
	for _, f := range listing.Files {
		paths = append(paths, f.Path)
	}
	require.Equal(t, []string{"index.html", "css/app.css"}, paths, "only the folder's files, not a lookalike folder's")

	rec = call(h, "GET", base+"/files/CSS/app.css", "", cookie)
	require.Equal(t, http.StatusOK, rec.Code, "folder segments match without case, as the gallery's")
	require.Equal(t, "h1{}", rec.Body.String())
	require.Equal(t, "sandbox; default-src 'none'", rec.Header().Get("Content-Security-Policy"))
	require.Contains(t, rec.Header().Get("Content-Disposition"), "attachment")
	require.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	require.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))
	require.Equal(t, "same-origin", rec.Header().Get("Cross-Origin-Resource-Policy"), "no other origin may load it")

	// The router cleans `..` away before the handler; these reach the handler and are refused there.
	for _, p := range []string{"css/%5C..%5C..%5Cother%5Csecret.txt", "css/%00/secret.txt"} {
		rec = call(h, "GET", base+"/files/"+p, "", cookie)
		require.Equal(t, http.StatusBadRequest, rec.Code, p)
	}
	for _, p := range []string{"../other/secret.txt", "css/../../other/secret.txt", "%2e%2e/other/secret.txt", "..%2fother%2fsecret.txt"} {
		rec = call(h, "GET", base+"/files/"+p, "", cookie)
		require.NotEqual(t, http.StatusOK, rec.Code, p)
		require.NotContains(t, rec.Body.String(), "secret", p)
	}
	require.Equal(t, http.StatusNotFound, call(h, "GET", base+"/files/secret.txt", "", cookie).Code)

	// A file whose stored bytes are gone is no longer available, not an empty file.
	size := int64(10)
	s.files[1].SizeBytes = &size
	s.files[1].S3Key = "gone"
	rec = call(h, "GET", base+"/files/css/app.css", "", cookie)
	require.Equal(t, http.StatusNotFound, rec.Code)
}

// Moving a shared page up a folder doesn't widen what the link serves; moving it deeper narrows it.
func TestSharedWebApp_NeverServesPastTheFolderItWasSharedFrom(t *testing.T) {
	s, h := setup(t)
	s.passcode = ""
	base := "/api/shared/" + testKey

	s.files[0].Folder = "" // to the top level: a single file now, never the gallery
	require.Equal(t, http.StatusNotFound, call(h, "GET", base+"/files", "").Code)

	s.files[0].Folder = "si" // up and out of site
	s.files = append(s.files, models.FileAttachment{ID: uuid.New(), Folder: "si", Name: "private.txt", S3Key: "si/private.txt"})
	s.shared = &s.files[0]
	rec := call(h, "GET", base+"/files", "")
	require.Equal(t, http.StatusGone, rec.Code)
	require.Contains(t, rec.Body.String(), "no longer in the folder it was shared from")
	require.Equal(t, http.StatusGone, call(h, "GET", base+"/files/private.txt", "").Code)

	s.files[0].Folder = "site/css" // deeper: served from there
	rec = call(h, "GET", base+"/files", "")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"app.css"`)
	require.NotContains(t, rec.Body.String(), "secret")
}

// A link made for a single file (no folder it was shared from) never serves a project, though its
// file is now a page in a folder: moved there from the top level, or renamed from notes.txt.
func TestSharedFile_ASingleFileLinkNeverBecomesAWebApp(t *testing.T) {
	s, h := setup(t)
	s.passcode = ""
	s.root = ""
	base := "/api/shared/" + testKey
	rec := call(h, "GET", base, "")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"web_app":false`)
	require.Equal(t, http.StatusNotFound, call(h, "GET", base+"/files", "").Code)
	require.Equal(t, http.StatusNotFound, call(h, "GET", base+"/files/css/app.css", "").Code)
	rec = call(h, "GET", base+"/content", "")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "<h1>hi</h1>", rec.Body.String(), "the file itself is still shared")
}

// deadlineRecorder records whether a handler changed its write deadline.
type deadlineRecorder struct {
	*httptest.ResponseRecorder
	changed bool
}

func (d *deadlineRecorder) SetWriteDeadline(time.Time) error { d.changed = true; return nil }

// A share is open to anyone with its link, so its files keep the server's own time limit.
func TestSharedFile_KeepsTheServersTimeLimit(t *testing.T) {
	s, h := setup(t)
	s.passcode = ""
	rec := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/shared/"+testKey+"/content", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	require.False(t, rec.changed)
}

// A new passcode (regenerated, or turned off and on again) starts a new generation: a cookie from
// before it no longer opens the share.
func TestShared_ACookieFromAnEarlierPasscodeIsLocked(t *testing.T) {
	s, h := setup(t)
	base := "/api/shared/" + testKey
	rec := call(h, "POST", base+"/unlock", `{"passcode":"Abc123Def456"}`)
	require.Equal(t, http.StatusNoContent, rec.Code)
	cookie := rec.Result().Cookies()[0]
	require.Equal(t, http.StatusOK, call(h, "GET", base, "", cookie).Code)
	s.gen = 2
	rec = call(h, "GET", base, "", cookie)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
	require.JSONEq(t, `{"locked":true}`, rec.Body.String())
	require.Equal(t, http.StatusUnauthorized, call(h, "GET", base+"/files/index.html", "", cookie).Code)
}

// A banned address is refused even with the right passcode, and told when to try again.
func TestUnlock_ABannedAddressWaitsEvenWithTheRightPasscode(t *testing.T) {
	_, h := setup(t)
	base := "/api/shared/" + testKey
	for i := 0; i < failuresBeforeBan; i++ {
		call(h, "POST", base+"/unlock", `{"passcode":"wrong"}`)
	}
	rec := call(h, "POST", base+"/unlock", `{"passcode":"Abc123Def456"}`)
	require.Equal(t, http.StatusTooManyRequests, rec.Code)
	require.NotEmpty(t, rec.Header().Get("Retry-After"))
	require.Empty(t, rec.Result().Cookies(), "no session for a banned address")
}

// A passcode the server can't decrypt (its key rotated) is the server's failure: the try isn't
// counted against the visitor.
func TestUnlock_APasscodeThatCannotBeReadIsNotAWrongGuess(t *testing.T) {
	s, h := setup(t)
	base := "/api/shared/" + testKey
	s.sealed = errors.New("cipher: message authentication failed")
	for i := 0; i < failuresBeforeBan+2; i++ {
		require.Equal(t, http.StatusInternalServerError, call(h, "POST", base+"/unlock", `{"passcode":"Abc123Def456"}`).Code)
	}
	s.sealed = nil
	rec := call(h, "POST", base+"/unlock", `{"passcode":"wrong"}`)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
	require.Contains(t, rec.Body.String(), `"attempts_left":4`, "none of the failed reads counted")
}

func TestSharedFile_SingleFileShareHasNoProject(t *testing.T) {
	s, h := setup(t)
	s.files[0].Folder = "" // the page moved to the top level: a single file now
	s.passcode = ""
	base := "/api/shared/" + testKey
	rec := call(h, "GET", base, "")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"web_app":false`)
	require.Equal(t, http.StatusNotFound, call(h, "GET", base+"/files", "").Code)
	require.Equal(t, http.StatusNotFound, call(h, "GET", "/api/shared/BBBBBBBBBBBBBBBBBBBBBB", "").Code)
}

func TestUnlock_BansAnAddressAfterFiveWrongPasscodes(t *testing.T) {
	s, h := setup(t)
	base := "/api/shared/" + testKey
	for i := 0; i < 4; i++ {
		require.Equal(t, http.StatusUnauthorized, call(h, "POST", base+"/unlock", `{"passcode":"nope"}`).Code)
	}
	rec := call(h, "POST", base+"/unlock", `{"passcode":"nope"}`)
	require.Equal(t, http.StatusTooManyRequests, rec.Code)
	require.Equal(t, "3600", rec.Header().Get("Retry-After"))
	// Banned: even the right passcode is refused, the same way.
	rec = call(h, "POST", base+"/unlock", `{"passcode":"Abc123Def456"}`)
	require.Equal(t, http.StatusTooManyRequests, rec.Code)
	require.Empty(t, rec.Result().Cookies())

	// A new passcode signs out whoever unlocked before.
	s.memGate = memGate{}
	rec = call(h, "POST", base+"/unlock", `{"passcode":"Abc123Def456"}`)
	cookie := rec.Result().Cookies()[0]
	require.Equal(t, http.StatusOK, call(h, "GET", base, "", cookie).Code)
	s.gen++
	require.Equal(t, http.StatusUnauthorized, call(h, "GET", base, "", cookie).Code)
}

func TestUnlock_TakesOnlyTheShareSitesOwnRequests(t *testing.T) {
	s, h := setup(t)
	unlock := func(contentType, site string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/shared/"+testKey+"/unlock", bytes.NewBufferString(`{"passcode":"nope"}`))
		req.RemoteAddr = "203.0.113.7:1234"
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	// What a page of another site can send without a preflight is refused before it counts.
	require.Equal(t, http.StatusForbidden, unlock("text/plain", ""))
	require.Equal(t, http.StatusForbidden, unlock("", ""))
	require.Equal(t, http.StatusForbidden, unlock("application/json", "cross-site"))
	require.Equal(t, http.StatusForbidden, unlock("application/json", "same-site"))
	require.Empty(t, s.attempts, "none of them was a try")
	require.Equal(t, http.StatusUnauthorized, unlock("application/json; charset=utf-8", "same-origin"))
}

func TestGetShareLink_SaysWhatSharingShares_BeforeTheFileIsShared(t *testing.T) {
	s, _ := setup(t)
	h := NewHandler(s, func() storage.FileStore { return memFiles{} }, zap.NewNop(), Config{Secret: "x"})
	r := mux.NewRouter()
	h.RegisterRoutes(r)
	req := httptest.NewRequest(http.MethodGet, "/share-links/files/"+uuid.NewString(), nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, s.owner))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.JSONEq(t, `{"scope":{"file_name":"index.html","web_app":true,"folder":"site"},"link":null}`, rec.Body.String())
}
