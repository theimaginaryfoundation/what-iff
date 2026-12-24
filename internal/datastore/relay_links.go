package datastore

import (
	"slices"

	"github.com/google/uuid"
)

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

// unanswered leaves out the inbound links that are settled, and with them the other links of the
// same turn. of is a link's saved user message, nil when its turn never began, and whether it is
// settled.
func unanswered[L any](links []L, of func(L) (turn *uuid.UUID, settled bool)) []L {
	done := map[uuid.UUID]bool{}
	for _, l := range links {
		if turn, settled := of(l); settled && turn != nil {
			done[*turn] = true
		}
	}
	return slices.DeleteFunc(links, func(l L) bool {
		turn, settled := of(l)
		return settled || turn != nil && done[*turn]
	})
}
