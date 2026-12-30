package models

import (
	"time"

	"github.com/google/uuid"
)

// MaxChatGroupNameRunes is the longest name of a folder or shared sandbox (ent/schema/chatgroup.go).
const MaxChatGroupNameRunes = 80

// MaxChatGroupsPerUser bounds how many folders and shared sandboxes an account can have. The whole
// list is loaded with the thread list, so it has to stay small.
const MaxChatGroupsPerUser = 200

// ChatGroup is a named set of a user's chats (ADR 0x069): a folder (ContextScope account), which only
// sorts the thread list, or a shared sandbox (ContextScope sandbox), whose chats are all sandboxed and
// share one scratchpad per personality. The scope is fixed when the group is made.
type ChatGroup struct {
	ID           uuid.UUID    `json:"id"`
	Name         string       `json:"name"`
	ContextScope ContextScope `json:"context_scope"`
	// Hidden is whether the owner has taken it out of the sidebar. The Thread Manager still shows it.
	Hidden bool `json:"hidden"`
	ChatGroupCounts
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ChatGroupPatch is a change to a group; nil leaves a field as it is.
type ChatGroupPatch struct {
	Name   *string `json:"name"`
	Hidden *bool   `json:"hidden"`
}

// ChatGroupCounts is how many chats a group holds. Archived ones are counted apart, as the thread
// list keeps them apart.
type ChatGroupCounts struct {
	ThreadCount   int `json:"thread_count"`
	ArchivedCount int `json:"archived_count"`
}
