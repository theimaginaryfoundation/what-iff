package mcpclient

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/bearerchallenge"
)

// InsufficientScopeError is a server's refusal because the token lacks access: a 403 whose
// Bearer challenge says error="insufficient_scope" (MCP authorization, "Runtime Insufficient
// Scope Errors"). Scopes are the ones the server says this request needs; the spec makes them
// authoritative for it. Callers decide what to do: an OAuth connector can be re-authorized for
// them (step-up), a header token can't.
type InsufficientScopeError struct {
	ServerID    uuid.UUID
	Method      string
	Scopes      []string
	Description string
}

func (e *InsufficientScopeError) Error() string {
	msg := fmt.Sprintf("mcp server needs more access for %s", e.Method)
	if len(e.Scopes) > 0 {
		msg += " (scopes: " + strings.Join(e.Scopes, " ") + ")"
	}
	if e.Description != "" {
		msg += ": " + e.Description
	}
	return msg
}

// insufficientScopeFrom reads a 403's challenge; nil when it isn't an insufficient_scope one.
func insufficientScopeFrom(serverID uuid.UUID, method string, header http.Header) *InsufficientScopeError {
	for _, h := range header.Values("WWW-Authenticate") {
		params, ok := bearerchallenge.Params(h)
		if !ok {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(params["error"]), "insufficient_scope") {
			return nil
		}
		return &InsufficientScopeError{
			ServerID:    serverID,
			Method:      method,
			Scopes:      strings.Fields(params["scope"]),
			Description: strings.TrimSpace(params["error_description"]),
		}
	}
	return nil
}
