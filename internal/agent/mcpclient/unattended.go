package mcpclient

import (
	"fmt"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Unattended reports whether nobody is watching this turn: it claims neither elicitation nor
// views (ADR 0x042 §4), as relay turns, scheduled jobs and subagents do. A nil state is
// unattended. An MCP App view the person has open claims views, so it counts as attended.
func (s SessionState) Unattended() bool {
	f := s.ClientFeatures()
	return !f.Elicitation && !f.Views
}

// AllowedUnattended reports whether the connector's unattended_writes setting lets a turn nobody
// is watching run this tool (ADR 0x061 §2). Annotations only ever restrict: a tool the server
// says nothing about counts as a destructive write.
func (t ConnectorTool) AllowedUnattended(setting string) bool {
	switch setting {
	case models.MCPUnattendedWritesReadOnly:
		return t.ReadOnly
	case models.MCPUnattendedWritesNonDestructive:
		return t.ReadOnly || t.NonDestructive
	default:
		return true
	}
}

// UnattendedRule says what a connector's unattended_writes setting allows, in the form's own words
// for the setting and its value, so the model can tell the owner exactly what to change and where.
// The values must match the options in integrations-connectors-tab.component.html; change both together.
func UnattendedRule(server *models.MCPServer) string {
	value, allows := "Only read", "only tools the server marks read-only"
	if server.UnattendedWrites == models.MCPUnattendedWritesNonDestructive {
		value, allows = "Run tools that don't delete or overwrite", "only tools that don't delete or overwrite"
	}
	return fmt.Sprintf("the %q connector's \"When nobody is watching\" setting is %q, so a turn nobody is watching "+
		"(a scheduled job, a chat relay or a subagent) can run %s. The connector's owner can change this in its settings",
		server.Name, value, allows)
}

// UnattendedRefusal is the error for a tool the connector's unattended_writes setting keeps from
// a turn nobody is watching, whether the model calls it or guesses its name.
func UnattendedRefusal(server *models.MCPServer, tool string) error {
	return fmt.Errorf("tool %q was not run: %s", tool, UnattendedRule(server))
}
