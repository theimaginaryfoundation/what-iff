package models

import (
	"time"

	"github.com/google/uuid"
)

// ImageMIMEPrefix is the MIME type prefix for all image types (image/png, image/jpeg, …).
// Use this constant instead of a bare "image/" literal to prevent drift.
const ImageMIMEPrefix = "image/"

// FileAttachmentSource classifies how an attachment came to exist. It is derived
// server-side (see datastore.toFileAttachmentModel) because the decisive signal,
// the origin of the linked chat message, is not part of the attachment payload.
type FileAttachmentSource string

const (
	// FileAttachmentSourceGenerated marks images produced by the assistant or by a
	// generation pipeline (image tools/rituals, expression grids, portraits).
	FileAttachmentSourceGenerated FileAttachmentSource = "generated"
	// FileAttachmentSourceImported marks files the user brought in: gallery imports,
	// personality uploads and attachments on user-origin chat messages.
	FileAttachmentSourceImported FileAttachmentSource = "imported"
)

// AgentFileMaxBytes caps one agent-authored file, whoever writes it.
const AgentFileMaxBytes = 1 << 20

// FileAttachment represents a file that has been uploaded and attached to the system
type FileAttachment struct {
	ID     uuid.UUID `json:"id"`
	UserID uuid.UUID `json:"user_id"`
	// FileID is the OpenAI Files API id of a file uploaded before uploads stopped being mirrored
	// there.
	//
	// Deprecated: never set for new files and not read for anything; the file's bytes live in the
	// object store. The column and field are kept only so old rows still load.
	FileID   *string `json:"file_id,omitempty"`
	Name     string  `json:"name"`
	FileType string  `json:"file_type"`
	// Description is optional user-provided context for gallery metadata.
	Description *string `json:"description,omitempty"`
	// FileContent is ephemeral base64 image data used only while forwarding a tool result
	// into a model vision request. Persisted attachment bytes live exclusively in S3.
	FileContent string `json:"-"`
	// Thumbnail is an ephemeral JPEG thumbnail a tool made of an image it produced (generate_image).
	// When set, the rest of the turn shows the model this instead of the full image, and saving the
	// reply stores it as the image's thumbnail rather than decoding the image again (what-iff#419).
	Thumbnail []byte `json:"-"`
	// ContextOnly marks an existing file a tool fetched for the model to look at (find_context's
	// fetch mode) rather than something the reply produced. The reply shows it, so the person sees
	// what the model saw, but as a reference row sharing the original's stored object
	// (Datastore.CreateContextReference): no new upload, no gallery copy (the gallery leaves these
	// rows out), and the Discord relay does not post it.
	ContextOnly bool `json:"-"`
	// OriginalID is the file this row is a chat copy of (ADR 0x045); nil for an original.
	OriginalID *uuid.UUID `json:"-"`
	// S3Key is the canonical object key for the full-resolution file. Set at
	// upload time so that renaming the display Name never breaks retrieval.
	S3Key string `json:"s3_key,omitempty"`
	// Folder is the gallery folder path ("" = top level). See NormalizeFolder.
	Folder        string     `json:"folder,omitempty"`
	ChatMessageID *uuid.UUID `json:"chat_message_id,omitempty"`
	// ChatID is populated when the attachment is fetched with the chat edge
	// loaded (GetFileAttachment). Used by the gallery to fall back to
	// FileKeyForChat for pre-migration user-uploaded images.
	ChatID        *uuid.UUID `json:"chat_id,omitempty"`
	PersonalityID *uuid.UUID `json:"personality_id,omitempty"`
	// Personalities captures all personalities associated with this image, including
	// direct file attachment ownership and expression-image associations.
	Personalities []FileAttachmentPersonalityRef `json:"personalities,omitempty"`
	CreatedAt     time.Time                      `json:"created_at"`
	// Origin says who wrote the file (ADR 0x034); "" reads as FileOriginUser. Only FileOriginAgent
	// files can be changed by an agent, and only by the one that created them:
	// CreatedByPersonalityID, or with no personality, CreatedByChatID.
	Origin                 FileOrigin `json:"origin,omitempty"`
	CreatedByPersonalityID *uuid.UUID `json:"created_by_personality_id,omitempty"`
	CreatedByChatID        *uuid.UUID `json:"created_by_chat_id,omitempty"`
	// SkillID is the skill whose bundle the file belongs to, for Origin == FileOriginSkill (ADR 0x035).
	SkillID *uuid.UUID `json:"skill_id,omitempty"`
	// SizeBytes is the stored object's size, set for skill bundle files (ADR 0x035 §3).
	SizeBytes *int64 `json:"size_bytes,omitempty"`
	// UpdatedAt is when the content was last changed, by an agent or by the user saving in the
	// file workspace; nil for a file never changed.
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
	// ContentVersion is the file workspace's concurrency token (ADR 0x043 §3): bumped by every
	// content write. A save sends the version it loaded as If-Match and a mismatch is refused.
	ContentVersion int `json:"content_version,omitempty"`
	// ContentSHA256 is the hex SHA-256 of the stored object, set by every content write; empty for
	// a row uploaded before that and never changed.
	ContentSHA256 string `json:"content_sha256,omitempty"`
	// ChunkStatus is the search-chunking state ("pending", "chunked", "failed"); "" for a file
	// never chunked, such as an agent file.
	ChunkStatus string `json:"-"`
	// Source is empty when the chat message edge was not loaded, so callers can
	// tell "unknown" apart from a real classification.
	Source FileAttachmentSource `json:"source,omitempty"`
}

// FileAttachmentPersonalityRef is a lightweight personality reference included
// in file attachment payloads for gallery metadata and filtering.
type FileAttachmentPersonalityRef struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// AgentAuthored reports whether an agent's file tools wrote the file.
func (f *FileAttachment) AgentAuthored() bool { return f.Origin == FileOriginAgent }

// Chunked reports whether the file's text has been chunked for search.
func (f *FileAttachment) Chunked() bool { return f.ChunkStatus == "chunked" }

// IsSkillFile reports whether the file belongs to a skill bundle (ADR 0x035): read-only to agents
// and to gallery moves, managed in the skill editor, never chunked.
func (f *FileAttachment) IsSkillFile() bool { return f != nil && f.Origin == FileOriginSkill }

// FileOrigin says who wrote a file: an agent's file tools, or the user (uploads, imports and
// everything generated for a reply). Stored as file_attachments.origin.
type FileOrigin string

const (
	FileOriginAgent FileOrigin = "agent"
	FileOriginUser  FileOrigin = "user"
	FileOriginSkill FileOrigin = "skill"
)

// FileAttachmentFilters defines filters for listing file attachments
type FileAttachmentFilters struct {
	Name *string `json:"name,omitempty"`
	// ExactName matches the file's own name in full, ignoring case, where Name matches part of the
	// name, the description, or the name of its chat or personality.
	ExactName     *string    `json:"-"`
	FileType      *string    `json:"file_type,omitempty"`
	ChatMessageID *uuid.UUID `json:"chat_message_id,omitempty"`
	PersonalityID *uuid.UUID `json:"personality_id,omitempty"`
	GlobalOnly    *bool      `json:"global_only,omitempty"`
	// DocsOnly narrows the PersonalityID filter to files with a direct
	// personality_id FK (RAG doc files uploaded by the user). When nil or
	// false the default union behaviour is preserved: results include both
	// direct doc attachments and expression images linked via
	// PersonalityExpression. Use DocsOnly=true when you only want to count or
	// manage user-uploaded documents and must not penalise expression images
	// against upload-slot limits.
	DocsOnly *bool `json:"docs_only,omitempty"`
	// Folder matches files directly in that folder (a normalized path; "" is the top level).
	Folder *string `json:"folder,omitempty"`
	// FolderPrefix matches that folder and everything beneath it ("charts" matches "charts" and
	// "charts/oura", not "charts-old"). A normalized path; "" matches everything.
	FolderPrefix *string `json:"folder_prefix,omitempty"`
	// Origin narrows to files of that origin. Empty applies no narrowing except that skill bundle
	// files are left out unless the listing is under the reserved skills folder (they belong to the
	// skill editor, not the gallery).
	Origin FileOrigin `json:"origin,omitempty"`
	// Kind narrows to images or to every other file; empty (or GalleryKindAll) applies no narrowing.
	Kind    GalleryKind `json:"kind,omitempty"`
	MinDate *time.Time  `json:"min_date,omitempty"`
	MaxDate *time.Time  `json:"max_date,omitempty"`
	// ExcludeReferenceCopies drops lightweight reference rows (see
	// CreateFileAttachmentReference) that share a non-empty s3_key with an older
	// row owned by the same user, so each stored object is listed once, via its
	// original row. Applied in SQL so TotalCount and pagination agree with it.
	ExcludeReferenceCopies bool `json:"-"`
}
