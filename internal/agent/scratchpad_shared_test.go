package agent

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// The update sees one conversation. In a shared sandbox it is told to keep what the others wrote,
// whichever prompt asks for the update; a sandboxed chat on its own is asked as before.
func TestScratchpadUpdateRequest_SharedSandbox(t *testing.T) {
	t.Parallel()
	group := uuid.New()
	a := &Agent{}
	for name, p := range map[string]*models.Personality{
		"What Iff's prompt":     {Scratchpad: "stored"},
		"the personality's own": {Scratchpad: "stored", ScratchpadUpdatePrompt: "Personality's own."},
		"the first scratchpad":  {},
	} {
		alone := &models.Chat{ContextScope: models.ContextScopeSandbox, Scratchpad: "seen", GroupID: &group, GroupContextScope: models.ContextScopeAccount}
		shared := *alone
		shared.GroupContextScope = models.ContextScopeSandbox
		asked := a.scratchpadUpdateRequest(context.Background(), &shared, p)
		require.Contains(t, asked, sharedScratchpadUpdateNote, name)
		require.Contains(t, asked, buildUpdateScratchpadPrompt(p, ""), name)
		require.NotContains(t, a.scratchpadUpdateRequest(context.Background(), alone, p), sharedScratchpadUpdateNote, name)
	}
}
