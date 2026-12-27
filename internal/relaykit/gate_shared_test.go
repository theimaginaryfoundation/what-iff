package relaykit

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// People in a channel must not get at the notes the owner's other threads go by unless the owner
// said so: a thread in a shared sandbox needs the acknowledgement, one that is only in a folder doesn't.
func TestThreadOpen_SharedSandboxNeedsTheAcknowledgement(t *testing.T) {
	group := uuid.New()
	inFolder := &models.Chat{ContextScope: models.ContextScopeSandbox, GroupID: &group, GroupContextScope: models.ContextScopeAccount}
	shared := &models.Chat{ContextScope: models.ContextScopeSandbox, GroupID: &group, GroupContextScope: models.ContextScopeSandbox}
	const notSandboxed = "not sandboxed"

	var recorded string
	withdrawn := false
	gate := func(chat *models.Chat, acknowledged bool, lastError *string) Gate {
		return Gate{Chat: chat, Acknowledged: acknowledged, LastError: lastError, Warning: notSandboxed,
			SetLastError: func(msg string) { recorded = msg }, Withdraw: func() { withdrawn = true }}
	}
	require.True(t, ThreadOpen(gate(inFolder, false, nil)))
	require.False(t, ThreadOpen(gate(shared, false, nil)))
	require.Equal(t, sharedSandboxWarning, recorded)
	require.True(t, ThreadOpen(gate(shared, true, &recorded)))
	require.Empty(t, recorded, "acknowledging it clears the warning")
	require.False(t, withdrawn, "the acknowledgement is still needed, so it stays")

	// A warning recorded before its wording changed is cleared too; an error that isn't one stays.
	older, other := "Paused: this thread is no longer sandboxed. Sandbox it again.", "The app was uninstalled."
	recorded = "unchanged"
	require.True(t, ThreadOpen(gate(shared, true, &other)))
	require.Equal(t, "unchanged", recorded)
	require.True(t, ThreadOpen(gate(shared, true, &older)))
	require.Empty(t, recorded)

	// The shared sandbox is deleted: the thread is on its own again.
	stale := sharedSandboxWarning
	recorded = "unchanged"
	require.True(t, ThreadOpen(gate(inFolder, true, &stale)))
	require.Empty(t, recorded)
	require.True(t, withdrawn)

	require.Equal(t, sharedSandboxBindMsg, UnacknowledgedBindMsg(shared, notSandboxed))
	require.Equal(t, notSandboxed, UnacknowledgedBindMsg(inFolder, notSandboxed))
}
