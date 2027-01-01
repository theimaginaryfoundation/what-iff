package agent

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Meta refuses a request that sets stop, so it is left out and the reply is cut at the first stop
// sequence instead. An effort is sent though none was chosen.
func TestCompleteOn_MetaCutsAtStop(t *testing.T) {
	t.Parallel()
	rec := newChatCompletionsRecorder(t, http.StatusOK, chatCompletionTextBody("one END two"))
	a := newSubagentChatCompletionsAgent(rec.srv.URL)

	out, err := a.completeOn(context.Background(), utilityTarget{name: "muse-ember-1.1", provider: string(models.ModelProviderMeta)}, models.CompletionRequest{
		Messages: completionMessages, Stop: []string{"END"},
	})
	require.NoError(t, err)
	require.Equal(t, "one ", out.Text)
	require.Equal(t, models.CompletionFinishStop, out.FinishReason)
	require.NotContains(t, rec.bodies[0], "stop")
	require.Equal(t, "low", rec.bodies[0]["reasoning_effort"])
}

// A Muse sub-agent call is streamed (Meta times out long non-streamed ones), and an effort above
// low is reported for metering.
func TestCallSubagentModel_MetaStreamsAndReportsTheEffort(t *testing.T) {
	t.Parallel()
	for effort, want := range map[models.ReasoningEffort]struct {
		sent     string
		reported models.ReasoningEffort
	}{
		"":                         {"low", ""},
		models.ReasoningEffortOff:  {"low", ""},
		models.ReasoningEffortHigh: {"high", models.ReasoningEffortHigh},
	} {
		t.Run("effort "+string(effort), func(t *testing.T) {
			t.Parallel()
			ds, mock, cleanup := newTestDatastore(t)
			defer cleanup()
			expectModelRow(mock, "muse-ember-1.1", "meta", true)
			rec := newChatCompletionsRecorder(t, http.StatusOK, chatCompletionTextBody("hi"))
			a := newSubagentChatCompletionsAgent(rec.srv.URL)
			a.ds = ds

			ctx := withSubagentReasoningEffort(context.Background(), effort)
			out, err := a.callSubagentModel(ctx, uuid.New(), "muse-ember-1.1", buildSubagentModelContext("", "", "", "hi"), nil, false)
			require.NoError(t, err)
			require.Equal(t, "hi", out.Output)
			require.Equal(t, true, rec.bodies[0]["stream"])
			require.Equal(t, want.sent, rec.bodies[0]["reasoning_effort"])
			require.Equal(t, want.reported, out.ReasoningEffort)
		})
	}
}

// A model enabled on an account's own Meta connection is stored with Meta as its provider, so it
// takes the built-in path, with the account's key, and gets every Meta rule there: the connection
// adapter, which has none, is never used for it.
func TestMetaConnectionModel_GetsTheMetaRules(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newConnectionFixture(t)
	conn, err := f.ent.ProviderConnection.Create().SetUserID(f.alice).SetPreset("meta").SetBuiltin("meta").SetName("Meta").Save(ctx)
	require.NoError(t, err)
	m, err := f.ent.Model.Create().SetName("muse-ember-1.1").SetDisplayName("Muse").SetDescription("").
		SetProvider("meta").SetConnectionID(conn.ID).SetToolSupport(true).Save(ctx)
	require.NoError(t, err)
	rec := newChatCompletionsRecorder(t, http.StatusOK, chatCompletionTextBody("one END two"))
	f.a.keyResolver = accountKeys{}
	f.a.MetaProvider = newSubagentChatCompletionsAgent(rec.srv.URL).MetaProvider

	out, err := f.a.Complete(ctx, models.CompletionRequest{UserID: f.alice, ModelID: m.ID, Messages: completionMessages, Stop: []string{"END"}})
	require.NoError(t, err)
	require.Equal(t, "one ", out.Text)
	require.NotContains(t, rec.bodies[0], "stop")
	require.Equal(t, "low", rec.bodies[0]["reasoning_effort"])

	caps, err := f.a.subagentCapabilitiesFor(ctx, f.alice, m.ID, m.Name)
	require.NoError(t, err)
	_, err = f.a.callSubagentModelWithCaps(withSubagentReasoningEffort(ctx, models.ReasoningEffortHigh), f.alice, caps, m.Name, buildSubagentModelContext("", "", "", "hi"), nil, false)
	require.NoError(t, err)
	require.Equal(t, true, rec.bodies[1]["stream"])
	require.Equal(t, "high", rec.bodies[1]["reasoning_effort"])
}

// Meta's structured output refuses recursive schemas and more than 10 levels of nesting. Every
// utility call can be pointed at a Muse model, so every utility schema has to fit.
func TestUtilitySchemasFitMetaLimits(t *testing.T) {
	t.Parallel()
	const maxDepth = 10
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
		require.LessOrEqual(t, schemaDepth(t, name, schema), maxDepth, name)
	}
}

// schemaDepth is how many levels of schemas v nests, failing on the keywords Meta's strict subset
// refuses.
func schemaDepth(t *testing.T, name string, v map[string]any) int {
	t.Helper()
	for _, k := range []string{"$ref", "oneOf", "allOf"} {
		require.NotContains(t, v, k, name)
	}
	deepest := 0
	descend := func(child any) {
		if m, ok := child.(map[string]any); ok {
			deepest = max(deepest, schemaDepth(t, name, m))
		}
	}
	if props, ok := v["properties"].(map[string]any); ok {
		for _, p := range props {
			descend(p)
		}
	}
	descend(v["items"])
	if anyOf, ok := v["anyOf"].([]any); ok {
		for _, s := range anyOf {
			descend(s)
		}
	}
	return deepest + 1
}
