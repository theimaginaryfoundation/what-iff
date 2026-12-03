package exporter

import (
	"mime"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// The files export (a separate download from the account export) carries the bytes of the user's
// stored files: one or more ZIP parts, each with a manifest.json listing the files in that part.
// This file holds its projection: where each file goes in the archive, how it is classified, and
// the manifest shapes. The streaming itself lives in handlers/accountexport.

// FilesExportKind is the manifest "kind" of a files-export part.
const FilesExportKind = "files"

// Files-export categories: what kind of file a row is, by who made it and where it is used. Every
// file row the app stores falls in exactly one (FileExportCategoryOf).
const (
	FileCategoryUploadedImage   = "uploaded_image"   // an image the user brought in (chat, gallery, personality)
	FileCategoryGeneratedImage  = "generated_image"  // an image a reply, tool, expression grid or portrait made
	FileCategoryChatUpload      = "chat_upload"      // a non-image file attached to the user's own message
	FileCategoryChatOutput      = "chat_output"      // a non-image file attached to an assistant reply
	FileCategoryPersonalityFile = "personality_file" // a non-image file uploaded to a personality
	FileCategoryGalleryFile     = "gallery_file"     // a non-image gallery import or workspace file
	FileCategoryAgentFile       = "agent_file"       // a file an agent's file tools wrote
	FileCategorySkillFile       = "skill_file"       // a file in a skill's bundle
)

// FileExportCategories lists every category, in the order the summary reports them.
var FileExportCategories = []string{
	FileCategoryUploadedImage, FileCategoryGeneratedImage, FileCategoryChatUpload, FileCategoryChatOutput,
	FileCategoryPersonalityFile, FileCategoryGalleryFile, FileCategoryAgentFile, FileCategorySkillFile,
}

// Manifest entry statuses.
const (
	FileEntryIncluded = "included" // the bytes are in this part at Path
	FileEntryMissing  = "missing"  // the row exists but its stored object does not
)

// FilesManifestEntry is one file in a part's manifest.json. SizeBytes and SHA256 describe the
// archived bytes when Status is "included"; for a "missing" entry there are none, so SizeBytes is
// only the row's recorded size (0 when it never had one) and SHA256 is empty. Check Status.
type FilesManifestEntry struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	MimeType      string     `json:"mime_type"`
	SizeBytes     int64      `json:"size_bytes"`
	Category      string     `json:"category"`
	Origin        string     `json:"origin"`
	Source        string     `json:"source,omitempty"`
	Folder        string     `json:"folder,omitempty"`
	Description   *string    `json:"description,omitempty"`
	ChatID        *uuid.UUID `json:"chat_id,omitempty"`
	PersonalityID *uuid.UUID `json:"personality_id,omitempty"`
	SkillID       *uuid.UUID `json:"skill_id,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     *time.Time `json:"updated_at,omitempty"`
	SHA256        string     `json:"sha256,omitempty"`
	Status        string     `json:"status"`
	Path          string     `json:"path,omitempty"`
}

// FilesManifestHeader is the part manifest's fields other than its file list and summary.
type FilesManifestHeader struct {
	SchemaVersion int             `json:"schema_version"`
	Kind          string          `json:"kind"`
	ExportedAt    time.Time       `json:"exported_at"`
	Account       ManifestAccount `json:"account"`
	Part          int             `json:"part"`
	LastPart      bool            `json:"last_part"`
	Note          string          `json:"note"`
}

// FilesExportNote explains a part's manifest to whoever opens it.
const FilesExportNote = "One part of your WhatIff files export. \"files\" lists the files in this part " +
	"and where each one is in it. Large exports are split into numbered parts; the last part also " +
	"carries \"summary\": totals for the whole export, what your file storage holds, and what is " +
	"deliberately not included."

// CategoryTally counts files and bytes.
type CategoryTally struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
}

// StorageAreaSummary compares what the object store holds under one area of the user's prefix with
// what the export took from it, so nothing stored is skipped without a trace.
type StorageAreaSummary struct {
	Area            string `json:"area"`
	StoredObjects   int    `json:"stored_objects"`
	StoredBytes     int64  `json:"stored_bytes"`
	ExportedObjects int    `json:"exported_objects"`
	ExportedBytes   int64  `json:"exported_bytes"`
	Included        bool   `json:"included"`
	Note            string `json:"note,omitempty"`
}

// NotIncluded names data that is deliberately left out of the files export, and why.
type NotIncluded struct {
	What   string `json:"what"`
	Reason string `json:"reason"`
}

// FilesExportSummary is the last part's "summary".
type FilesExportSummary struct {
	Parts       int                      `json:"parts"`
	Files       int                      `json:"files"`
	Missing     int                      `json:"missing"`
	Bytes       int64                    `json:"bytes"`
	ByCategory  map[string]CategoryTally `json:"by_category"`
	Storage     []StorageAreaSummary     `json:"storage,omitempty"`
	NotIncluded []NotIncluded            `json:"not_included"`
}

// FilesNotIncluded is the fixed list of file-like data the export leaves out on purpose.
var FilesNotIncluded = []NotIncluded{
	{What: "Image thumbnails", Reason: "Smaller copies made from images that are included; the app regenerates them."},
	{What: "File previews", Reason: "Pictures of a file's content (e.g. diagrams) drawn by the browser from files that are included."},
	{What: "Read-aloud audio", Reason: "Speech generated from message text, which is in the account export; it can be generated again."},
	{What: "Chat copies of gallery files", Reason: "Reusing a file in a chat shares the original's stored bytes, which are exported once, under the original."},
	{What: "Unreferenced stored objects", Reason: "Objects no file points at, such as earlier versions of edited files or leftovers of deleted ones; the storage summary counts them."},
	{What: "Earlier exports", Reason: "Your previous account and files export downloads."},
}

// Storage areas, by the first segment of a key under users/{userID}/.
const (
	StorageAreaThumbnails = "images/thumbs"
	StorageAreaPreviews   = "previews"
	StorageAreaSpeech     = "speech"
	StorageAreaRoot       = "(top level)"
	StorageAreaOther      = "other"
)

// storageAreas are the areas file rows' objects live in (exported), in report order.
var storageAreas = []string{"images", "chats", "personalities", "files", "agent", "skills", StorageAreaRoot}

// storageAreaReportOrder is the order the summary lists areas in: exported areas first, then the
// excluded ones.
var storageAreaReportOrder = append(append([]string{}, storageAreas...), StorageAreaOther, StorageAreaThumbnails, StorageAreaPreviews, StorageAreaSpeech)

// excludedStorageAreas are areas the export leaves out, with the reason the summary gives.
var excludedStorageAreas = map[string]string{
	StorageAreaThumbnails: "Thumbnails; not exported.",
	StorageAreaPreviews:   "File previews; not exported.",
	StorageAreaSpeech:     "Read-aloud audio; not exported.",
}

// StorageAreaOf classifies an object key under userPrefix ("users/{id}/") into a storage area.
func StorageAreaOf(userPrefix, key string) string {
	rest, ok := strings.CutPrefix(key, userPrefix)
	if !ok {
		return StorageAreaOther
	}
	first, after, found := strings.Cut(rest, "/")
	if !found {
		return StorageAreaRoot // legacy keys with no file context: users/{id}/{attachmentID_name}
	}
	if first == "images" && strings.HasPrefix(after, "thumbs/") {
		return StorageAreaThumbnails
	}
	switch first {
	case StorageAreaPreviews, StorageAreaSpeech:
		return first
	}
	for _, a := range storageAreas {
		if a == first {
			return a
		}
	}
	return StorageAreaOther
}

// StorageTally accumulates per-area counts of stored and exported objects.
type StorageTally struct {
	areas map[string]*StorageAreaSummary
}

// NewStorageTally returns an empty tally.
func NewStorageTally() *StorageTally {
	return &StorageTally{areas: map[string]*StorageAreaSummary{}}
}

func (t *StorageTally) area(name string) *StorageAreaSummary {
	a, ok := t.areas[name]
	if !ok {
		_, excluded := excludedStorageAreas[name]
		a = &StorageAreaSummary{Area: name, Included: !excluded}
		t.areas[name] = a
	}
	return a
}

// AddStored counts one stored object.
func (t *StorageTally) AddStored(area string, size int64) {
	a := t.area(area)
	a.StoredObjects++
	a.StoredBytes += size
}

// AddExported counts one exported object.
func (t *StorageTally) AddExported(area string, size int64) {
	a := t.area(area)
	a.ExportedObjects++
	a.ExportedBytes += size
}

// Summary returns the areas in report order, with notes. withStored is false when the store could
// not be listed; the stored columns are then left at zero and no unreferenced count is given.
func (t *StorageTally) Summary(withStored bool) []StorageAreaSummary {
	out := make([]StorageAreaSummary, 0, len(storageAreaReportOrder))
	for _, name := range storageAreaReportOrder {
		a, ok := t.areas[name]
		if !ok {
			continue
		}
		s := *a
		switch {
		case !s.Included:
			s.Note = excludedStorageAreas[name]
		case withStored && s.StoredObjects > s.ExportedObjects:
			s.Note = "Objects beyond those exported are not referenced by any file (earlier versions or leftovers of deleted files)."
		}
		out = append(out, s)
	}
	return out
}

// FileExportCategoryOf classifies a file row for the files export.
func FileExportCategoryOf(f models.FileAttachment) string {
	switch {
	case f.Origin == models.FileOriginSkill:
		return FileCategorySkillFile
	case f.Origin == models.FileOriginAgent:
		return FileCategoryAgentFile
	case isImageMIME(f.FileType) && f.Source == models.FileAttachmentSourceGenerated:
		return FileCategoryGeneratedImage
	case isImageMIME(f.FileType):
		return FileCategoryUploadedImage
	case f.ChatID != nil && *f.ChatID != uuid.Nil && f.Source == models.FileAttachmentSourceGenerated:
		return FileCategoryChatOutput
	case f.ChatID != nil && *f.ChatID != uuid.Nil:
		return FileCategoryChatUpload
	case f.PersonalityID != nil && *f.PersonalityID != uuid.Nil:
		return FileCategoryPersonalityFile
	default:
		return FileCategoryGalleryFile
	}
}

// FileExportPath is where a file goes in its part: a directory per category (and per chat,
// personality or skill where that applies), the file's gallery folder, then the name prefixed with
// the first eight characters of the file id so two files with the same name never collide. Every
// segment is sanitized, so a name or folder can never point outside the archive.
func FileExportPath(f models.FileAttachment, category string) string {
	var dir []string
	switch category {
	case FileCategorySkillFile:
		dir = []string{"skills", idOr(f.SkillID, "unknown")}
	case FileCategoryAgentFile:
		dir = []string{"agent"}
	case FileCategoryGeneratedImage:
		dir = []string{"images", "generated"}
	case FileCategoryUploadedImage:
		dir = []string{"images", "uploaded"}
	case FileCategoryChatOutput, FileCategoryChatUpload:
		dir = []string{"chats", idOr(f.ChatID, "unknown")}
	case FileCategoryPersonalityFile:
		dir = []string{"personalities", idOr(f.PersonalityID, "unknown")}
	default:
		dir = []string{"gallery"}
	}
	for _, seg := range strings.Split(strings.ReplaceAll(f.Folder, "\\", "/"), "/") {
		if s := sanitizeSegment(seg); s != "" {
			dir = append(dir, s)
		}
	}
	name := sanitizeSegment(f.Name)
	if name == "" {
		name = "file"
	}
	id := f.ID.String()[:8]
	return path.Join(append([]string{"files"}, append(dir, id+"_"+name)...)...)
}

// maxSegmentLen keeps archive paths within what common unzip tools and file systems accept.
const maxSegmentLen = 120

// sanitizeSegment makes s safe as one archive path segment: no separators, no dot segments, no
// characters Windows refuses in a file name, no control characters, and bounded length.
func sanitizeSegment(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || s == "." || s == ".." {
		return ""
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < 0x20 || r == 0x7f:
			continue
		case strings.ContainsRune(`/\:*?"<>|`, r):
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.Trim(b.String(), " .")
	if out == "" {
		return ""
	}
	if len(out) > maxSegmentLen {
		ext := path.Ext(out)
		if len(ext) > 16 {
			ext = ""
		}
		out = truncateUTF8(out, maxSegmentLen-len(ext)) + ext
	}
	return out
}

// truncateUTF8 cuts s to at most n bytes without splitting a rune.
func truncateUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && n < len(s) && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}

func idOr(id *uuid.UUID, fallback string) string {
	if id == nil || *id == uuid.Nil {
		return fallback
	}
	return id.String()
}

func isImageMIME(mimeType string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(mimeType)), models.ImageMIMEPrefix)
}

// ShouldDeflate reports whether a file is worth compressing in the archive. Media and archive
// formats are already compressed, so deflating them costs CPU (scarce on the API tasks) and saves
// nothing: they are stored as-is. Text-like formats are deflated. Anything unrecognized is stored,
// erring towards less CPU.
func ShouldDeflate(mimeType, name string) bool {
	mt := strings.ToLower(strings.TrimSpace(mimeType))
	if parsed, _, err := mime.ParseMediaType(mt); err == nil {
		mt = parsed
	}
	switch {
	case mt == "image/svg+xml", mt == "image/bmp", mt == "image/x-ms-bmp", mt == "image/tiff":
		return true // uncompressed or text image formats
	case strings.HasPrefix(mt, "text/"):
		return true
	case strings.HasSuffix(mt, "+json"), strings.HasSuffix(mt, "+xml"):
		return true
	}
	switch mt {
	case "application/json", "application/xml", "application/javascript", "application/x-javascript",
		"application/x-ndjson", "application/jsonl", "application/x-yaml", "application/yaml",
		"application/toml", "application/sql", "application/x-sh", "application/rtf",
		"application/x-tex", "application/x-ipynb+json", "application/vnd.jgraph.mxfile":
		return true
	}
	if mt == "" || mt == "application/octet-stream" {
		switch strings.ToLower(path.Ext(name)) {
		case ".txt", ".md", ".csv", ".tsv", ".json", ".jsonl", ".xml", ".yaml", ".yml", ".html", ".htm",
			".css", ".js", ".ts", ".py", ".go", ".rs", ".java", ".c", ".h", ".cpp", ".sql", ".sh", ".log", ".svg", ".drawio":
			return true
		}
	}
	return false
}
