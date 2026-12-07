package agent

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// stepUp is what a server's request for more access (mcpclient.InsufficientScopeError) means for
// one connector: the status reason to show, the message for the model, and whether the connector
// was marked needs_more_access.
type stepUp struct {
	reason  string
	message string
	marked  bool
}

// stepUpMCPAccess handles a server's request for more access (MCP authorization, step-up).
//
// For an OAuth connector it saves the scopes the next sign-in asks for: the saved ones plus the
// new ones, not only the ones the server named. The spec makes the named scopes authoritative for
// the request that failed, but a provider may replace the old token on re-authorization, and
// asking for the new scopes alone could then drop access the connector already had.
//
// Asking again for scopes the last sign-in already asked for would loop: the provider didn't grant
// them. Then nothing is saved and the reason says so. Scopes saved at an earlier refusal but not yet
// signed in for are still waiting: the connector stays (or is again) marked. A header token can't be stepped up, so it
// only gets the reason.
//
// When it marks the connector, it also updates server in place (scopes, status, reason), so the
// rest of the turn sees the state it saved.
func (a *Agent) stepUpMCPAccess(ctx context.Context, userID uuid.UUID, server *models.MCPServer, scopeErr *mcpclient.InsufficientScopeError) stepUp {
	named := ""
	if len(scopeErr.Scopes) > 0 {
		named = " (" + strings.Join(scopeErr.Scopes, " ") + ")"
	}
	if strings.TrimSpace(server.AuthMode) != models.MCPServerAuthModeOAuth {
		reason := fmt.Sprintf("The server needs access this connector's token doesn't have%s.", named)
		return stepUp{reason: reason, message: reason + fmt.Sprintf(" The owner of the %q connector can replace the token with one that has it.", server.Name)}
	}
	if len(scopeErr.Scopes) == 0 {
		// No scopes named (or none usable): a reconnect would ask for the same scopes again and
		// get the same refusal, so there's nothing to step up to.
		reason := "The server says this connector's access is insufficient but didn't say which access it needs."
		return stepUp{reason: reason, message: reason + fmt.Sprintf(" The owner of the %q connector can check the account's permissions with the provider.", server.Name)}
	}
	// What the last sign-in asked for, so saved scopes still waiting for a reconnect aren't
	// mistaken for scopes the provider refused. Unknown on connectors signed in before it was
	// recorded: then the saved scopes are what it asked for, unless a step-up is already pending.
	signedIn := server.OAuthSignInScopes
	if signedIn == nil && server.Status != models.MCPServerStatusNeedsMoreAccess {
		signedIn = server.OAuthScopes
	}
	if !slices.ContainsFunc(scopeErr.Scopes, func(s string) bool { return !slices.Contains(signedIn, s) }) {
		reason := fmt.Sprintf("The server needs access%s that the last sign-in asked for but the provider didn't grant.", named)
		return stepUp{reason: reason, message: reason + fmt.Sprintf(" The owner of the %q connector can check the account's permissions with the provider.", server.Name)}
	}
	// Some named scope hasn't been signed in for: save it (if it isn't already waiting) and mark
	// the connector, again if a refresh or another status replaced the mark in between.
	scopes := slices.Clone(server.OAuthScopes)
	for _, s := range scopeErr.Scopes {
		if !slices.Contains(scopes, s) {
			scopes = append(scopes, s)
		}
	}
	reason := fmt.Sprintf("The server needs more access%s than the current sign-in granted.", named)
	if a.ds == nil {
		return stepUp{reason: reason, message: reason} // nothing to save to: not marked
	}
	var baseline []string
	if server.OAuthSignInScopes == nil {
		baseline = slices.Clone(signedIn)
		if baseline == nil {
			baseline = []string{}
		}
	}
	if err := a.ds.MarkMCPServerNeedsMoreAccess(ctx, userID, server.ID, scopes, baseline, reason); err != nil {
		a.logger.Warn("failed to record an MCP connector's request for more access",
			zap.String("mcp_server_id", server.ID.String()), zap.Error(err))
		return stepUp{reason: reason, message: reason}
	}
	server.OAuthScopes = scopes
	if baseline != nil {
		server.OAuthSignInScopes = baseline
	}
	server.Status = models.MCPServerStatusNeedsMoreAccess
	server.StatusReason = reason
	return stepUp{reason: reason, marked: true, message: reason + fmt.Sprintf(
		" The owner of the %q connector can reconnect it (Reconnect for more access on the Tools page) to grant it.", server.Name)}
}

func findMCPServerByID(servers []*models.MCPServer, id uuid.UUID) *models.MCPServer {
	for _, s := range servers {
		if s != nil && s.ID == id {
			return s
		}
	}
	return nil
}

// stepUpError is a refused tool call's error for the model: Error is the plain message, and it
// unwraps to the client's InsufficientScopeError (connector, method, scopes) for anything that
// inspects or logs it.
type stepUpError struct {
	message string
	cause   *mcpclient.InsufficientScopeError
}

func (e *stepUpError) Error() string { return e.message }
func (e *stepUpError) Unwrap() error { return e.cause }
