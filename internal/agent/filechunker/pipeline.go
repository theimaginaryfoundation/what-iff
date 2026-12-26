package filechunker

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/openai/openai-go/v3"
	"github.com/theimaginaryfoundation/what-iff/ent/fileattachment"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/embedding"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/docextract"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
	"go.uber.org/zap"
)

// SupportedTextTypes maps MIME content types that we can chunk directly as text.
// Note: XML (application/xml) intentionally excluded - VectorSupport: false in fileutils.go
// Documents that are not text (Word, Excel, ...) are read by internal/docextract; see Indexable.
var SupportedTextTypes = map[string]struct{}{
	"text/vnd.mermaid": {},
	// text/* types
	"text/plain":           {},
	"text/markdown":        {},
	"text/html":            {},
	"text/css":             {},
	"text/x-scss":          {},
	"text/x-sass":          {},
	"text/x-golang":        {},
	"text/x-script.python": {},
	"text/x-java":          {},
	"text/x-c":             {},
	"text/x-c++":           {},
	"text/x-csharp":        {},

	// application/* types that are really text
	"application/json":          {},
	"text/javascript":           {},
	"application/x-sh":          {},
	"text/x-ruby":               {},
	"text/x-php":                {},
	"text/x-tex":                {},
	"application/typescript":    {},
	"application/yaml":          {},
	"application/x-ndjson":      {},
	"text/tab-separated-values": {},
}

// textFileExtensions lists file extensions we support as text content.
var textFileExtensions = map[string]struct{}{
	".txt":     {},
	".md":      {},
	".mmd":     {},
	".mermaid": {},
	".go":      {},
	".py":      {},
	".js":      {},
	".ts":      {},
	".tsx":     {},
	".mts":     {},
	".jsx":     {},
	".mjs":     {},
	".scss":    {},
	".sass":    {},
	".html":    {},
	".css":     {},
	".json":    {},
	".c":       {},
	".cpp":     {},
	".cs":      {},
	".java":    {},
	".rb":      {},
	".sh":      {},
	".php":     {},
	".tex":     {},
	".yaml":    {},
	".yml":     {},
	".jsonl":   {},
	".tsv":     {},
}

// IsTextType returns true if the given MIME content type can be chunked as text.
func IsTextType(contentType string) bool {
	// Normalize: strip parameters like "; charset=utf-8"
	ct := strings.TrimSpace(contentType)
	if idx := strings.Index(ct, ";"); idx != -1 {
		ct = strings.TrimSpace(ct[:idx])
	}
	ct = strings.ToLower(ct)
	_, ok := SupportedTextTypes[ct]
	return ok
}

// IsTextFileByExtension returns true for file extensions we support as text.
func IsTextFileByExtension(fileName string) bool {
	ext := strings.ToLower(filepath.Ext(fileName))
	_, ok := textFileExtensions[ext]
	return ok
}

// Indexable reports whether the pipeline can index a file: it is text, or a document whose text
// docextract reads.
func Indexable(fileName, contentType string) bool {
	if _, ok := docextract.KindOf(fileName, contentType); ok {
		return true
	}
	return IsTextType(contentType) || IsTextFileByExtension(fileName)
}

// embedBatchSize bounds how many chunks go into one Embeddings request. At the current
// DefaultChunkSize (~512 tokens of English, more for dense scripts) this stays well under the
// API's per-request input and token limits while turning a large file into a handful of round
// trips; revisit it if the chunk size or embedding model changes.
const embedBatchSize = 64

// FileChunkPipeline orchestrates chunking and embedding of file content.
type FileChunkPipeline struct {
	oaiClient *openai.Client
	ds        *datastore.Datastore
	logger    *zap.Logger
	// skipEmbeddings marks uploads as chunked without calling the embeddings
	// API. Set under MOCK_LLM so file uploads complete deliberately instead of
	// failing on the deny-network transport.
	skipEmbeddings bool
}

// NewFileChunkPipeline creates a new pipeline with the given dependencies.
func NewFileChunkPipeline(oaiClient *openai.Client, ds *datastore.Datastore, logger *zap.Logger) *FileChunkPipeline {
	return &FileChunkPipeline{
		oaiClient: oaiClient,
		ds:        ds,
		logger:    logger,
	}
}

// NewMockFileChunkPipeline builds a pipeline that skips embedding generation
// (MOCK_LLM mode): uploads are accepted and marked chunked, but no chunk
// vectors are produced, so file search returns nothing deterministic.
func NewMockFileChunkPipeline(ds *datastore.Datastore, logger *zap.Logger) *FileChunkPipeline {
	return &FileChunkPipeline{ds: ds, logger: logger, skipEmbeddings: true}
}

// errSuperseded is a store step that wrote nothing because the file already has its index.
var errSuperseded = errors.New("file already indexed")

// ProcessAndStore extracts text from content, chunks it, embeds the chunks in batches, and stores them.
// It updates chunk_status on the FileAttachment to "chunked" (on success) or "failed" (on error).
// This method is safe to call from a goroutine — it logs errors rather than panicking.
//
// It is for a file indexed for the first time: one that already has a chunk_status is left alone.
func (p *FileChunkPipeline) ProcessAndStore(ctx context.Context, fileAttachmentID uuid.UUID, content []byte, fileName string, contentType string) error {
	return p.process(ctx, fileAttachmentID, content, fileName, contentType, func(chunks []datastore.FileChunkInput) error {
		if len(chunks) == 0 {
			return p.ds.SetFileChunkStatus(ctx, fileAttachmentID, fileattachment.ChunkStatusChunked)
		}
		err := p.ds.CreateFileChunks(ctx, fileAttachmentID, chunks)
		if errors.Is(err, datastore.ErrAlreadyChunked) {
			return errSuperseded
		}
		return err
	})
}

// Reindex is ProcessAndStore for a file whose content was saved over: content, stored at s3Key,
// replaces whatever is indexed. fileAttachmentIDs (at least one) are the file's rows, which each
// keep their own chunks; the content is embedded once for all of them. It stores nothing for a row
// that has moved on to another version by the time the embeddings are ready.
func (p *FileChunkPipeline) Reindex(ctx context.Context, fileAttachmentIDs []uuid.UUID, s3Key string, content []byte, fileName string, contentType string) error {
	if len(fileAttachmentIDs) == 0 {
		return nil
	}
	return p.process(ctx, fileAttachmentIDs[0], content, fileName, contentType, func(chunks []datastore.FileChunkInput) error {
		var errs []error
		anyStored := false
		for _, id := range fileAttachmentIDs {
			stored, err := p.ds.ReplaceFileChunks(ctx, id, s3Key, chunks)
			if err != nil {
				errs = append(errs, fmt.Errorf("file attachment %s: %w", id, err))
			}
			anyStored = anyStored || stored
		}
		if len(errs) == 0 && !anyStored {
			return errSuperseded
		}
		return errors.Join(errs...)
	})
}

// process turns content into embedded chunks and hands them to store, which also sets the file's
// chunk_status. A file with nothing to search is stored as no chunks.
func (p *FileChunkPipeline) process(ctx context.Context, fileAttachmentID uuid.UUID, content []byte, fileName string, contentType string, store func([]datastore.FileChunkInput) error) error {
	// 1. Check if the content type is supported.
	if !Indexable(fileName, contentType) {
		return fmt.Errorf("unsupported content type %q for file %q", contentType, fileName)
	}

	// Mock mode: accept the upload and mark it chunked without embeddings so
	// the attachment lifecycle completes; no provider call is attempted.
	if p.skipEmbeddings {
		p.logger.Debug("mock mode: marking file chunked without embeddings",
			zap.String("file_name", fileName),
			zap.String("file_attachment_id", fileAttachmentID.String()))
		if p.ds != nil {
			if err := store(nil); err != nil && !errors.Is(err, errSuperseded) {
				return fmt.Errorf("marking file as chunked in mock mode: %w", err)
			}
		}
		return nil
	}

	// 2. Get the text: the bytes of a text file, or what docextract reads out of a document (part
	// of the chunk stage's time). Stage timings and the chunk count go on the file metrics under
	// the upload operation (this pipeline only runs for uploads).
	metrics := telemetry.Global()
	doneChunk := metrics.TimeFileStage(ctx, telemetry.FileOpUpload, telemetry.FileStageChunk)
	text := string(content)
	if _, ok := docextract.KindOf(fileName, contentType); ok {
		doc, err := docextract.Extract(ctx, contentType, fileName, content)
		if err != nil {
			doneChunk(err)
			// The file stays without a chunk status, so the read tools try it themselves and tell
			// the model why it cannot be read.
			return fmt.Errorf("extracting text from %q: %w", fileName, err)
		}
		if doc.Truncated {
			p.logger.Info("document has more text than is indexed",
				zap.String("file_attachment_id", fileAttachmentID.String()), zap.Int("indexed_bytes", len(doc.Text)))
		}
		text = doc.Text
	}

	// 3. Chunk the text.
	textChunks := ChunkText(text, DefaultChunkSize, DefaultOverlap)
	doneChunk(nil)

	// 4. If no chunks returned (empty file), mark as chunked and return.
	if len(textChunks) == 0 {
		p.logger.Info("empty file, marking as chunked with no chunks",
			zap.String("file_name", fileName),
			zap.String("file_attachment_id", fileAttachmentID.String()))
		// Set chunk_status to "chunked" so backfill doesn't reprocess empty files.
		if p.ds != nil {
			if err := store(nil); err != nil && !errors.Is(err, errSuperseded) {
				return fmt.Errorf("marking empty file as chunked: %w", err)
			}
		}
		return nil
	}

	// 5. Embed the chunks in bounded batches, then build storage inputs. All or nothing: a
	//    failed batch fails the file and no chunk is stored, so every chunk counts as failed.
	doneEmbed := metrics.TimeFileStage(ctx, telemetry.FileOpUpload, telemetry.FileStageEmbed)
	vecs, err := p.embedChunks(ctx, textChunks)
	doneEmbed(err)
	if err != nil {
		metrics.RecordFileItems(ctx, telemetry.FileOpUpload, telemetry.FileItemChunk, telemetry.FileItemFailed, len(textChunks))
		p.logger.Error("failed to create embeddings for chunks",
			zap.Error(err),
			zap.String("file_name", fileName),
			zap.Int("chunk_count", len(textChunks)),
			zap.String("file_attachment_id", fileAttachmentID.String()))
		return fmt.Errorf("embedding %q: %w", fileName, err)
	}
	chunkInputs := make([]datastore.FileChunkInput, len(textChunks))
	for i, tc := range textChunks {
		chunkInputs[i] = datastore.FileChunkInput{
			Content:   tc.Content,
			Embedding: vecs[i],
			Sequence:  tc.Sequence,
			Metadata:  map[string]string{"fileName": fileName},
		}
	}

	// 6. Store chunks. The datastore handles setting chunk_status to "chunked" on
	//    success and "failed" on error.
	// TODO: Add nil check for p.ds before calling store. Currently all
	// callers provide a datastore, but defensive check would prevent nil panic.
	doneStore := metrics.TimeFileStage(ctx, telemetry.FileOpUpload, telemetry.FileStageStore)
	err = store(chunkInputs)
	superseded := errors.Is(err, errSuperseded)
	if superseded {
		doneStore(nil)
	} else {
		doneStore(err)
	}
	if err != nil {
		// The file is indexed already, or from a newer version: nothing is missing, so it is a success.
		if superseded {
			metrics.RecordFileItems(ctx, telemetry.FileOpUpload, telemetry.FileItemChunk, telemetry.FileItemSkipped, len(chunkInputs))
			p.logger.Info("file already chunked, skipping",
				zap.String("file_name", fileName),
				zap.String("file_attachment_id", fileAttachmentID.String()))
			return nil
		}
		metrics.RecordFileItems(ctx, telemetry.FileOpUpload, telemetry.FileItemChunk, telemetry.FileItemFailed, len(chunkInputs))
		p.logger.Error("failed to store file chunks",
			zap.Error(err),
			zap.String("file_name", fileName),
			zap.String("file_attachment_id", fileAttachmentID.String()))
		return fmt.Errorf("storing chunks for %q: %w", fileName, err)
	}

	metrics.RecordFileItems(ctx, telemetry.FileOpUpload, telemetry.FileItemChunk, telemetry.FileItemImported, len(chunkInputs))
	p.logger.Info("file chunked and stored successfully",
		zap.String("file_name", fileName),
		zap.Int("chunk_count", len(chunkInputs)),
		zap.String("file_attachment_id", fileAttachmentID.String()))

	return nil
}

// embedChunks returns one vector per chunk, in order, making one Embeddings request per
// embedBatchSize chunks. Each request is recorded on the gen_ai metrics by
// embedding.CreateEmbeddings. It stops at the first failed batch.
func (p *FileChunkPipeline) embedChunks(ctx context.Context, chunks []TextChunk) ([][]float32, error) {
	vecs := make([][]float32, 0, len(chunks))
	for start := 0; start < len(chunks); start += embedBatchSize {
		batch := chunks[start:min(start+embedBatchSize, len(chunks))]
		inputs := make([]string, len(batch))
		for i, c := range batch {
			inputs[i] = c.Content
		}
		batchVecs, err := embedding.CreateEmbeddings(ctx, p.oaiClient, inputs)
		if err == nil && len(batchVecs) != len(batch) {
			err = fmt.Errorf("embeddings response has %d vectors for %d chunks", len(batchVecs), len(batch))
		}
		if err != nil {
			return nil, fmt.Errorf("chunks %d-%d: %w", batch[0].Sequence, batch[len(batch)-1].Sequence, err)
		}
		vecs = append(vecs, batchVecs...)
	}
	return vecs, nil
}
