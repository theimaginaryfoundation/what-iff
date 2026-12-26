package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"image/color"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// sameTurnFetchAgent is an agent that can generate an image and run find_context. Its recall tool
// has no datastore: a fetch that reached the store would panic, so the tests also prove that a
// file made this turn is served without one.
func sameTurnFetchAgent(t *testing.T) *Agent {
	t.Helper()
	gen := &fakeImageGenerator{provider: models.ModelProviderOpenAI, image: provider.GeneratedImage{
		Base64:   base64.StdEncoding.EncodeToString(testPNG(t, 4, 4, color.White)),
		MIMEType: "image/png",
	}}
	a := &Agent{logger: zap.NewNop(), imageGenerators: map[models.ModelProvider]provider.ImageGenerator{models.ModelProviderOpenAI: gen}}
	a.testHooks.ImageGenerationPreference = preferring(models.ModelProviderOpenAI)
	a.recallTool = agenttools.NewRecallTool(nil, nil, nil, nil, zap.NewNop())
	return a
}

func generatedImageName(t *testing.T, out string) string {
	t.Helper()
	var res generateImageToolResult
	require.NoError(t, json.Unmarshal([]byte(out), &res))
	require.True(t, res.Success, out)
	require.Len(t, res.Images, 1)
	return res.Images[0].Name
}

func fetchUse(id, name string) provider.ToolUse {
	in, _ := json.Marshal(map[string]string{"mode": "fetch", "target": name})
	return provider.ToolUse{ID: id, Name: agenttools.RecallToolSpec.Name, Input: in}
}

// what-iff#547: an image generate_image made is found by find_context's fetch mode in the same turn,
// on the next round, before the reply (and with it the file) is saved.
func TestSameTurn_GenerateImageThenFetchByName(t *testing.T) {
	a := sameTurnFetchAgent(t)
	chat := &models.Chat{ID: uuid.New(), UserID: uuid.New(), PersonalityID: uuid.New()}
	chatCtx := offering(&chatContext{chat: chat, modelVisionSupport: true}, agenttools.GenerateImageToolSpec.Name, agenttools.RecallToolSpec.Name)

	results, _, made := a.executeToolUses(context.Background(), chatCtx, 0, []provider.ToolUse{{
		ID: "gen", Name: agenttools.GenerateImageToolSpec.Name, Input: []byte(`{"prompt":"a lighthouse","filename_prefix":"lighthouse"}`),
	}})
	require.Len(t, results, 1)
	require.False(t, results[0].IsErr, results[0].Output)
	require.Len(t, made, 1)
	require.Equal(t, uuid.Nil, made[0].ID, "not stored until the reply is")
	name := generatedImageName(t, results[0].Output)

	results, _, fetched := a.executeToolUses(context.Background(), chatCtx, 1, []provider.ToolUse{fetchUse("fetch", name)})
	require.Len(t, results, 1)
	require.False(t, results[0].IsErr, results[0].Output)
	require.NotContains(t, results[0].Output, "No file exactly named")
	require.Len(t, results[0].Images, 1, "the model sees the image it fetched")
	require.Len(t, fetched, 1)
	require.True(t, fetched[0].ContextOnly, "a look at the image, not a second copy for the reply")
	require.Equal(t, uuid.Nil, fetched[0].ID, "saveAgentResponse links ContextOnly files by ID only, so this one is not stored twice")
	require.Equal(t, made[0].FileContent, fetched[0].FileContent)
}

// Shared, not generate_image-specific: a file any tool returned (an MCP tool's image or blob, a
// build's tool) is reachable the same way, here within one round (the model asked for both calls
// at once; they run in order).
func TestSameTurn_AnyToolsFileIsFetchable(t *testing.T) {
	prevExtra := extraToolHandlersForChat
	t.Cleanup(func() { extraToolHandlersForChat = prevExtra })
	extraToolHandlersForChat = func(_ *Agent, _ *models.Chat) map[string]ExtraToolHandler {
		return map[string]ExtraToolHandler{
			"fake_export": func(context.Context, []byte) (string, []*models.FileAttachment, error) {
				return `{"ok":true}`, []*models.FileAttachment{{Name: "export.csv", FileType: "text/csv", FileContent: base64.StdEncoding.EncodeToString([]byte("a,b\n1,2"))}}, nil
			},
		}
	}
	a := sameTurnFetchAgent(t)
	chat := &models.Chat{ID: uuid.New(), UserID: uuid.New(), PersonalityID: uuid.New()}
	chatCtx := offering(&chatContext{chat: chat}, "fake_export", agenttools.RecallToolSpec.Name)

	results, _, atts := a.executeToolUses(context.Background(), chatCtx, 0, []provider.ToolUse{
		{ID: "x", Name: "fake_export", Input: []byte(`{}`)},
		fetchUse("fetch", "export.csv"),
	})
	require.Len(t, results, 2)
	require.False(t, results[1].IsErr, results[1].Output)
	require.Contains(t, results[1].Output, `a,b\n1,2`)
	require.Len(t, atts, 1, "only the export itself rides the reply")
	require.Equal(t, "export.csv", atts[0].Name)
}

// A file find_context fetched (ContextOnly) is already stored; it is not remembered as one the
// turn made, so it is neither offered back as pending nor saved again.
func TestRememberTurnFiles_SkipsContextOnly(t *testing.T) {
	c := &chatContext{}
	c.rememberTurnFiles([]*models.FileAttachment{
		{Name: "fetched.png", FileType: "image/png", FileContent: "aGk=", ContextOnly: true},
		{Name: "made.png", FileType: "image/png", FileContent: "aGk="},
		{Name: "empty.txt", FileType: "text/plain"},
		nil,
	})
	pending := c.pendingTurnFiles()
	require.Len(t, pending, 1)
	require.Equal(t, "made.png", pending[0].Name)
	require.Nil(t, c.turnImage("fetched.png"))
	require.NotNil(t, c.turnImage("MADE.png"))
}

// The use case behind what-iff#547: the agent files and renames an image it just made, in the same
// turn. move_files edits the attachment the reply will save, so the saved row carries the new name
// and folder, and later calls this turn find it by the new name.
func TestSameTurn_MoveFilesRenamesAndFilesAnImageMadeThisTurn(t *testing.T) {
	a := sameTurnFetchAgent(t)
	a.moveFilesTool = agenttools.NewMoveFilesTool(nil, zap.NewNop()) // nothing stored yet: the store is never reached
	chat := &models.Chat{ID: uuid.New(), UserID: uuid.New(), PersonalityID: uuid.New()}
	chatCtx := offering(&chatContext{chat: chat}, agenttools.GenerateImageToolSpec.Name, agenttools.MoveFilesToolSpec.Name, agenttools.RecallToolSpec.Name)

	results, _, made := a.executeToolUses(context.Background(), chatCtx, 0, []provider.ToolUse{{
		ID: "gen", Name: agenttools.GenerateImageToolSpec.Name, Input: []byte(`{"prompt":"a self-portrait"}`),
	}})
	require.Len(t, made, 1)
	name := generatedImageName(t, results[0].Output)

	in, _ := json.Marshal(map[string]any{"ids": []string{name}, "name": "vix-self-portrait", "folder": "Vix/Portraits"})
	results, _, _ = a.executeToolUses(context.Background(), chatCtx, 1, []provider.ToolUse{{ID: "mv", Name: agenttools.MoveFilesToolSpec.Name, Input: in}})
	require.Len(t, results, 1)
	require.False(t, results[0].IsErr, results[0].Output)
	require.Contains(t, results[0].Output, `"success":true`)

	require.Equal(t, "vix-self-portrait.png", made[0].Name, "the attachment the reply saves is renamed")
	require.Equal(t, "vix/portraits", made[0].Folder, "and filed in the folder it will be saved in")

	results, _, fetched := a.executeToolUses(context.Background(), chatCtx, 2, []provider.ToolUse{fetchUse("fetch", "vix-self-portrait.png")})
	require.False(t, results[0].IsErr, results[0].Output)
	require.Len(t, fetched, 1, "found under its new name")
	require.NotNil(t, chatCtx.turnImage("vix-self-portrait.png"), "reference_images finds it under the new name too")
}
