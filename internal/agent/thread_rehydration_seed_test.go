package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
)

// A thread too long to read whole seeds memories from its start, middle and newest part, not just
// from the chunks that come first.
func TestExtractAndStoreImportedMemories_ALongThreadSeedsFromItsNewestPart(t *testing.T) {
	part := regexp.MustCompile(`PART-\d`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "embeddings") {
			_, _ = w.Write([]byte(`{"object":"list","data":[{"object":"embedding","index":0,"embedding":[]}],"model":"m","usage":{"prompt_tokens":1,"total_tokens":1}}`))
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var out models.ExtractedMemoryResponse
		for i := range 20 {
			out.Memories = append(out.Memories, models.ExtractedMemory{Content: fmt.Sprintf("%s fact %d", part.Find(raw), i), Scope: "Chat", Confidence: "high"})
		}
		body, _ := json.Marshal(out)
		escaped, _ := json.Marshal(string(body))
		_, _ = w.Write([]byte(responseTextJSONBody("resp_seed", strings.Trim(string(escaped), `"`))))
	}))
	defer srv.Close()

	a, _, client, userID, chat := newSkillsAgentFixture(t)
	oai := openai.NewClient(option.WithBaseURL(srv.URL), option.WithAPIKey("test-key"), option.WithMaxRetries(0))
	a.OpenAIProvider = newHTTPTestOpenAIProvider(srv.URL)
	a.memoryTool = tools.NewVectorStoreMemoryTool(a.ds, &oai, zap.NewNop())

	var msgs []models.ChatMessage
	for i := range 5 {
		msgs = append(msgs, models.ChatMessage{
			Message: fmt.Sprintf("PART-%d %s", i, strings.Repeat("x", rehydrationChunkChars-200)),
			Origin:  models.MessageOriginUser, SentAt: time.Now().Add(time.Duration(i) * time.Minute),
		})
	}
	a.extractAndStoreImportedMemories(withTestUtilityModels(context.Background()), userID, chat.ID, msgs)

	perPart := map[string]int{}
	for _, m := range client.Memory.Query().AllX(context.Background()) {
		perPart[part.FindString(m.Content)]++
	}
	require.Equal(t, map[string]int{"PART-0": 10, "PART-2": 10, "PART-4": 10}, perPart)
}

// Seeding is extra work on a thread that is already ready: a panic in it must not reach the caller,
// which would mark the thread failed and summarize and seed it again.
func TestExtractAndStoreImportedMemories_APanicStaysInside(t *testing.T) {
	a, _, _, userID, chat := newSkillsAgentFixture(t)
	a.memoryTool = &tools.VectorStoreMemoryTool{}
	a.OpenAIProvider = nil
	a.ds = nil
	require.NotPanics(t, func() {
		a.extractAndStoreImportedMemories(withTestUtilityModels(context.Background()), userID, chat.ID, turnMsgs(2))
	})
}

// A branch of a long import is summarized on its first use like an import, but not mined for
// memories: the thread it was taken from already was, and a second copy would only repeat them.
func TestRunThreadRehydration_ABranchIsSummarizedButNotSeeded(t *testing.T) {
	for source, seeds := range map[string]bool{"": false, "openai": true} {
		t.Run("source="+source, func(t *testing.T) {
			a, _, client, userID, chat := newSkillsAgentFixture(t)
			ctx := withTestUtilityModels(context.Background())
			for _, m := range turnMsgs(20) {
				require.NoError(t, client.ChatMessage.Create().SetChatID(chat.ID).SetMessage(m.Message).
					SetOrigin(chatmessage.Origin(m.Origin)).SetSentAt(m.SentAt).Exec(ctx))
			}
			require.NoError(t, client.Chat.UpdateOneID(chat.ID).SetSource(source).
				SetRehydrationState(models.RehydrationStateStale).Exec(ctx))
			rec := newLLMRecorder(t, "the story so far")
			a.OpenAIProvider = newHTTPTestOpenAIProvider(rec.srv.URL)
			oai := openai.NewClient(option.WithBaseURL(rec.srv.URL), option.WithAPIKey("test-key"), option.WithMaxRetries(0))
			a.memoryTool = tools.NewVectorStoreMemoryTool(a.ds, &oai, zap.NewNop())

			require.Equal(t, telemetry.JobOutcomeSuccess, a.runThreadRehydration(ctx, userID, chat.ID, uuid.New()))

			row := client.Chat.GetX(ctx, chat.ID)
			require.Equal(t, "the story so far", row.CheckpointSummary)
			require.Equal(t, models.RehydrationStateReady, row.RehydrationState)
			extractions := 0
			for _, req := range rec.requests(t) {
				if instructions, _ := req["instructions"].(string); strings.Contains(instructions, importMemoryExtractionInstructions) {
					extractions++
				}
			}
			require.Equal(t, seeds, extractions > 0, "memory extraction calls: %d", extractions)
		})
	}
}
