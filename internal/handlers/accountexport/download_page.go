package accountexport

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"html/template"
	"net/http"
	"net/url"
	"path"

	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
)

// downloadPageCSS is the page's only stylesheet. Its colours are the app's theme tokens
// (web/app/src/styles/themes.scss), copied because the page loads nothing else.
const downloadPageCSS = `
:root{color-scheme:light dark;--bg:#F3F4F6;--card:#FFFFFF;--border:#D1D5DB;--text:#111827;--soft:#4B5563}
@media (prefers-color-scheme:dark){:root{--bg:#111827;--card:#1F2937;--border:#374151;--text:#F9FAFB;--soft:#9CA3AF}}
*{box-sizing:border-box}
body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;padding:1rem;background:var(--bg);color:var(--text);font:1rem/1.5 system-ui,-apple-system,"Segoe UI",Roboto,sans-serif}
main{width:100%;max-width:30rem;padding:1.5rem;background:var(--card);border:1px solid var(--border);border-radius:.75rem}
h1{margin:0 0 .5rem;font-size:1.5rem;line-height:1.25}
p{margin:0 0 1rem}
.file{color:var(--soft);font-size:.875rem;overflow-wrap:anywhere}
.button{display:block;padding:.75rem 1.25rem;border-radius:.5rem;background:#A5A1FF;color:#111827;font-weight:600;text-align:center;text-decoration:none}
.button:hover{text-decoration:underline}
.button:focus-visible{outline:3px solid var(--text);outline-offset:2px}
.tip{margin:1rem 0 0;color:var(--soft)}
`

// downloadPage starts the download from a hidden frame, not a redirect or a script: it works with
// JavaScript off, and when a blocker stops the frame the page and its button are still there. The
// file's address is relative, so it holds whatever path a proxy serves the API under.
var downloadPage = template.Must(template.New("export-download").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex">
<title>Your export is ready</title>
<style>{{.CSS}}</style>
</head>
<body>
<main>
<h1>Your export is ready</h1>
<p>The download should start by itself. If it doesn't, use the button.</p>
<p class="file">{{.Name}}</p>
<a class="button" href="{{.FileURL}}">Download</a>
<p class="tip">Still nothing? Turn off any ad blocker or browser shield for this page and reload it, or open the link in another browser.</p>
</main>
<iframe hidden title="Download" src="{{.FileURL}}"></iframe>
</body>
</html>
`))

// downloadPageCSSHash is how the page's Content-Security-Policy allows its one style element.
var downloadPageCSSHash = func() string {
	sum := sha256.Sum256([]byte(downloadPageCSS))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}()

// ExportDownloadPage is where an emailed export link lands: a page that starts the download and
// offers a button for it. The link used to redirect straight to file storage, so a browser that
// blocked the jump showed a blank tab. Loading the page alone downloads and records nothing; that
// happens at the file address (DownloadExport), which the page's frame and button open.
func (h *Handler) ExportDownloadPage(w http.ResponseWriter, r *http.Request) {
	dl, ok := h.resolveExportDownload(w, r)
	if !ok {
		return
	}
	var page bytes.Buffer
	err := downloadPage.Execute(&page, struct {
		CSS     template.CSS
		Name    string
		FileURL string
	}{template.CSS(downloadPageCSS), path.Base(dl.key), dl.token + exportFileSuffix})
	if err != nil {
		h.logger.Error("export download: page render failed", zap.Error(err))
		downloadMessage(w, http.StatusServiceUnavailable, msgDownloadFailed)
		return
	}
	w.Header().Set("Content-Security-Policy", downloadPageCSP(dl.target))
	handlerutils.RespondWithHTML(w, h.logger, http.StatusOK, page.String())
}

// downloadPageCSP allows the page its own style and a frame that opens the file: this server, and
// the storage origin it redirects to (frame-src applies to redirects too). Nothing else loads.
func downloadPageCSP(target *url.URL) string {
	frames := "'self'"
	if target.Scheme != "file" {
		frames += " " + target.Scheme + "://" + target.Host
	}
	return "default-src 'none'; style-src " + downloadPageCSSHash + "; frame-src " + frames +
		"; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
}
