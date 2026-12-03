package accountexport

import (
	"archive/zip"
	"bufio"
	"compress/flate"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/exporter"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
)

// The files export streams every stored file into one or more ZIP parts. Memory is bounded by
// construction, whatever the account's size:
//   - each object is read from the store as a stream (storage.OpenStream) through one reused copy
//     buffer, never loaded whole;
//   - the ZIP is written into a pipe that storage.UploadStream reads as an S3 multipart upload
//     (pipedUpload), which holds one 8 MiB part at a time;
//   - already-compressed media is stored, not deflated, and text is deflated at BestSpeed through
//     pooled compressors;
//   - each part's manifest is spooled to a temp file as files are added and copied into the
//     archive when the part closes, so no per-file list grows in memory;
//   - file rows come from the datastore a small page at a time.
// What does grow is per-category and per-storage-area counters, a fixed handful.

const (
	// filesExportPartMaxBytes is where the export starts a new part: a part is closed before a file
	// that would take it past this size (a single larger file gets a part of its own). 2 GiB keeps
	// each download a size browsers and unzip tools handle well.
	filesExportPartMaxBytes = 2 << 30
	// filesExportMaxParts caps the export at about 50 GiB. A larger account fails with a clear
	// message rather than running for hours on a small API task.
	filesExportMaxParts = 25
	// filesExportCopyBuffer is the one buffer each object is copied through.
	filesExportCopyBuffer = 256 << 10
	// filesExportOpenAttempts retries opening an object on a transient store error.
	filesExportOpenAttempts = 3
)

// filesExportRetryBackoff is the first retry's delay; later ones grow quadratically. A var so
// tests can shorten it.
var filesExportRetryBackoff = 250 * time.Millisecond

// filesExportSource is the data the files export reads. *datastore.Datastore satisfies it.
type filesExportSource interface {
	ForEachExportFile(ctx context.Context, userID uuid.UUID, fn func(models.FileAttachment) error) error
}

// filesArchiveLimits bounds the archive; tests shrink them.
type filesArchiveLimits struct {
	partMaxBytes int64
	maxParts     int
}

var defaultFilesArchiveLimits = filesArchiveLimits{partMaxBytes: filesExportPartMaxBytes, maxParts: filesExportMaxParts}

// errFilesExportTooLarge fails an export that would need more than maxParts parts.
var errFilesExportTooLarge = errors.New("files export is larger than the export limit")

// filesArchivePart is one uploaded part.
type filesArchivePart struct {
	Number int
	Key    string
	Size   int64
	Files  int
}

// filesArchiveProgress is reported after every file.
type filesArchiveProgress struct {
	Files   int
	Missing int
	Parts   int
	Bytes   int64
}

// filesArchiver builds one files export. Use it once.
type filesArchiver struct {
	store      storage.FileStore
	src        filesExportSource
	logger     *zap.Logger
	limits     filesArchiveLimits
	userID     uuid.UUID
	account    exporter.ManifestAccount
	exportedAt time.Time
	// keyFor is the object key of part n (1-based).
	keyFor func(part int) string
	// onProgress, when set, is called after every file; the caller throttles what it does with it.
	onProgress func(filesArchiveProgress)
	// tempDir holds the manifest spool files ("" for the OS default).
	tempDir string

	buf        []byte
	cur        *archivePart
	parts      []filesArchivePart
	summary    exporter.FilesExportSummary
	tally      *exporter.StorageTally
	listed     bool
	userPrefix string
	// hasher and sumBuf checksum each file as it is copied; reused across files.
	hasher hash.Hash
	sumBuf [sha256.Size]byte
	// runCtx is run's context, for addFile (which the datastore calls without one).
	runCtx context.Context
	// uploadFailure is set when a part's upload failed while rolling to the next part, so run
	// reports it as the upload failure it is.
	uploadFailure error
}

// archivePart is the part being written.
type archivePart struct {
	number  int
	key     string
	up      *pipedUpload
	zw      *zip.Writer
	spool   *os.File
	spoolW  *bufio.Writer
	entries int // manifest entries (files and missing rows)
	files   int // files whose bytes are in the part
}

// run builds and uploads every part. On success it returns the parts and the export summary. On
// failure the parts already uploaded are deleted (best effort) and buildErr or uploadErr says which
// side failed.
func (a *filesArchiver) run(ctx context.Context) (parts []filesArchivePart, summary exporter.FilesExportSummary, buildErr, uploadErr error) {
	a.runCtx = ctx
	a.buf = make([]byte, filesExportCopyBuffer)
	a.hasher = sha256.New()
	a.tally = exporter.NewStorageTally()
	a.userPrefix = storage.UserObjectPrefix(a.userID)
	a.summary = exporter.FilesExportSummary{ByCategory: map[string]exporter.CategoryTally{}, NotIncluded: exporter.FilesNotIncluded}
	if a.limits.partMaxBytes <= 0 {
		a.limits = defaultFilesArchiveLimits
	}

	defer func() {
		// A panic or an error leaves the current part unfinished: end its upload (which aborts it)
		// and drop the spool, then remove the parts already uploaded so no partial export lingers.
		v := recover()
		if a.cur != nil {
			a.cur.up.abort()
			a.cur.closeSpool()
			a.cur = nil
		}
		if v != nil || buildErr != nil || uploadErr != nil {
			a.deleteParts(ctx)
		}
		if v != nil {
			panic(v)
		}
	}()

	a.walkStorage(ctx)
	if err := a.openPart(); err != nil {
		return nil, exporter.FilesExportSummary{}, err, nil
	}
	if err := a.src.ForEachExportFile(ctx, a.userID, a.addFile); err != nil {
		if a.uploadFailure != nil {
			return nil, exporter.FilesExportSummary{}, nil, a.uploadFailure
		}
		if b, u := a.failPart(err); u != nil {
			return nil, exporter.FilesExportSummary{}, nil, u
		} else if b != nil {
			return nil, exporter.FilesExportSummary{}, fmt.Errorf("files: %w", b), nil
		}
		return nil, exporter.FilesExportSummary{}, err, nil
	}
	if b, u := a.finishPart(true); b != nil || u != nil {
		return nil, exporter.FilesExportSummary{}, b, u
	}
	return a.parts, a.summary, nil, nil
}

// walkStorage tallies what the store holds under the user's prefix, for the summary. It never fails
// the export: a store that cannot list (or a listing error) just leaves the stored columns out.
func (a *filesArchiver) walkStorage(ctx context.Context) {
	err := storage.WalkObjects(ctx, a.store, a.userPrefix, func(o storage.ObjectInfo) error {
		a.tally.AddStored(exporter.StorageAreaOf(a.userPrefix, o.Key), o.Size)
		return nil
	})
	switch {
	case err == nil:
		a.listed = true
	case errors.Is(err, storage.ErrWalkUnsupported):
	default:
		// Non-fatal by design: the listing only feeds the summary's stored-vs-exported counts, and
		// the files themselves come from the file rows.
		a.logger.Warn("files export: storage listing failed; continuing without the summary's stored totals", zap.Error(err))
		a.tally = exporter.NewStorageTally()
	}
}

// addFile streams one file row's object into the current part (rolling to a new part first when
// it would not fit) and records it in the part's manifest.
func (a *filesArchiver) addFile(f models.FileAttachment) error {
	ctx := a.ctxOrBackground()
	if err := ctx.Err(); err != nil {
		return err
	}
	category := exporter.FileExportCategoryOf(f)
	entry := manifestEntryOf(f, category)

	rc, size, key, err := a.openObject(ctx, f)
	if err != nil {
		return fmt.Errorf("open %s: %w", f.ID, err)
	}
	if rc == nil {
		entry.Status = exporter.FileEntryMissing
		a.summary.Missing++
		a.report()
		return a.cur.writeEntry(entry)
	}
	defer rc.Close()

	planned := size
	if planned < 0 && f.SizeBytes != nil {
		planned = *f.SizeBytes
	}
	// The zip writer buffers a little; flush it so the upload's count is the part's true size.
	if err := a.cur.zw.Flush(); err != nil {
		return err
	}
	if a.cur.files > 0 && planned > 0 && a.cur.up.Size()+planned > a.limits.partMaxBytes {
		if b, u := a.finishPart(false); b != nil || u != nil {
			if u != nil {
				a.uploadFailure = u
				return u
			}
			return b
		}
		if err := a.openPart(); err != nil {
			return err
		}
	}

	entry.Path = exporter.FileExportPath(f, category)
	method := zip.Store
	if exporter.ShouldDeflate(f.FileType, f.Name) {
		method = zip.Deflate
	}
	modified := f.CreatedAt
	if f.UpdatedAt != nil {
		modified = *f.UpdatedAt
	}
	w, err := a.cur.zw.CreateHeader(&zip.FileHeader{Name: entry.Path, Method: method, Modified: modified.UTC()})
	if err != nil {
		return err
	}
	// The copy also hashes what it archives, so every entry carries a checksum (the row's own
	// content_sha256 is only set by content edits). The wrappers hide WriterTo/ReaderFrom so the
	// copy always goes through a.buf.
	a.hasher.Reset()
	n, err := io.CopyBuffer(io.MultiWriter(w, a.hasher), readerOnly{rc}, a.buf)
	if err != nil {
		return fmt.Errorf("copy %s: %w", f.ID, err)
	}
	// A short read is a truncated object (the store reported one size and delivered less);
	// archiving it would silently ship a corrupt file, so the export fails instead.
	if size >= 0 && n != size {
		return fmt.Errorf("copy %s: read %d of %d bytes", f.ID, n, size)
	}

	entry.Status = exporter.FileEntryIncluded
	entry.SizeBytes = n
	entry.SHA256 = hex.EncodeToString(a.hasher.Sum(a.sumBuf[:0]))
	a.cur.files++
	a.summary.Files++
	a.summary.Bytes += n
	t := a.summary.ByCategory[category]
	t.Files++
	t.Bytes += n
	a.summary.ByCategory[category] = t
	a.tally.AddExported(exporter.StorageAreaOf(a.userPrefix, key), n)
	a.report()
	return a.cur.writeEntry(entry)
}

// ctxOrBackground is the run's context.
func (a *filesArchiver) ctxOrBackground() context.Context {
	if a.runCtx != nil {
		return a.runCtx
	}
	return context.Background()
}

func (a *filesArchiver) report() {
	if a.onProgress != nil {
		a.onProgress(filesArchiveProgress{Files: a.summary.Files, Missing: a.summary.Missing, Parts: len(a.parts) + 1, Bytes: a.summary.Bytes})
	}
}

// openObject opens the file's stored object: its s3_key, else (rows stored before keys were
// recorded) the key derived from the row, as storage.ReadAttachment resolves it. A transient error
// is retried. A nil reader with a nil error means no object exists.
func (a *filesArchiver) openObject(ctx context.Context, f models.FileAttachment) (io.ReadCloser, int64, string, error) {
	keys := make([]string, 0, 2)
	if k := strings.TrimSpace(f.S3Key); k != "" {
		keys = append(keys, k)
	}
	if derived := storage.FileKeyForAttachment(a.userID, f.ID, f.Name, f.FileType, f.ChatID, f.PersonalityID); len(keys) == 0 || keys[0] != derived {
		keys = append(keys, derived)
	}
	for _, key := range keys {
		var lastErr error
		for attempt := 1; attempt <= filesExportOpenAttempts; attempt++ {
			rc, size, err := storage.OpenStream(ctx, a.store, key)
			if err == nil {
				if rc != nil {
					return rc, size, key, nil
				}
				lastErr = nil
				break // missing: try the next candidate key
			}
			lastErr = err
			if ctx.Err() != nil {
				return nil, 0, "", ctx.Err()
			}
			select {
			case <-ctx.Done():
				return nil, 0, "", ctx.Err()
			case <-time.After(time.Duration(attempt*attempt) * filesExportRetryBackoff):
			}
		}
		if lastErr != nil {
			return nil, 0, "", lastErr
		}
	}
	return nil, 0, "", nil
}

// openPart starts the next part's upload and manifest spool.
func (a *filesArchiver) openPart() error {
	number := len(a.parts) + 1
	if number > a.limits.maxParts {
		return errFilesExportTooLarge
	}
	spool, err := os.CreateTemp(a.tempDir, "files-export-manifest-*.json")
	if err != nil {
		return fmt.Errorf("manifest spool: %w", err)
	}
	key := a.keyFor(number)
	up := startPipedUpload(a.ctxOrBackground(), a.store, key, "application/zip")
	zw := zip.NewWriter(up)
	zw.RegisterCompressor(zip.Deflate, newFastDeflater)
	a.cur = &archivePart{number: number, key: key, up: up, zw: zw, spool: spool, spoolW: bufio.NewWriterSize(spool, 32<<10)}
	return nil
}

// finishPart writes the part's manifest, closes its archive and waits for its upload.
func (a *filesArchiver) finishPart(last bool) (buildErr, uploadErr error) {
	p := a.cur
	if err := a.writeManifest(p, last); err != nil {
		return a.failPart(err)
	}
	if err := p.zw.Close(); err != nil {
		return a.failPart(fmt.Errorf("finalize zip: %w", err))
	}
	buildErr, uploadErr = p.up.finish(nil)
	p.closeSpool()
	a.cur = nil
	if buildErr != nil || uploadErr != nil {
		return buildErr, uploadErr
	}
	a.parts = append(a.parts, filesArchivePart{Number: p.number, Key: p.key, Size: p.up.Size(), Files: p.files})
	a.summary.Parts = len(a.parts)
	return nil, nil
}

// failPart ends the current part's upload with err (aborting it) and reports which side failed.
func (a *filesArchiver) failPart(err error) (buildErr, uploadErr error) {
	p := a.cur
	if p == nil {
		return err, nil
	}
	a.cur = nil
	buildErr, uploadErr = p.up.finish(err)
	p.closeSpool()
	return buildErr, uploadErr
}

// writeManifest writes manifest.json into p: the header, the spooled entries as "files", and, in
// the last part, the export summary.
func (a *filesArchiver) writeManifest(p *archivePart, last bool) error {
	if err := p.spoolW.Flush(); err != nil {
		return fmt.Errorf("manifest spool: %w", err)
	}
	if _, err := p.spool.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("manifest spool: %w", err)
	}
	header, err := json.Marshal(exporter.FilesManifestHeader{
		SchemaVersion: exporter.SchemaVersion,
		Kind:          exporter.FilesExportKind,
		ExportedAt:    a.exportedAt,
		Account:       a.account,
		Part:          p.number,
		LastPart:      last,
		Note:          exporter.FilesExportNote,
	})
	if err != nil {
		return err
	}
	w, err := p.zw.CreateHeader(&zip.FileHeader{Name: "manifest.json", Method: zip.Deflate, Modified: a.exportedAt})
	if err != nil {
		return err
	}
	// header is a JSON object: reopen it to append the file list (and summary).
	if _, err := w.Write(header[:len(header)-1]); err != nil {
		return err
	}
	if _, err := io.WriteString(w, `,"files":[`); err != nil {
		return err
	}
	if _, err := io.CopyBuffer(writerOnly{w}, readerOnly{p.spool}, a.buf); err != nil {
		return err
	}
	if _, err := io.WriteString(w, "]"); err != nil {
		return err
	}
	if last {
		s := a.summary
		s.Parts = len(a.parts) + 1
		s.Storage = a.tally.Summary(a.listed)
		b, err := json.Marshal(s)
		if err != nil {
			return err
		}
		if _, err := io.WriteString(w, `,"summary":`); err != nil {
			return err
		}
		if _, err := w.Write(b); err != nil {
			return err
		}
	}
	_, err = io.WriteString(w, "}\n")
	return err
}

// deleteParts removes the parts uploaded so far (a failed export leaves nothing behind; the bucket
// lifecycle rule is the backstop).
func (a *filesArchiver) deleteParts(ctx context.Context) {
	if ctx.Err() != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
	}
	for _, p := range a.parts {
		if err := a.store.DeleteFile(ctx, p.Key); err != nil {
			a.logger.Warn("files export: failed to remove part after failure", zap.String("key", p.Key), zap.Error(err))
		}
	}
	a.parts = nil
}

// writeEntry appends one manifest entry to the part's spool, comma-separated so the spool is the
// body of a JSON array.
func (p *archivePart) writeEntry(e exporter.FilesManifestEntry) error {
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if p.entries > 0 {
		if err := p.spoolW.WriteByte(','); err != nil {
			return err
		}
	}
	if _, err := p.spoolW.Write(b); err != nil {
		return err
	}
	p.entries++
	return nil
}

func (p *archivePart) closeSpool() {
	if p.spool == nil {
		return
	}
	name := p.spool.Name()
	_ = p.spool.Close()
	_ = os.Remove(name)
	p.spool = nil
}

// manifestEntryOf projects a file row into its manifest entry (status and path are set by the
// caller).
func manifestEntryOf(f models.FileAttachment, category string) exporter.FilesManifestEntry {
	origin := string(f.Origin)
	if origin == "" {
		origin = string(models.FileOriginUser)
	}
	e := exporter.FilesManifestEntry{
		ID:            f.ID.String(),
		Name:          f.Name,
		MimeType:      f.FileType,
		Category:      category,
		Origin:        origin,
		Source:        string(f.Source),
		Folder:        f.Folder,
		Description:   f.Description,
		ChatID:        f.ChatID,
		PersonalityID: f.PersonalityID,
		SkillID:       f.SkillID,
		CreatedAt:     f.CreatedAt,
		UpdatedAt:     f.UpdatedAt,
	}
	if f.SizeBytes != nil {
		e.SizeBytes = *f.SizeBytes
	}
	// An agent file is not on a message, but it was written in a conversation: name that one, so
	// the file can still be found by chat.
	if e.ChatID == nil && f.CreatedByChatID != nil && *f.CreatedByChatID != uuid.Nil {
		e.ChatID = f.CreatedByChatID
	}
	return e
}

// writerOnly and readerOnly hide io.ReaderFrom / io.WriterTo so io.CopyBuffer uses the given
// buffer instead of an implementation's own (an *os.File's WriteTo allocates one per call).
type writerOnly struct{ io.Writer }
type readerOnly struct{ io.Reader }

// fastFlatePool reuses BestSpeed compressors across entries; each holds about a megabyte of state.
var fastFlatePool sync.Pool

// newFastDeflater is the archive's Deflate compressor: BestSpeed (CPU is the scarce resource on
// the API tasks) from a pool, as archive/zip pools its own default compressors.
func newFastDeflater(w io.Writer) (io.WriteCloser, error) {
	if fw, ok := fastFlatePool.Get().(*flate.Writer); ok {
		fw.Reset(w)
		return &pooledFlateWriter{fw: fw}, nil
	}
	fw, err := flate.NewWriter(w, flate.BestSpeed)
	if err != nil {
		return nil, err
	}
	return &pooledFlateWriter{fw: fw}, nil
}

type pooledFlateWriter struct {
	fw *flate.Writer
}

func (w *pooledFlateWriter) Write(p []byte) (int, error) {
	if w.fw == nil {
		return 0, errors.New("write to closed compressor")
	}
	return w.fw.Write(p)
}

func (w *pooledFlateWriter) Close() error {
	if w.fw == nil {
		return errors.New("compressor already closed")
	}
	err := w.fw.Close()
	if err == nil {
		// A compressor whose Close failed is dropped rather than reused.
		fastFlatePool.Put(w.fw)
	}
	w.fw = nil
	return err
}
