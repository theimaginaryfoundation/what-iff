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

// inboundState is what became of a message that came in through a relay.
type inboundState struct {
	// turn is its saved user message, nil when its turn never began.
	turn *uuid.UUID
	// answered: a reply to it is posted, or being posted. told: its author was told there is none.
	answered, told bool
}

// unanswered keeps the inbound links of turns that got no reply and have an author who was not told
// so. A reply answers every message of its turn, while each author is told apart. A turn's links stay
// together, those told included: a relay has to know which message was the turn's newest.
func unanswered[L any](links []L, of func(L) inboundState) []L {
	answered, waiting := map[uuid.UUID]bool{}, map[uuid.UUID]bool{}
	for _, l := range links {
		if s := of(l); s.turn != nil {
			answered[*s.turn] = answered[*s.turn] || s.answered
			waiting[*s.turn] = waiting[*s.turn] || !s.told
		}
	}
	return slices.DeleteFunc(links, func(l L) bool {
		s := of(l)
		if s.turn == nil {
			return s.answered || s.told
		}
		return answered[*s.turn] || !waiting[*s.turn]
	})
}
