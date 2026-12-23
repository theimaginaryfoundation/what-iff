package datastore

import "github.com/google/uuid"

// outboundLinkID is the id of the link that records a reply posted to a relay binding (Discord,
// Slack, Buzz). Deriving it makes the primary key the claim: a second insert for the same reply
// and binding fails, with no extra index to migrate.
func outboundLinkID(bindingID, chatMessageID uuid.UUID) uuid.UUID {
	return uuid.NewSHA1(bindingID, chatMessageID[:])
}
