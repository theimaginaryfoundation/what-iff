package datastore

import (
	"errors"
	"fmt"
)

// Common errors returned by datastore operations
var (
	// General errors
	ErrUnauthorized      = errors.New("user not authorized for this operation")
	ErrInternalDatastore = errors.New("internal datastore error")

	// ErrCannotModifySuperAdmin guards mutations that must never touch a
	// super_admin user (e.g. toggling experimental models). Returned by public
	// datastore operations and by the overlay's admin user management.
	ErrCannotModifySuperAdmin = errors.New("cannot modify super_admin users")

	// Content-related errors
	ErrContentIdeaNotFound  = errors.New("content idea not found")
	ErrContentBriefNotFound = errors.New("content brief not found")
	ErrContentDraftNotFound = errors.New("content draft not found")

	// Project-related errors
	ErrProjectNotFound = errors.New("project not found")

	// Platform-related errors
	ErrPlatformNotFound      = errors.New("platform not found")
	ErrPlatformAlreadyExists = errors.New("platform with this name already exists")

	// Interview question errors
	ErrInterviewQuestionNotFound = errors.New("interview question not found")

	// Job-related errors
	ErrJobNotFound      = errors.New("job not found")
	ErrInvalidJobStatus = errors.New("invalid job status")

	// AgentJob-related errors
	ErrAgentJobNotFound     = errors.New("agent job not found")
	ErrInvalidAgentJob      = errors.New("invalid agent job")
	ErrInvalidAgentSchedule = errors.New("invalid agent job schedule")
	// ErrAgentJobNeedsValues wraps a *params.MissingError: the job can't be active or run until
	// every parameter has a value (ADR 0x044).
	ErrAgentJobNeedsValues = errors.New("agent job needs parameter values")
	// ErrAgentJobRepeatRunsDone is what a *RepeatRunsDoneError matches with errors.Is.
	ErrAgentJobRepeatRunsDone = errors.New("repeat series has already made that many runs")

	// Chat-related errors
	ErrChatNotFound                            = errors.New("chat not found")
	ErrChatMessageNotFound                     = errors.New("chat message not found")
	ErrGenerationExpressionPersonalityMismatch = errors.New("generation expression does not belong to this chat's personality")
	ErrInvalidMessageOriginFilter              = errors.New("invalid message origin filter")
	ErrFavoriteLimitExceeded                   = errors.New("favorite chat best-effort limit exceeded")

	// Chat-group errors (folders and shared sandboxes, ADR 0x069)
	ErrChatGroupNotFound      = errors.New("chat group not found")
	ErrChatGroupLimitExceeded = errors.New("chat group limit exceeded")
	// ErrChatGroupScope is returned for creating a chat with the account's context in a shared
	// sandbox: every chat in one is sandboxed.
	ErrChatGroupScope = errors.New("a chat in a shared sandbox must be sandboxed")
	// ErrChatGroupSandboxJoin is returned for moving an existing chat into a shared sandbox that is
	// there already: a chat gets into one only by being created in it.
	ErrChatGroupSandboxJoin = errors.New("a chat can only be created in a shared sandbox, not moved into it")
	// ErrChatInSharedSandbox is returned for making a shared sandbox from a chat that is in one.
	ErrChatInSharedSandbox = errors.New("chat is already in a shared sandbox")
	// ErrChatGroupSandboxLeave is returned for moving a chat out of its shared sandbox while it stays
	// sandboxed: it leaves by leaving the sandbox.
	ErrChatGroupSandboxLeave = errors.New("a chat leaves its shared sandbox only by leaving the sandbox")

	// Memory-related errors
	ErrMemoryNotFound = errors.New("memory not found")
	// ErrMemoryOutsideChat is returned by a merge or link that was confined to the asking chat's
	// own memories (WithChatMemoriesOnly) when it names a memory the chat did not create.
	ErrMemoryOutsideChat = errors.New("memory was not created in this chat")
	// ErrMemoryIDPrefixAmbiguous is returned when a short memory ID prefix matches more than one
	// memory. A sandboxed chat treats it like ErrMemoryNotFound so it cannot probe for memories it
	// may not read.
	ErrMemoryIDPrefixAmbiguous = errors.New("memory ID prefix is ambiguous")
	// ErrMemoryScopeMove wraps the reason MoveMemoryScope refused a move (a summary, a thread of
	// another personality, a sandboxed thread, a missing destination). The wrapped text is meant
	// for the user.
	ErrMemoryScopeMove = errors.New("memory cannot be moved there")
	// ErrMemoryNotArchivable wraps why ArchiveMemory refused an archive (already inactive,
	// a checkpoint summary, starred by the user). The wrapped text is meant for the model.
	ErrMemoryNotArchivable = errors.New("memory cannot be archived")
	// ErrMemoryStarred is returned by UpdateMemory for a MemoryPatch.UnlessStarred patch when the
	// user has starred the memory.
	ErrMemoryStarred = errors.New("memory is starred")

	// Personality-related errors
	ErrPersonalityNotFound = errors.New("personality not found")

	// ErrPersonalityExpressionNotDeletable is returned when deleting a reserved expression key (e.g. thinking).
	ErrPersonalityExpressionNotDeletable = errors.New("personality expression cannot be deleted")

	// File attachment-related errors
	ErrFileAttachmentNotFound = errors.New("file attachment not found")
	ErrInvalidRequestBody     = errors.New("invalid request body")

	// Ritual-related errors
	ErrRitualNotFound = errors.New("ritual not found")
	// ErrRitualSlugTaken means another of the owner's skills already has the requested slug.
	ErrRitualSlugTaken = errors.New("ritual slug already in use")

	// MCP server-related errors
	ErrMCPServerNotFound         = errors.New("mcp server not found")
	ErrMCPOAuthSessionNotFound   = errors.New("mcp oauth session not found")
	ErrMCPOAuthSessionExpired    = errors.New("mcp oauth session expired")
	ErrMCPOAuthSessionConsumed   = errors.New("mcp oauth session already consumed")
	ErrMCPOAuthConnectorNotReady = errors.New("mcp oauth connector is not configured")
	// ErrMCPOAuthTokensReplaced means the connector holds other tokens than the caller worked with.
	ErrMCPOAuthTokensReplaced = errors.New("mcp oauth tokens were replaced meanwhile")

	// Webhook token-related errors
	ErrWebhookTokenNotFound = errors.New("webhook token not found")
	ErrWebhookTokenInvalid  = errors.New("webhook token is invalid")

	// Personality generation flow errors
	ErrFlowNotFound                   = errors.New("personality gen flow not found")
	ErrFlowAlreadyAccepted            = errors.New("personality gen flow was already accepted")
	ErrFlowGenerationJobAlreadyActive = errors.New("personality generation job already active for flow")

	// Safety violation event-related errors
	ErrSafetyViolationEventNotFound = errors.New("safety violation event not found")

	// Mood-related errors
	ErrMoodNotFound = errors.New("mood not found")

	// Billing-related errors
	ErrBillingDetailsNotFound = errors.New("billing details not found")

	// Account backup-related errors
	ErrUnsupportedAccountBackupVersion  = errors.New("unsupported account backup format version")
	ErrAccountBackupDefaultModelMissing = errors.New("target user has no default model for account backup import")
)

// RepeatRunsDoneError is returned when a repeat schedule saved over a series under way asks for no
// more runs than the series has already made (ADR 0x060).
type RepeatRunsDoneError struct {
	Done int
}

func (e *RepeatRunsDoneError) Error() string {
	return fmt.Sprintf("this job has already run %d times in its current series; ask for more than %d runs, or pause or delete the job to stop it", e.Done, e.Done)
}

// Is makes errors.Is(err, ErrAgentJobRepeatRunsDone) hold for any *RepeatRunsDoneError.
func (e *RepeatRunsDoneError) Is(target error) bool { return target == ErrAgentJobRepeatRunsDone }
