package agent

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// A sandboxed chat's checkpoint updates its own sandbox scratchpad, starting from that scratchpad,
// and never reads or writes the personality's.
func TestUpdateScratchpadClaude_SandboxedChatUpdatesItsOwnScratchpad(t *testing.T) {
	for name, tc := range map[string]struct {
		sandboxNotes string
		wantPrompt   string
	}{
		"an existing sandbox scratchpad is updated": {sandboxNotes: "sandbox notes", wantPrompt: scratchpadUpdatePrompt},
		// The personality has notes, but the sandbox does not: it starts its own.
		"an empty sandbox scratchpad is created": {sandboxNotes: "", wantPrompt: scratchpadInitialPrompt},
	} {
		t.Run(name, func(t *testing.T) {
			a, _, client, userID, chat := newSkillsAgentFixture(t)
			ctx := withTestUtilityModels(context.Background())
			p, err := client.Personality.Create().SetName("Ada").SetSystemPrompt("You are Ada.").
				SetScratchpad("PERSONALITY NOTES").SetUserID(userID).Save(ctx)
			require.NoError(t, err)
			require.NoError(t, client.Chat.UpdateOneID(chat.ID).SetPersonalityID(p.ID).
				SetContextScope(entchat.ContextScopeSandbox).Exec(ctx))
			if tc.sandboxNotes != "" {
				require.NoError(t, a.ds.UpdateSandboxScratchpad(ctx, userID, chat.ID, p.ID, tc.sandboxNotes))
			}
			chat.PersonalityID = p.ID
			chat.SystemPrompt = "You are Ada."
			chat.ContextScope = models.ContextScopeSandbox
			chat.Scratchpad = tc.sandboxNotes

			rec := newLLMRecorder(t, "updated sandbox notes")
			a.ClaudeProvider = newHTTPTestClaudeProvider(rec.srv.URL)
			a.OpenAIProvider = newHTTPTestOpenAIProvider(rec.srv.URL)

			upd, err := a.updateScratchpadClaude(ctx, userID, &chatContext{chat: chat}, &provider.ModelContext{})
			require.NoError(t, err)
			require.Equal(t, "updated sandbox notes", upd.Content)

			reqs := rec.requests(t)
			require.Len(t, reqs, 1)
			sent, err := json.Marshal(reqs[0])
			require.NoError(t, err)
			require.Contains(t, string(sent), jsonEscaped(t, tc.wantPrompt))
			require.NotContains(t, string(sent), "PERSONALITY NOTES")

			got, err := a.ds.GetSandboxScratchpad(ctx, userID, chat.ID, p.ID)
			require.NoError(t, err)
			require.Equal(t, "updated sandbox notes", got)
			stored, err := client.Personality.Get(ctx, p.ID)
			require.NoError(t, err)
			require.Equal(t, "PERSONALITY NOTES", stored.Scratchpad, "the personality's scratchpad is untouched")
		})
	}
}
