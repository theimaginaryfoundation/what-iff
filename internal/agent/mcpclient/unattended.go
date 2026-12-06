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
// is watching run this tool (ADR 0x05A §2). Annotations only ever restrict: a tool the server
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

// unattendedRefusal is the tool error a refused call gets, naming the setting so the model can
// say why, and the owner knows where to change it.
func unattendedRefusal(server *models.MCPServer, tool string) error {
	what := "tools marked read-only"
	if server.UnattendedWrites == models.MCPUnattendedWritesNonDestructive {
		what = "read-only and non-destructive tools"
	}
	return fmt.Errorf("tool %q was not run: the %q connector allows only %s when nobody is watching (its Unattended writes setting)", tool, server.Name, what)
}
