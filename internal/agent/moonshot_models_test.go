package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/openai/openai-go/v3"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// A model an account enabled on its own connection to Moonshot goes through Moonshot's own path,
// not the generic connection adapter, so its effort, streaming and tool rules hold there too.
func TestMoonshotConnectionModelTakesMoonshotsPath(t *testing.T) {
	t.Parallel()
	connID := uuid.New()
	m := &models.Model{Name: "kimi-k3.1-pro", Provider: string(models.ModelProviderMoonshot), ConnectionID: &connID}
	a := newSubagentChatCompletionsAgent("http://unused.invalid")
	a.keyResolver = accountKeys{}
	a.connections = ConnectionResolverFunc(func(context.Context, uuid.UUID, uuid.UUID) (ConnectionEndpoint, error) {
		t.Error("a built-in provider's connection is not resolved to an endpoint")
		return ConnectionEndpoint{}, nil
	})

	conn, err := a.connectionFor(context.Background(), uuid.New(), m)
	require.NoError(t, err)
	require.Nil(t, conn)

	adapter, err := a.openAIChatCompletionsAdapter(&chatContext{model: m.Name, modelProvider: m.Provider, connection: conn},
		openai.ChatCompletionNewParams{Model: m.Name}, nil, nil)
	require.NoError(t, err)
	require.IsType(t, &provider.MoonshotAdapter{}, adapter)
}

// A Kimi request carries the raised output cap and tools marked not strict, and never thinking or a
// sampling parameter, which K3 does not take.
func TestRunSubagentChatCompletions_MoonshotRequest(t *testing.T) {
	t.Parallel()
	rec := newChatCompletionsRecorder(t, http.StatusOK, chatCompletionTextBody("hi"))
	a := newSubagentChatCompletionsAgent(rec.srv.URL)

	_, err := a.runSubagentChatCompletions(context.Background(), uuid.New(), subagentModelCapabilities{Provider: "moonshot", ToolSupport: true},
		"kimi-k3", buildSubagentModelContext("", "", "", "hi"), subagentTestSpecs(), nil, false)
	require.NoError(t, err)
	body := rec.bodies[0]
	require.EqualValues(t, provider.ReasoningMaxOutputTokens, body["max_completion_tokens"])
	for _, k := range []string{"thinking", "temperature", "top_p", "n", "presence_penalty", "frequency_penalty", "max_tokens"} {
		require.NotContains(t, body, k)
	}
	fn := body["tools"].([]any)[0].(map[string]any)["function"].(map[string]any)
	require.Equal(t, false, fn["strict"])
	require.Contains(t, fn, "parameters", "Moonshot requires it")
}

// A Kimi sub-agent call is streamed (it always reasons first, and Moonshot ends long non-streamed
// calls), and an effort above low is reported for metering.
func TestCallSubagentModel_MoonshotStreamsAndReportsTheEffort(t *testing.T) {
	t.Parallel()
	for effort, want := range map[models.ReasoningEffort]struct {
		sent     string
		reported models.ReasoningEffort
	}{
		"":                           {"low", ""},
		models.ReasoningEffortOff:    {"low", ""},
		models.ReasoningEffortMedium: {"high", models.ReasoningEffortMedium},
		models.ReasoningEffortHigh:   {"max", models.ReasoningEffortHigh},
	} {
		t.Run("effort "+string(effort), func(t *testing.T) {
			t.Parallel()
			ds, mock, cleanup := newTestDatastore(t)
			defer cleanup()
			expectModelRow(mock, "kimi-k3", "moonshot", true)
			rec := newChatCompletionsRecorder(t, http.StatusOK, chatCompletionTextBody("hi"))
			a := newSubagentChatCompletionsAgent(rec.srv.URL)
			a.ds = ds

			ctx := withSubagentReasoningEffort(context.Background(), effort)
			out, err := a.callSubagentModel(ctx, uuid.New(), "kimi-k3", buildSubagentModelContext("", "", "", "hi"), nil, false)
			require.NoError(t, err)
			require.Equal(t, "hi", out.Output)
			require.Equal(t, true, rec.bodies[0]["stream"])
			require.Equal(t, want.sent, rec.bodies[0]["reasoning_effort"])
			require.Equal(t, want.reported, out.ReasoningEffort)
		})
	}
}

// Moonshot refuses a stop sequence over 32 bytes, so a long one is left out and the reply is cut
// here instead; the short ones are still sent.
func TestCompleteOn_MoonshotLongStop(t *testing.T) {
	t.Parallel()
	const long = "=== end of the requested section ==="
	rec := newChatCompletionsRecorder(t, http.StatusOK, chatCompletionTextBody("one "+long+" two"))
	a := newSubagentChatCompletionsAgent(rec.srv.URL)

	out, err := a.completeOn(context.Background(), utilityTarget{name: "kimi-k3", provider: string(models.ModelProviderMoonshot)}, models.CompletionRequest{
		Messages: completionMessages, Stop: []string{"END", long},
	})
	require.NoError(t, err)
	require.Equal(t, "one ", out.Text)
	require.Equal(t, models.CompletionFinishStop, out.FinishReason)
	require.Equal(t, []any{"END"}, rec.bodies[0]["stop"])
	require.Equal(t, "low", rec.bodies[0]["reasoning_effort"])
}

// Moonshot's structured output takes a subset of JSON Schema
// (github.com/MoonshotAI/walle, docs/mfjs-spec.md). Every utility call can be pointed at a Kimi
// model, so every utility schema has to be in it.
func TestUtilitySchemasFitMoonshotsSubset(t *testing.T) {
	t.Parallel()
	for name, schema := range map[string]map[string]any{
		"expression pick":     expressionPickStructuredSchema,
		"personality":         generatePersonalitySchema,
		"memory extraction":   memoryExtractionSchema,
		"relay extraction":    relayMemoryExtractionSchema,
		"checkpoint memories": checkpointMemoryExtractionSchema,
		"memory query":        memoryQuerySchema,
		"memory merge":        memoryMergeGroupingSchema,
		"mood":                moodAutoSelectSchema,
		"retrieval plan":      retrievalPlanSchema,
	} {
		raw, err := json.Marshal(schema)
		require.NoError(t, err)
		var v map[string]any
		require.NoError(t, json.Unmarshal(raw, &v))
		requireMoonshotSchema(t, name, name, v)
	}
}

func requireMoonshotSchema(t *testing.T, root, path string, v map[string]any) {
	t.Helper()
	for k, val := range v {
		if path == root && (k == "$id" || k == "$schema") {
			continue // about the document, not a constraint: $id is allowed here, $schema ignored
		}
		require.True(t, slices.Contains([]string{"type", "description", "default", "properties", "required", "additionalProperties", "items", "enum", "anyOf"}, k), "%s: %s", path, k)
		switch k {
		case "type":
			require.IsType(t, "", val, "%s: one type, not a list", path)
		case "properties":
			for name, p := range val.(map[string]any) {
				requireMoonshotSchema(t, root, path+"."+name, p.(map[string]any))
			}
		case "items":
			requireMoonshotSchema(t, root, path+"[]", val.(map[string]any))
		case "anyOf":
			for _, s := range val.([]any) {
				requireMoonshotSchema(t, root, path+"|", s.(map[string]any))
			}
		case "enum":
			for _, e := range val.([]any) {
				require.IsType(t, "", e, path)
			}
		}
	}
}
