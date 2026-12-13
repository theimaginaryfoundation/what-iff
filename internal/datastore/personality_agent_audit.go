package datastore

import (
	"context"
	"fmt"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

const auditCategoryPersonality = "personality"

// AuditAgentPersonalityChange records a personality change the agent made with the person's
// approval (create_personality / update_personality, ADR 0x042 enforced approvals): which
// personality, which fields, from which chat and on which approval. A failed write is logged, not
// returned: the change itself is already saved.
func (d *Datastore) AuditAgentPersonalityChange(ctx context.Context, change models.AgentPersonalityChange) {
	subject := change.UserID
	meta := map[string]any{
		"personality_id": change.PersonalityID.String(),
		"fields":         change.Fields,
		"chat_id":        change.ChatID.String(),
		"prompt_id":      change.PromptID.String(),
		"tool":           change.Tool,
	}
	d.writeAuditLog(ctx, auditEntry{
		Category:      auditCategoryPersonality,
		Action:        change.Action,
		Message:       fmt.Sprintf("agent %s personality %q with the user's approval", change.Verb(), change.PersonalityName),
		SubjectUserID: &subject,
		Metadata:      meta,
	})
}
