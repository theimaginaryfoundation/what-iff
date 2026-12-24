package accountexport

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/exportlink"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
)

// downloadRedirectTTL is how long the presigned URL behind an emailed link lives. The redirect is
// followed at once, so a few minutes is plenty, and it is always well inside the lifetime of the
// task-role credentials that sign it (the reason the email no longer carries a presigned URL).
const downloadRedirectTTL = 15 * time.Minute

// exportFileSuffix, after a download link, is the address of the file itself.
const exportFileSuffix = "/file"

// UseDownloadLinks makes the export emails carry links to this API (GET
// /api/export-download/{token}) instead of presigned URLs. Called at server setup when the
// deployment has a public API URL; without it, exports email presigned URLs as before.
func (h *Handler) UseDownloadLinks(s *exportlink.Signer) {
	h.links = s
}

// RegisterPublicRoutes adds the routes that need no sign-in: the emailed export download link and
// the file it leads to. The signed token in the path is the only credential of both.
func (h *Handler) RegisterPublicRoutes(router *mux.Router) {
	link := strings.TrimSuffix(exportlink.RoutePrefix, "/") + "/{token}"
	router.HandleFunc(link, h.ExportDownloadPage).Methods("GET", "HEAD")
	router.HandleFunc(link+exportFileSuffix, h.DownloadExport).Methods("GET", "HEAD")
}

// presignBundle returns the download URL the email carries for the export object at key, and
// when it expires: a signed link to ExportDownloadPage when download links are on, else a presigned
// object URL.
func (h *Handler) presignBundle(ctx context.Context, key string) (string, time.Time, error) {
	expires := time.Now().Add(presignTTL)
	if h.links != nil {
		link, err := h.links.Link(key, expires)
		return link, expires, err
	}
	signer, ok := h.fileStore.(storage.Presigner)
	if !ok {
		return "", time.Time{}, errors.New("file store does not support presigned URLs")
	}
	u, err := signer.PresignGetObject(ctx, key, presignTTL)
	if err != nil {
		return "", time.Time{}, err
	}
	return u, expires, nil
}

// Messages for someone opening an emailed link. Plain text: they arrive in a browser tab.
const (
	msgDownloadInvalid = "This download link is not valid. Use the link from your most recent export email."
	msgDownloadExpired = "This download link has expired. Request a new export from Import & Export in the app."
	msgDownloadGone    = "This export is no longer available. Request a new export from Import & Export in the app."
	msgDownloadFailed  = "The download could not be started. Please try again in a moment."
)

// exportDownload is a checked download link: the export it names and where its bytes are.
type exportDownload struct {
	token  string
	key    string
	userID uuid.UUID
	// location is a freshly presigned storage URL, or a file:// path on a local store; target is
	// the same, parsed.
	location string
	target   *url.URL
}

// resolveExportDownload checks the request's token and finds the export behind it. When the link
// cannot be used it answers the request itself and returns false.
func (h *Handler) resolveExportDownload(w http.ResponseWriter, r *http.Request) (exportDownload, bool) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Robots-Tag", "noindex")
	refuse := func(status int, msg string) (exportDownload, bool) {
		downloadMessage(w, status, msg)
		return exportDownload{}, false
	}
	if h.links == nil {
		return refuse(http.StatusNotFound, msgDownloadInvalid)
	}
	token := mux.Vars(r)["token"]
	key, err := h.links.Verify(token)
	if errors.Is(err, exportlink.ErrExpired) {
		return refuse(http.StatusGone, msgDownloadExpired)
	}
	userID, ok := exportOwner(key)
	if err != nil || !ok {
		return refuse(http.StatusNotFound, msgDownloadInvalid)
	}

	ctx := r.Context()
	if exists, known := h.exportExists(ctx, key); known && !exists {
		return refuse(http.StatusGone, msgDownloadGone)
	}
	signer, ok := h.fileStore.(storage.Presigner)
	if !ok {
		return refuse(http.StatusNotFound, msgDownloadGone)
	}
	location, err := signer.PresignGetObject(ctx, key, downloadRedirectTTL)
	if err != nil {
		h.logger.Error("export download: presign failed", zap.String("user_id", userID.String()), zap.Error(err))
		return refuse(http.StatusServiceUnavailable, msgDownloadFailed)
	}
	target, err := url.Parse(location)
	if err != nil {
		// Not the error: it quotes the URL, which is a credential.
		h.logger.Error("export download: unusable presigned URL", zap.String("user_id", userID.String()))
		return refuse(http.StatusServiceUnavailable, msgDownloadFailed)
	}
	switch target.Scheme {
	case "https", "http", "file":
	default:
		h.logger.Error("export download: unsupported presigned URL scheme", zap.String("scheme", target.Scheme))
		return refuse(http.StatusServiceUnavailable, msgDownloadFailed)
	}
	return exportDownload{token: token, key: key, userID: userID, location: location, target: target}, true
}

// DownloadExport serves the file behind an emailed export link: it checks the token, then redirects
// to a freshly presigned URL for the object (S3), or serves the file itself when the store's
// "presigned" URL is a local file:// path (self-hosted installs), so the logged link works there too.
func (h *Handler) DownloadExport(w http.ResponseWriter, r *http.Request) {
	dl, ok := h.resolveExportDownload(w, r)
	if !ok {
		return
	}
	if h.auditor != nil && r.Method == http.MethodGet && r.Header.Get("Range") == "" {
		h.auditor.AuditAccountExport(r.Context(), dl.userID, "downloaded", "export download link used", map[string]any{
			"file": path.Base(dl.key),
		})
	}
	if dl.target.Scheme == "file" {
		h.serveLocalExport(w, r, dl.target.Path, path.Base(dl.key))
		return
	}
	http.Redirect(w, r, dl.location, http.StatusFound)
}

// exportExists reports whether key is stored, when the store can list (known); a store that cannot
// is assumed to have it, and the redirect target answers for itself.
func (h *Handler) exportExists(ctx context.Context, key string) (exists, known bool) {
	lister, ok := h.fileStore.(storage.ObjectLister)
	if !ok {
		return false, false
	}
	objs, err := lister.ListObjects(ctx, key)
	if err != nil {
		h.logger.Warn("export download: existence check failed", zap.Error(err))
		return false, false
	}
	for _, o := range objs {
		if o.Key == key {
			return true, true
		}
	}
	return false, true
}

// serveLocalExport streams a local-store export (http.ServeContent: never loaded whole, and
// resumable with Range requests).
func (h *Handler) serveLocalExport(w http.ResponseWriter, r *http.Request, filePath, name string) {
	// A Windows path arrives as /C:/...; os.Open wants C:/...
	if len(filePath) > 2 && filePath[0] == '/' && filePath[2] == ':' {
		filePath = filePath[1:]
	}
	f, err := os.Open(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			downloadMessage(w, http.StatusGone, msgDownloadGone)
			return
		}
		h.logger.Error("export download: open local export failed", zap.Error(err))
		downloadMessage(w, http.StatusServiceUnavailable, msgDownloadFailed)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		downloadMessage(w, http.StatusServiceUnavailable, msgDownloadFailed)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	handlerutils.AllowSlowDownload(w, h.logger, fi.Size())
	http.ServeContent(w, r, name, fi.ModTime(), f)
}

// exportOwner checks key is an export object (exports/{userID}/{name}.zip, nothing else) and
// returns its owner. The signature already vouches for the key; this keeps a link from ever
// reaching outside the export area, whatever minted it.
func exportOwner(key string) (uuid.UUID, bool) {
	rest, ok := strings.CutPrefix(key, storage.ExportBundleRoot+"/")
	if !ok {
		return uuid.Nil, false
	}
	owner, name, ok := strings.Cut(rest, "/")
	if !ok || name == "" || strings.Contains(name, "/") || !strings.HasSuffix(name, ".zip") || strings.HasPrefix(name, ".") {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(owner)
	if err != nil {
		return uuid.Nil, false
	}
	return id, true
}

func downloadMessage(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(msg + "\n"))
}
