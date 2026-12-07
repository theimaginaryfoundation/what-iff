package datastore

import (
	"context"
	"fmt"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

const auditCategoryConnector = "connector"

// AuditAgentConnectorEnable records connectors an agent turned on for a thread with
// enable_connectors: which ones, in which chat, and on which approval (or that the person had let
// agents turn them on without asking). A failed write is logged, not returned: the connectors are
// already attached.
func (d *Datastore) AuditAgentConnectorEnable(ctx context.Context, change models.AgentConnectorEnable) {
	subject := change.UserID
	ids := make([]string, 0, len(change.MCPServerIDs))
	for _, id := range change.MCPServerIDs {
		ids = append(ids, id.String())
	}
	meta := map[string]any{
		"mcp_server_ids": ids,
		"chat_id":        change.ChatID.String(),
		"pre_approved":   change.PreApproved,
	}
	how := "with the user's approval"
	if change.PreApproved {
		how = "without asking, as the user allowed"
	} else {
		meta["prompt_id"] = change.PromptID.String()
	}
	d.writeAuditLog(ctx, auditEntry{
		Category:      auditCategoryConnector,
		Action:        models.AgentConnectorActionEnable,
		Message:       fmt.Sprintf("agent turned on connectors %s for a thread %s", strings.Join(change.Names, ", "), how),
		SubjectUserID: &subject,
		Metadata:      meta,
	})
}
