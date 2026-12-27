package chat

import (
	"context"
	"io"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
)

// Store defines the datastore operations required by the chat handlers.
// Keeping this as an interface makes the handler unit-testable without a DB.
type Store interface {
	CreateChat(ctx context.Context, userID uuid.UUID, chat models.Chat) (*models.Chat, error)
	ListChats(ctx context.Context, userID uuid.UUID, pageNum, pageSize int, filters models.ChatFilters) (*models.PaginatedResponse, error)
	GetChat(ctx context.Context, userID, id uuid.UUID) (*models.Chat, error)
	GetChatContext(ctx context.Context, userID, id uuid.UUID) (*models.ChatContext, error)
	UpdatePersonalityScratchpad(ctx context.Context, userID uuid.UUID, personality models.Personality) (*models.Personality, error)
	// UpdateSandboxScratchpad saves the scratchpad a sandboxed chat keeps for a personality, its own or its shared sandbox's.
	UpdateSandboxScratchpad(ctx context.Context, userID, chatID, personalityID uuid.UUID, content string) error
	// EditSandboxScratchpad does so for text edited from base; datastore.ErrScratchpadChanged when
	// that would undo another change.
	EditSandboxScratchpad(ctx context.Context, userID, chatID, personalityID uuid.UUID, base, edited string) error
	UpdateChat(ctx context.Context, userID uuid.UUID, chat models.Chat) (*models.Chat, error)
	DeleteChat(ctx context.Context, userID, id uuid.UUID) error
	// ListChatFileAttachmentObjectRefs and ReferencedFileAttachmentKeys let DeleteChat remove the
	// stored objects of the attachments its cascade deletes (storage.ReleaseAttachmentObjects).
	ListChatFileAttachmentObjectRefs(ctx context.Context, userID, chatID uuid.UUID) ([]models.FileAttachment, error)
	storage.AttachmentKeyRefs
	// ForkChat, ListChatBranches and GetChatName back thread branching (fork.go, ADR 0x063).
	ForkChat(ctx context.Context, userID uuid.UUID, params models.ForkChatParams) (*models.ForkChatResult, error)
	ListChatBranches(ctx context.Context, userID, chatID uuid.UUID) ([]models.ChatBranchSummary, error)
	GetChatName(ctx context.Context, userID, chatID uuid.UUID) (string, error)
	BranchOmitsParentHistory(ctx context.Context, userID, branchID, parentID uuid.UUID) (bool, error)

	// Related resources used by chat endpoints.
	ListChatMessages(ctx context.Context, userID, chatID uuid.UUID, pageNum, pageSize int, filters models.ChatMessageFilters) (*models.PaginatedResponse, error)
	ListChatMessagesBefore(ctx context.Context, userID, chatID uuid.UUID, beforeSentAt time.Time, beforeID uuid.UUID, pageSize int, filters models.ChatMessageFilters) (*models.PaginatedResponse, error)
	GetChatMessage(ctx context.Context, userID, messageID uuid.UUID) (*models.ChatMessage, error)
	MarkChatMessagesRead(ctx context.Context, userID, chatID uuid.UUID) (int, error)
	MarkAllChatMessagesRead(ctx context.Context, userID uuid.UUID) (int, error)
	SetChatMessageBookmarked(ctx context.Context, userID, messageID uuid.UUID, bookmarked bool) (*models.ChatMessage, error)
	ListChatMessageBookmarks(ctx context.Context, userID, chatID uuid.UUID) ([]*models.ChatMessage, error)
	ListBackgroundNotices(ctx context.Context, userID, chatID uuid.UUID) ([]models.BackgroundNotice, error)
	ListChatExpressionCandidateJobs(ctx context.Context, userID, chatID uuid.UUID, limit int) ([]*models.Job, error)
	DismissBackgroundNotice(ctx context.Context, userID, chatID, id uuid.UUID) error
	CreateFileAttachment(ctx context.Context, userID uuid.UUID, fileAttachment models.FileAttachment) (*models.FileAttachment, error)
	// GetFileAttachment finds the file a document comment sent to the agent is on (ADR 0x046).
	GetFileAttachment(ctx context.Context, userID, id uuid.UUID) (*models.FileAttachment, error)
	// GrantFileEdit lets the chat's agent change the file a comment mentioning it is on (ADR 0x046),
	// and says what it changed, so a send that fails can put it back (UndoFileEditGrant).
	GrantFileEdit(ctx context.Context, userID, chatID, fileID uuid.UUID) (models.FileEditGrantChange, error)
	UndoFileEditGrant(ctx context.Context, userID uuid.UUID, change models.FileEditGrantChange) error
	// PageFilesWithin is the files a page loaded that are in its project folder, which a comment on
	// the page grants (ADR 0x050 §5); GrantFileEdits grants them at once.
	PageFilesWithin(ctx context.Context, userID uuid.UUID, folder string, ids []uuid.UUID, limit int) ([]uuid.UUID, error)
	GrantFileEdits(ctx context.Context, userID, chatID uuid.UUID, ids []uuid.UUID) ([]models.FileEditGrantChange, error)
	ListFileEditGrants(ctx context.Context, userID, chatID uuid.UUID) ([]models.FileEditGrant, error)
	HasFileEditGrant(ctx context.Context, userID, chatID, fileID uuid.UUID) (bool, error)
	RevokeFileEdit(ctx context.Context, userID, chatID, fileID uuid.UUID) error
	DeleteFileAttachment(ctx context.Context, userID, id uuid.UUID) error
	SetFileAttachmentS3Key(ctx context.Context, userID, id uuid.UUID, s3Key string) error
	GetAvailableRituals(ctx context.Context, userID, chatID uuid.UUID, pageNum, pageSize int, filters models.RitualFilters) (*models.PaginatedResponse, error)
	ListChatMCPServers(ctx context.Context, userID, chatID uuid.UUID) ([]*models.MCPServer, error)
	// Loaded skills (ADR 0x035 §4): the skills the agent loaded in a thread with load_skill.
	ListChatLoadedSkillIDs(ctx context.Context, userID, chatID uuid.UUID) ([]uuid.UUID, error)
	RemoveChatLoadedSkills(ctx context.Context, userID, chatID uuid.UUID, ritualIDs []uuid.UUID) ([]uuid.UUID, error)
	GetRitualsByIDs(ctx context.Context, userID uuid.UUID, ritualIDs []uuid.UUID) ([]*models.Ritual, error)
	ListAvailableChatMCPServers(ctx context.Context, userID, chatID uuid.UUID, pageNum, pageSize int, filters models.MCPServerFilters) (*models.PaginatedResponse, error)
	AddMCPServerToChat(ctx context.Context, userID, chatID, mcpServerID uuid.UUID) error
	RemoveMCPServerFromChat(ctx context.Context, userID, chatID, mcpServerID uuid.UUID) error
	ListDefaultEnabledMCPServers(ctx context.Context, userID uuid.UUID) ([]*models.MCPServer, error)
	ExportChat(ctx context.Context, userID, chatID uuid.UUID, w io.Writer) error
	ImportChats(ctx context.Context, userID uuid.UUID, convs []models.ImportConversation, onProgress func(imported, skipped int)) (*models.ImportResult, error)
	AuditChatImport(ctx context.Context, userID uuid.UUID, message string, metadata map[string]any)

	// Background-job helpers for async conversation import.
	CreateJob(ctx context.Context, userID uuid.UUID, jobModel models.Job) (*models.Job, error)
	UpdateJobStatus(ctx context.Context, userID, id uuid.UUID, status models.JobStatus, errorMsg string) (*models.Job, error)
	UpdateJobProgress(ctx context.Context, userID, id uuid.UUID, progress string) error

	GetModelByName(ctx context.Context, name string) (*models.Model, error)
	IsFirstChat(ctx context.Context, userID, chatID uuid.UUID) (bool, error)
	CountAllChatMessages(ctx context.Context, userID uuid.UUID, cap int) (int, error)

	// GetUserByID returns the user for timezone and other profile data (e.g. when building agent context).
	GetUserByID(ctx context.Context, userID uuid.UUID) (*models.UserResponse, error)

	FindLatestActiveChatMessageJob(ctx context.Context, userID, userMessageID uuid.UUID) (*models.Job, error)
	FindActiveTurnJobForChat(ctx context.Context, userID, chatID uuid.UUID) (*models.Job, error)
}
