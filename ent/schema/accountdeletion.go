package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
)

// AccountDeletion is one account's self-service deletion: the request while it waits for its
// emailed code, the scheduled deletion during the grace period, and afterwards the tombstone the
// purge leaves behind (internal/accountdeletion).
//
// It deliberately has NO edge to User. The purge deletes the user row and this row must outlive
// it, so it holds the user id as a plain value. It never holds content or a plain-text email:
// email_hash lets support answer "was the account for this address deleted?" without keeping the
// address, and refs holds only the opaque billing references the deployment's hooks ask to keep
// (for example a Stripe customer id).
//
// The row is also the purge runner's work item. Instances claim a due row by setting claimed_by
// and claimed_until in a conditional update, so two pods never purge the same account at once,
// and a pod that dies mid-purge lets its claim lapse for another to retry.
type AccountDeletion struct {
	ent.Schema
}

// Fields of the AccountDeletion.
func (AccountDeletion) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("id", uuid.UUID{}).
			Default(uuid.New).
			Immutable(),
		field.UUID("user_id", uuid.UUID{}).
			Immutable().
			Comment("The account being deleted. Not a foreign key: this row outlives the user row"),
		field.Enum("status").
			Values("awaiting_verification", "scheduled", "purged").
			Comment("awaiting_verification = code emailed, not confirmed; scheduled = locked, in the grace period; purged = data deleted, tombstone only"),
		field.String("email_hash").
			Optional().
			MaxLen(64).
			Comment("sha256 hex of the trimmed, lower-cased email at request time; never the address itself"),
		field.String("code_hash").
			Optional().
			Sensitive().
			Comment("sha256 of the emailed verification code; cleared once confirmed"),
		field.Time("code_expires_at").
			Optional().
			Nillable(),
		field.Int("code_attempts").
			Default(0).
			Comment("Wrong codes entered against the current code; the code is void past the limit"),
		field.Time("code_sent_at").
			Optional().
			Nillable().
			Comment("When the current code was sent; resends are throttled from it"),
		field.Time("requested_at").
			Optional().
			Nillable().
			Comment("When the owner confirmed the deletion"),
		field.Time("scheduled_for").
			Optional().
			Nillable().
			Comment("When the purge may run: requested_at plus the grace period"),
		field.Time("purged_at").
			Optional().
			Nillable(),
		field.JSON("refs", map[string]string{}).
			Optional().
			Comment("Opaque references deployment hooks keep for billing/admin work (e.g. stripe_customer_id); no content"),
		field.String("claimed_by").
			Optional().
			MaxLen(255).
			Comment("Instance currently purging this account"),
		field.Time("claimed_until").
			Optional().
			Nillable().
			Comment("When the current claim lapses; another instance may take the row after it"),
		field.Int("purge_attempts").
			Default(0),
		field.String("last_error").
			Optional().
			MaxLen(1000).
			Comment("Why the last purge attempt failed; operational text only"),
	}
}

// Indexes of the AccountDeletion.
func (AccountDeletion) Indexes() []ent.Index {
	return []ent.Index{
		// One open request per account. A purged account's user id never signs in again, so the
		// tombstone keeps the slot.
		index.Fields("user_id").Unique(),
		// The runner's due scan.
		index.Fields("status", "scheduled_for"),
	}
}

// Mixin of the AccountDeletion.
func (AccountDeletion) Mixin() []ent.Mixin {
	return []ent.Mixin{
		TimeMixin{},
	}
}
