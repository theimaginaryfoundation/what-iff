package datastore

import (
	"context"
	"strings"

	"github.com/google/uuid"
	entmcp "github.com/theimaginaryfoundation/what-iff/ent/mcpserver"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// MarkMCPServerNeedsMoreAccess records a server's request for more access (step-up
// authorization): the scopes the next sign-in asks for, the needs_more_access status and its
// reason. The connector keeps working for what its token reaches; a completed sign-in sets it
// back to active (SaveMCPOAuthTokens).
func (d *Datastore) MarkMCPServerNeedsMoreAccess(ctx context.Context, userID, mcpServerID uuid.UUID, scopes, signInBaseline []string, reason string) error {
	upd := d.dbClient.MCPServer.Update().
		Where(entmcp.ID(mcpServerID), entmcp.HasOwnerWith(user.ID(userID))).
		SetOauthScopes(scopes)
	if signInBaseline != nil {
		// No sign-in has recorded its scopes yet: the scopes saved before this step-up are what
		// the last sign-in asked for.
		upd = upd.SetOauthSigninScopes(signInBaseline)
	}
	n, err := upd.
		SetStatus(models.MCPServerStatusNeedsMoreAccess).
		SetStatusReason(strings.TrimSpace(reason)).
		Save(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrMCPServerNotFound
	}
	return nil
}
