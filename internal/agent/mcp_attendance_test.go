package agent

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// The turn's MCP sessions claim only what the turn can do, and the elicitation handler follows
// the same rule (ADR 0x058 §1–2).
func TestMCPSessions_ClaimFollowsAttendance(t *testing.T) {
	a := &Agent{}

	unattended := &chatContext{}
	assert.Equal(t, mcpclient.ClientFeatures{}, sessionStateFromChatContext(unattended).ClientFeatures(),
		"a relay, job or subagent turn claims nothing")
	ctx := context.Background()
	assert.Equal(t, ctx, a.elicitationContext(ctx, unattended), "and gets no elicitation handler")

	attended := &chatContext{promptJob: &models.Job{}}
	assert.Equal(t, mcpclient.AttendedFeatures, sessionStateFromChatContext(attended).ClientFeatures())
	assert.NotEqual(t, ctx, a.elicitationContext(ctx, attended))

	assert.Nil(t, sessionStateFromChatContext(nil))
	assert.False(t, (*chatContext)(nil).attended())
}

// A turn whose discovery ran before it knew it was attended does not keep the session opened
// without its claims.
func TestMCPSessions_AttendanceSetAfterDiscoveryResetsSessions(t *testing.T) {
	chatCtx := &chatContext{}
	sessions := sessionStateFromChatContext(chatCtx)
	sessions["server-1"] = "unattended-session"

	chatCtx.promptJob = &models.Job{}
	sessions = sessionStateFromChatContext(chatCtx)
	assert.Equal(t, mcpclient.AttendedFeatures, sessions.ClientFeatures())
	assert.NotContains(t, sessions, "server-1")
}

func TestAppViewSessions_ShowViewsButCannotAsk(t *testing.T) {
	assert.Equal(t, mcpclient.ClientFeatures{Views: true}, appViewSessions().ClientFeatures())
}
