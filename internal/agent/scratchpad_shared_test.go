package agent

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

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

// The pass that shortens an overlong scratchpad continues from one chat's conversation, so in a
// shared sandbox it is told the same.
func TestSummarizeScratchpad_SharedSandbox(t *testing.T) {
	t.Parallel()
	srv, reqs := capturingResponsesServer(t, responseTextJSONBody("resp_2", "shorter"))
	a := &Agent{logger: zap.NewNop(), OpenAIProvider: newHTTPTestOpenAIProvider(srv.URL)}
	group, response := uuid.New(), "resp_1"
	for scope, told := range map[models.ContextScope]bool{models.ContextScopeSandbox: true, models.ContextScopeAccount: false} {
		chat := &models.Chat{PersonalityID: uuid.New(), ContextScope: models.ContextScopeSandbox, GroupID: &group, GroupContextScope: scope}
		_, err := a.summarizeScratchpad(withTestUtilityModels(context.Background()), uuid.New(), &response, &chatContext{chat: chat}, "the notes")
		require.NoError(t, err)
		all := reqs()
		sent := fmt.Sprint(all[len(all)-1]["input"])
		require.Contains(t, sent, "the notes")
		require.Equal(t, told, strings.Contains(sent, sharedScratchpadUpdateNote[:40]), scope)
	}
}
