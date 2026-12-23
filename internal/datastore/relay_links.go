package datastore

import "github.com/google/uuid"

// outboundLinkID is the id of the link that records a reply posted to a relay binding (Discord,
// Slack, Buzz). Deriving it makes the primary key the claim: a second insert for the same reply
// and binding fails, with no extra index to migrate.
func outboundLinkID(bindingID, chatMessageID uuid.UUID) uuid.UUID {
	return uuid.NewSHA1(bindingID, chatMessageID[:])
}

// withdrawsToolPosts reports whether an update to a relay binding withdraws the posts tools marked
// for it: it moves to another thread, and does not end up letting tools post without asking.
func withdrawsToolPosts(chatID uuid.UUID, newChatID *uuid.UUID, withoutAsking bool, newWithoutAsking *bool) bool {
	if newWithoutAsking != nil {
		withoutAsking = *newWithoutAsking
	}
	return newChatID != nil && *newChatID != chatID && !withoutAsking
}
