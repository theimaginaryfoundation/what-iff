package accountexport

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/exporter"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
)

// filesTestStore is an object store for the files export. Small objects live in memory; large
// ones are generated on the fly as they are read, so a test can stream far more than it ever
// allocates. It only streams: a whole-object DownloadFile or UploadFile fails the test.
type filesTestStore struct {
	t *testing.T

	mu        sync.Mutex
	objects   map[string][]byte
	generated map[string]int64
	// readFailAt makes reading an object fail after this many bytes.
	readFailAt map[string]int64
	// openFailures makes opening an object fail this many times before it succeeds.
	openFailures map[string]int
	// keepUploads keeps uploaded bytes (for reading the archive back); otherwise only sizes.
	keepUploads bool
	uploads     map[string][]byte
	uploadSizes map[string]int64
	// failUploadOf fails the upload of keys containing this substring after its first chunk.
	failUploadOf string
	deleted      []string
	opened       atomic.Int64
}

func newFilesTestStore(t *testing.T) *filesTestStore {
	return &filesTestStore{
		t: t, objects: map[string][]byte{}, generated: map[string]int64{}, readFailAt: map[string]int64{},
		openFailures: map[string]int{}, keepUploads: true, uploads: map[string][]byte{}, uploadSizes: map[string]int64{},
	}
}

func (s *filesTestStore) UploadFile(context.Context, string, []byte, string) error {
	s.t.Error("files export must stream its upload, not hand over a whole []byte")
	return errors.New("unexpected UploadFile")
}

func (s *filesTestStore) DownloadFile(_ context.Context, key string) ([]byte, error) {
	s.t.Errorf("files export must stream objects, not download %q whole", key)
	return nil, errors.New("unexpected DownloadFile")
}

func (s *filesTestStore) DeleteFile(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deleted = append(s.deleted, key)
	delete(s.uploads, key)
	delete(s.uploadSizes, key)
	return nil
}

// UploadStream reads in small chunks through one reused buffer, like a multipart upload would.
func (s *filesTestStore) UploadStream(_ context.Context, key string, r io.Reader, _ string) error {
	buf := make([]byte, 64<<10)
	var kept bytes.Buffer
	var n int64
	for {
		m, err := r.Read(buf)
		n += int64(m)
		if s.keepUploads {
			kept.Write(buf[:m])
		}
		if s.failUploadOf != "" && strings.Contains(key, s.failUploadOf) && n > 0 {
			return errors.New("store rejected part")
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read stream: %w", err)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.uploadSizes[key] = n
	if s.keepUploads {
		s.uploads[key] = kept.Bytes()
	}
	return nil
}

func (s *filesTestStore) OpenObject(_ context.Context, key string) (io.ReadCloser, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.openFailures[key] > 0 {
		s.openFailures[key]--
		return nil, 0, errors.New("transient store error")
	}
	failAt := int64(-1)
	if v, ok := s.readFailAt[key]; ok {
		failAt = v
	}
	if b, ok := s.objects[key]; ok {
		s.opened.Add(1)
		return io.NopCloser(&failingReader{r: bytes.NewReader(b), failAt: failAt}), int64(len(b)), nil
	}
	if n, ok := s.generated[key]; ok {
		s.opened.Add(1)
		return io.NopCloser(&failingReader{r: &patternReader{remaining: n}, failAt: failAt}), n, nil
	}
	return nil, 0, nil
}

func (s *filesTestStore) WalkObjects(_ context.Context, prefix string, fn func(storage.ObjectInfo) error) error {
	s.mu.Lock()
	infos := make([]storage.ObjectInfo, 0, len(s.objects)+len(s.generated))
	for k, b := range s.objects {
		infos = append(infos, storage.ObjectInfo{Key: k, Size: int64(len(b))})
	}
	for k, n := range s.generated {
		infos = append(infos, storage.ObjectInfo{Key: k, Size: n})
	}
	s.mu.Unlock()
	sort.Slice(infos, func(i, j int) bool { return infos[i].Key < infos[j].Key })
	for _, o := range infos {
		if strings.HasPrefix(o.Key, prefix) {
			if err := fn(o); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *filesTestStore) PresignGetObject(_ context.Context, key string, _ time.Duration) (string, error) {
	return "https://download.test/" + key, nil
}

func (s *filesTestStore) uploadedKeys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	keys := make([]string, 0, len(s.uploadSizes))
	for k := range s.uploadSizes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// patternBlock is what generated objects repeat; copying from it allocates nothing.
var patternBlock = func() []byte {
	b := make([]byte, 64<<10)
	for i := range b {
		b[i] = byte(i*7 + i/251)
	}
	return b
}()

// patternReader yields remaining bytes of patternBlock without allocating.
type patternReader struct {
	remaining int64
	off       int
}

func (p *patternReader) Read(b []byte) (int, error) {
	if p.remaining <= 0 {
		return 0, io.EOF
	}
	if int64(len(b)) > p.remaining {
		b = b[:p.remaining]
	}
	n := copy(b, patternBlock[p.off:])
	p.off = (p.off + n) % len(patternBlock)
	p.remaining -= int64(n)
	return n, nil
}

// failingReader fails once failAt bytes have been read (never when failAt < 0).
type failingReader struct {
	r      io.Reader
	failAt int64
	n      int64
}

func (f *failingReader) Read(b []byte) (int, error) {
	if f.failAt >= 0 && f.n >= f.failAt {
		return 0, errors.New("connection reset while reading object")
	}
	if f.failAt >= 0 && int64(len(b)) > f.failAt-f.n {
		b = b[:f.failAt-f.n]
	}
	n, err := f.r.Read(b)
	f.n += int64(n)
	return n, err
}

// fakeFileRows serves file rows, like Datastore.ForEachExportFile.
type fakeFileRows struct {
	rows []models.FileAttachment
}

func (f *fakeFileRows) ForEachExportFile(ctx context.Context, _ uuid.UUID, fn func(models.FileAttachment) error) error {
	for _, r := range f.rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := fn(r); err != nil {
			return err
		}
	}
	return nil
}

func newTestArchiver(t *testing.T, store *filesTestStore, rows []models.FileAttachment, userID uuid.UUID, limits filesArchiveLimits) *filesArchiver {
	return &filesArchiver{
		store:      store,
		src:        &fakeFileRows{rows: rows},
		logger:     zap.NewNop(),
		limits:     limits,
		userID:     userID,
		account:    exporter.ManifestAccount{UserID: userID.String(), Username: "iffy"},
		exportedAt: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
		tempDir:    t.TempDir(),
		keyFor: func(n int) string {
			return fmt.Sprintf("exports/%s/files-export-test-part-%02d.zip", userID, n)
		},
	}
}

// filesManifest is a part's manifest.json, as a consumer reads it.
type filesManifest struct {
	exporter.FilesManifestHeader
	Files   []exporter.FilesManifestEntry `json:"files"`
	Summary *exporter.FilesExportSummary  `json:"summary"`
}

func readPart(t *testing.T, data []byte) (*zip.Reader, filesManifest) {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	require.NoError(t, err)
	var m filesManifest
	for _, f := range zr.File {
		if f.Name != "manifest.json" {
			continue
		}
		rc, err := f.Open()
		require.NoError(t, err)
		require.NoError(t, json.NewDecoder(rc).Decode(&m))
		require.NoError(t, rc.Close())
	}
	require.Equal(t, exporter.FilesExportKind, m.Kind, "every part carries its manifest")
	return zr, m
}

func zipEntry(t *testing.T, zr *zip.Reader, name string) (*zip.File, []byte) {
	t.Helper()
	for _, f := range zr.File {
		if f.Name == name {
			rc, err := f.Open()
			require.NoError(t, err)
			b, err := io.ReadAll(rc)
			require.NoError(t, err)
			require.NoError(t, rc.Close())
			return f, b
		}
	}
	t.Fatalf("archive has no %q", name)
	return nil, nil
}

// The memory proof: stream objects far larger than the allowed allocation through the whole
// pipeline (store read → zip → upload). Buffering any one object whole would allocate at least its
// size; the bound is well under half of one.
func TestFilesArchive_StreamsLargeFilesInBoundedMemory(t *testing.T) {
	if testing.Short() {
		t.Skip("streams several hundred MiB")
	}
	const (
		objects    = 3
		objectSize = 96 << 20 // 288 MiB streamed in all
		allocLimit = 40 << 20 // under half of one object
	)
	userID := uuid.New()
	store := newFilesTestStore(t)
	store.keepUploads = false
	var rows []models.FileAttachment
	for i := range objects {
		id := uuid.New()
		key := storage.FileKeyForUserFile(userID, id, fmt.Sprintf("video-%d.mp4", i))
		store.generated[key] = objectSize
		rows = append(rows, models.FileAttachment{ID: id, Name: fmt.Sprintf("video-%d.mp4", i), FileType: "video/mp4", S3Key: key, CreatedAt: time.Now()})
	}
	a := newTestArchiver(t, store, rows, userID, filesArchiveLimits{partMaxBytes: 1 << 40, maxParts: 1})

	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)

	var peak atomic.Uint64
	stop := make(chan struct{})
	sampled := make(chan struct{})
	go func() {
		defer close(sampled)
		var ms runtime.MemStats
		for {
			select {
			case <-stop:
				return
			case <-time.After(10 * time.Millisecond):
				runtime.ReadMemStats(&ms)
				if ms.HeapAlloc > peak.Load() {
					peak.Store(ms.HeapAlloc)
				}
			}
		}
	}()

	parts, summary, buildErr, uploadErr := a.run(context.Background())
	close(stop)
	<-sampled
	var after runtime.MemStats
	runtime.ReadMemStats(&after)

	require.NoError(t, buildErr)
	require.NoError(t, uploadErr)
	require.Len(t, parts, 1)
	assert.Equal(t, objects, summary.Files)
	assert.Equal(t, int64(objects*objectSize), summary.Bytes)
	assert.Greater(t, parts[0].Size, int64(objects*objectSize), "the stored media went into the archive uncompressed")

	allocated := after.TotalAlloc - before.TotalAlloc
	t.Logf("streamed %d MiB; allocated %d MiB in total; peak heap %d MiB (baseline %d MiB)",
		objects*objectSize>>20, allocated>>20, peak.Load()>>20, before.HeapAlloc>>20)
	assert.Less(t, allocated, uint64(allocLimit), "files must stream through bounded buffers, never be held whole")
	if p := peak.Load(); p > before.HeapAlloc {
		assert.Less(t, p-before.HeapAlloc, uint64(allocLimit), "peak heap must stay bounded")
	}
}

// fixtureRows builds one row of every category, a legacy row with no stored key, and a row whose
// object is gone, plus objects the export must count but not include.
func fixtureRows(t *testing.T, store *filesTestStore, userID uuid.UUID) (rows []models.FileAttachment, contents map[string][]byte) {
	t.Helper()
	chatID, personalityID, skillID := uuid.New(), uuid.New(), uuid.New()
	at := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	contents = map[string][]byte{}
	add := func(f models.FileAttachment, body []byte) models.FileAttachment {
		f.CreatedAt = at
		at = at.Add(time.Minute)
		if f.ID == uuid.Nil {
			f.ID = uuid.New()
		}
		if body != nil {
			key := f.S3Key
			if key == "" {
				key = storage.FileKeyForAttachment(userID, f.ID, f.Name, f.FileType, f.ChatID, f.PersonalityID)
			}
			store.objects[key] = body
		}
		rows = append(rows, f)
		contents[f.ID.String()] = body
		return f
	}
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0}, 2048)...)
	text := []byte(strings.Repeat("the quick brown fox jumps over the lazy dog\n", 200))

	id := uuid.New()
	add(models.FileAttachment{ID: id, Name: "cat.png", FileType: "image/png", S3Key: storage.FileKeyForImage(userID, id, "cat.png"),
		ChatID: &chatID, Source: models.FileAttachmentSourceImported}, png)
	id = uuid.New()
	add(models.FileAttachment{ID: id, Name: "expression-happy.png", FileType: "image/png", S3Key: storage.FileKeyForPersonality(userID, personalityID, id, "expression-happy.png"),
		PersonalityID: &personalityID, Source: models.FileAttachmentSourceGenerated}, png)
	id = uuid.New()
	add(models.FileAttachment{ID: id, Name: "plan.md", FileType: "text/markdown", S3Key: storage.FileKeyForAgentFile(userID, id, "plan.md"),
		Origin: models.FileOriginAgent, Folder: "notes/../../escape", Source: models.FileAttachmentSourceGenerated, CreatedByChatID: &chatID}, text)
	// Legacy: no s3_key, so the object is found at the derived chat key.
	add(models.FileAttachment{Name: "report.txt", FileType: "text/plain", ChatID: &chatID, Source: models.FileAttachmentSourceImported}, text)
	id = uuid.New()
	add(models.FileAttachment{ID: id, Name: "SKILL.md", FileType: "text/markdown", S3Key: storage.FileKeyForSkillFile(userID, skillID, id, "SKILL.md"),
		Origin: models.FileOriginSkill, SkillID: &skillID}, text)
	id = uuid.New()
	add(models.FileAttachment{ID: id, Name: "a:b?.pdf", FileType: "application/pdf", S3Key: storage.FileKeyForUserFile(userID, id, "ab.pdf"),
		Folder: "docs", Source: models.FileAttachmentSourceImported}, []byte("%PDF-1.7 not really"))
	// Its object is gone.
	add(models.FileAttachment{Name: "lost.zip", FileType: "application/zip", S3Key: "users/" + userID.String() + "/files/gone_lost.zip"}, nil)

	// Stored, counted, not exported.
	store.objects["users/"+userID.String()+"/images/thumbs/"+uuid.NewString()+".jpg"] = []byte("thumb")
	store.objects["users/"+userID.String()+"/speech/"+uuid.NewString()+"/0001-abcd.mp3"] = []byte("audio")
	store.objects["users/"+userID.String()+"/files/"+uuid.NewString()+"_old-version.txt"] = []byte("old")
	return rows, contents
}

func TestFilesArchive_WritesEveryCategoryWithManifest(t *testing.T) {
	userID := uuid.New()
	store := newFilesTestStore(t)
	rows, contents := fixtureRows(t, store, userID)
	a := newTestArchiver(t, store, rows, userID, defaultFilesArchiveLimits)

	parts, summary, buildErr, uploadErr := a.run(context.Background())
	require.NoError(t, buildErr)
	require.NoError(t, uploadErr)
	require.Len(t, parts, 1)
	assert.Equal(t, 6, summary.Files)
	assert.Equal(t, 1, summary.Missing)

	zr, m := readPart(t, store.uploads[parts[0].Key])
	assert.Equal(t, 1, m.Part)
	assert.True(t, m.LastPart)
	assert.Equal(t, userID.String(), m.Account.UserID)
	require.Len(t, m.Files, len(rows), "every row is in the manifest, missing ones included")
	require.NotNil(t, m.Summary)

	categories := map[string]bool{}
	for _, e := range m.Files {
		if e.Status == exporter.FileEntryMissing {
			assert.Equal(t, "lost.zip", e.Name)
			assert.Empty(t, e.Path)
			continue
		}
		categories[e.Category] = true
		require.Equal(t, exporter.FileEntryIncluded, e.Status)
		assert.True(t, strings.HasPrefix(e.Path, "files/"), e.Path)
		assert.NotContains(t, e.Path, "..", "a folder can never point outside the archive")
		zf, body := zipEntry(t, zr, e.Path)
		assert.Equal(t, contents[e.ID], body, e.Name)
		assert.Equal(t, int64(len(body)), e.SizeBytes)
		sum := sha256.Sum256(body)
		assert.Equal(t, hex.EncodeToString(sum[:]), e.SHA256, "every archived file carries the checksum of its bytes")
		if e.Category == exporter.FileCategoryAgentFile {
			require.NotNil(t, e.ChatID, "an agent file names the conversation it was written in")
		}
		if strings.HasPrefix(e.MimeType, "text/") {
			assert.Equal(t, zip.Deflate, zf.Method, "%s is compressible", e.Name)
		} else {
			assert.Equal(t, zip.Store, zf.Method, "%s is already compressed: stored as-is", e.Name)
		}
	}
	for _, c := range []string{exporter.FileCategoryUploadedImage, exporter.FileCategoryGeneratedImage, exporter.FileCategoryAgentFile,
		exporter.FileCategoryChatUpload, exporter.FileCategorySkillFile, exporter.FileCategoryGalleryFile} {
		assert.True(t, categories[c], "category %s exported", c)
	}

	byArea := map[string]exporter.StorageAreaSummary{}
	for _, s := range m.Summary.Storage {
		byArea[s.Area] = s
	}
	assert.False(t, byArea[exporter.StorageAreaThumbnails].Included)
	assert.Equal(t, 1, byArea[exporter.StorageAreaThumbnails].StoredObjects)
	assert.False(t, byArea[exporter.StorageAreaSpeech].Included)
	files := byArea["files"]
	assert.True(t, files.Included)
	assert.Equal(t, 2, files.StoredObjects, "the PDF and an unreferenced old version")
	assert.Equal(t, 1, files.ExportedObjects)
	assert.NotEmpty(t, files.Note, "unreferenced objects are explained, not silently skipped")
	assert.NotEmpty(t, m.Summary.NotIncluded)

	assert.Empty(t, store.deleted)
}

func TestFilesArchive_SplitsIntoNumberedParts(t *testing.T) {
	userID := uuid.New()
	store := newFilesTestStore(t)
	var rows []models.FileAttachment
	for i := range 5 {
		id := uuid.New()
		key := storage.FileKeyForUserFile(userID, id, fmt.Sprintf("clip-%d.mp4", i))
		store.objects[key] = bytes.Repeat([]byte{byte(i)}, 600)
		rows = append(rows, models.FileAttachment{ID: id, Name: fmt.Sprintf("clip-%d.mp4", i), FileType: "video/mp4", S3Key: key, CreatedAt: time.Now()})
	}
	a := newTestArchiver(t, store, rows, userID, filesArchiveLimits{partMaxBytes: 1500, maxParts: 10})

	parts, summary, buildErr, uploadErr := a.run(context.Background())
	require.NoError(t, buildErr)
	require.NoError(t, uploadErr)
	require.Len(t, parts, 3, "two files fit under 1500 bytes per part")
	assert.Equal(t, 3, summary.Parts)

	seen := 0
	for i, p := range parts {
		assert.Equal(t, i+1, p.Number)
		_, m := readPart(t, store.uploads[p.Key])
		assert.Equal(t, i+1, m.Part)
		assert.Equal(t, i == len(parts)-1, m.LastPart)
		assert.Equal(t, i == len(parts)-1, m.Summary != nil, "only the last part carries the summary")
		assert.Len(t, m.Files, p.Files)
		seen += len(m.Files)
	}
	assert.Equal(t, len(rows), seen)
}

func TestFilesArchive_OverThePartLimitFailsAndCleansUp(t *testing.T) {
	userID := uuid.New()
	store := newFilesTestStore(t)
	var rows []models.FileAttachment
	for range 3 {
		id := uuid.New()
		key := storage.FileKeyForUserFile(userID, id, "big.bin")
		store.objects[key] = bytes.Repeat([]byte{1}, 1000)
		rows = append(rows, models.FileAttachment{ID: id, Name: "big.bin", FileType: "application/octet-stream", S3Key: key, CreatedAt: time.Now()})
	}
	a := newTestArchiver(t, store, rows, userID, filesArchiveLimits{partMaxBytes: 1200, maxParts: 2})

	_, _, buildErr, uploadErr := a.run(context.Background())
	require.ErrorIs(t, buildErr, errFilesExportTooLarge)
	require.NoError(t, uploadErr)
	assert.Empty(t, store.uploadedKeys(), "the parts already uploaded are removed")
	assert.NotEmpty(t, store.deleted)
}

func TestFilesArchive_ReadFailureAbortsAndRemovesParts(t *testing.T) {
	userID := uuid.New()
	store := newFilesTestStore(t)
	var rows []models.FileAttachment
	for i := range 3 {
		id := uuid.New()
		key := storage.FileKeyForUserFile(userID, id, "f.bin")
		store.objects[key] = bytes.Repeat([]byte{2}, 1000)
		if i == 2 {
			store.readFailAt[key] = 100
		}
		rows = append(rows, models.FileAttachment{ID: id, Name: "f.bin", FileType: "application/octet-stream", S3Key: key, CreatedAt: time.Now()})
	}
	a := newTestArchiver(t, store, rows, userID, filesArchiveLimits{partMaxBytes: 1200, maxParts: 10})

	_, _, buildErr, uploadErr := a.run(context.Background())
	require.Error(t, buildErr)
	assert.Contains(t, buildErr.Error(), "connection reset")
	require.NoError(t, uploadErr)
	assert.Empty(t, store.uploadedKeys(), "a failed export leaves no parts behind")
}

func TestFilesArchive_UploadFailureIsReportedAsUpload(t *testing.T) {
	userID := uuid.New()
	store := newFilesTestStore(t)
	store.failUploadOf = "part-01"
	id := uuid.New()
	key := storage.FileKeyForUserFile(userID, id, "f.bin")
	store.objects[key] = bytes.Repeat([]byte{3}, 200<<10)
	rows := []models.FileAttachment{{ID: id, Name: "f.bin", FileType: "application/octet-stream", S3Key: key, CreatedAt: time.Now()}}
	a := newTestArchiver(t, store, rows, userID, defaultFilesArchiveLimits)

	_, _, buildErr, uploadErr := a.run(context.Background())
	require.NoError(t, buildErr)
	require.Error(t, uploadErr)
	assert.Empty(t, store.uploadedKeys())
}

func TestFilesArchive_RetriesTransientOpenErrors(t *testing.T) {
	userID := uuid.New()
	store := newFilesTestStore(t)
	id := uuid.New()
	key := storage.FileKeyForUserFile(userID, id, "f.txt")
	store.objects[key] = []byte("hello")
	store.openFailures[key] = filesExportOpenAttempts - 1
	defer func(d time.Duration) { filesExportRetryBackoff = d }(filesExportRetryBackoff)
	filesExportRetryBackoff = time.Millisecond
	rows := []models.FileAttachment{{ID: id, Name: "f.txt", FileType: "text/plain", S3Key: key, CreatedAt: time.Now()}}
	a := newTestArchiver(t, store, rows, userID, defaultFilesArchiveLimits)

	_, summary, buildErr, uploadErr := a.run(context.Background())
	require.NoError(t, buildErr)
	require.NoError(t, uploadErr)
	assert.Equal(t, 1, summary.Files)
}

func TestFilesArchive_CancelledContextStops(t *testing.T) {
	userID := uuid.New()
	store := newFilesTestStore(t)
	rows, _ := fixtureRows(t, store, userID)
	a := newTestArchiver(t, store, rows, userID, defaultFilesArchiveLimits)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, _, buildErr, uploadErr := a.run(ctx)
	require.ErrorIs(t, errors.Join(buildErr, uploadErr), context.Canceled)
	assert.Empty(t, store.uploadedKeys())
}

func TestHumanBytes(t *testing.T) {
	assert.Equal(t, "512 B", humanBytes(512))
	assert.Equal(t, "1.5 KB", humanBytes(1536))
	assert.Equal(t, "2.0 GB", humanBytes(2<<30))
}
