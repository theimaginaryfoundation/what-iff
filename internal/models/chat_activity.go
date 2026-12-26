package models

import (
	"time"

	"github.com/google/uuid"
)

// ChatActivity is what happened in one thread during a time window
// (datastore.ListChatActivity).
type ChatActivity struct {
	ChatID          uuid.UUID
	Name            string
	PersonalityName string
	Archived        bool
	Sandboxed       bool
	// RelayPlatforms names the services the thread is relayed from, as
	// datastore.RelayPlatformsForChat does; empty for an ordinary thread.
	RelayPlatforms []string

	// MessageCount counts the live messages in the window; JobReplyCount those of them that are
	// replies to a scheduled job.
	MessageCount   int
	JobReplyCount  int
	FirstMessageAt time.Time
	LastMessageAt  time.Time
	// LastUserMessage and LastReply are the newest messages with text from each side in the window,
	// nil when that side said nothing. Only ID, ChatID, Origin, Message and SentAt are set.
	LastUserMessage *ChatMessage
	LastReply       *ChatMessage
}
