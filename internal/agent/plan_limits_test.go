package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/planlimits"
	"github.com/theimaginaryfoundation/what-iff/internal/providerkeys"
	"go.uber.org/zap"
)

type fixedPlan struct {
	limits planlimits.Limits
	err    error
}

func (p fixedPlan) Limits(context.Context, uuid.UUID) (planlimits.Limits, error) {
	return p.limits, p.err
}

// linkPlan sets the process-wide provider, so tests using it must not be parallel.
func linkPlan(t *testing.T, p planlimits.Provider) {
	t.Helper()
	old := planlimits.Active
	planlimits.Active = p
	t.Cleanup(func() { planlimits.Active = old })
}

// Every way a user can run a model refuses one their plan does not include, before anything is sent
// or metered, and as "not on your plan" rather than "out of credits".
func TestPlanLimits_EveryModelEntryPointRefuses(t *testing.T) {
	f := newConnectionFixture(t)
	ctx := context.Background()
	require.NoError(t, f.catalog.Update().SetSubscriptionTier("ultra").Exec(ctx))
	meter := &recordingMeter{allow: true}
	f.a.meter = meter
	linkPlan(t, fixedPlan{limits: planlimits.Limits{MaxModelTier: models.ModelSubscriptionTierHigh}})

	t.Run("chat, jobs, webhooks and relays (one shared turn context)", func(t *testing.T) {
		chat, err := f.ent.Chat.Create().SetName("c").SetOwnerID(f.alice).SetModelID(f.catalog.ID).Save(ctx)
		require.NoError(t, err)
		m, err := f.a.ds.GetModelByName(ctx, f.catalog.Name)
		require.NoError(t, err)
		_, err = f.a.prepareChatContextOn(ctx, f.alice, &models.ChatMessage{ChatID: chat.ID}, nil, m, nil)
		require.ErrorIs(t, err, planlimits.ErrModelNotInPlan)
		require.Equal(t, models.ErrCodeModelNotInPlan, failureCode(err))
	})
	t.Run("plugin completions", func(t *testing.T) {
		_, err := f.a.Complete(ctx, models.CompletionRequest{UserID: f.alice, ModelID: f.catalog.ID,
			Messages: []models.CompletionMessage{{Role: models.CompletionRoleUser, Text: "hi"}}})
		require.ErrorIs(t, err, planlimits.ErrModelNotInPlan)
	})
	t.Run("sub-agents", func(t *testing.T) {
		chat := &models.Chat{ID: uuid.New(), UserID: f.alice}
		out, err := f.a.runSubagentTool(ctx, &chatContext{model: f.catalog.Name, chat: chat}, []byte(`{"message":"hi","model":"`+f.catalog.Name+`"}`))
		require.NoError(t, err)
		var res runSubagentToolResult
		require.NoError(t, json.Unmarshal([]byte(out), &res))
		require.False(t, res.Success)
		require.Contains(t, res.Error, "isn't on your plan")
	})
	t.Run("a chat whose model was removed", func(t *testing.T) {
		chat, err := f.ent.Chat.Create().SetName("gone").SetOwnerID(f.alice).SetModelID(f.catalog.ID).Save(ctx)
		require.NoError(t, err)
		require.NoError(t, f.catalog.Update().SetDeleted(true).Exec(ctx))
		parent, err := f.a.ds.GetChat(ctx, f.alice, chat.ID)
		require.NoError(t, err)
		resolved := f.a.resolveModelForChat(ctx, parent)
		require.NotEmpty(t, resolved.name)
		require.Nil(t, resolved.row, "runs on a name alone")
		_, err = f.a.prepareChatContext(ctx, f.alice, &models.ChatMessage{ChatID: chat.ID}, nil)
		require.ErrorIs(t, err, planlimits.ErrModelNotInPlan)
	})
	require.Empty(t, meter.checks)
	require.Empty(t, meter.records)
}

func TestPlanLimits_ImageQuality(t *testing.T) {
	var asked string
	srv := imagesGenerateJSONServer(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Quality string `json:"quality"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		asked = body.Quality
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(imagesSuccessBody("aGVsbG8=")))
	})
	defer srv.Close()
	var keys providerkeys.Resolver
	run := func(t *testing.T, quality string) (generateImageToolResult, *recordingMeter) {
		meter := &recordingMeter{allow: true}
		a := &Agent{logger: zap.NewNop(), keyResolver: keys, OpenAIProvider: newHTTPTestOpenAIProvider(srv.URL), meter: meter}
		args, err := json.Marshal(generateImageToolArgs{Prompt: "a cat", Quality: &quality})
		require.NoError(t, err)
		out, _, err := a.generateImageTool(context.Background(), &models.Chat{UserID: uuid.New(), ID: uuid.New()}, args)
		require.NoError(t, err)
		var res generateImageToolResult
		require.NoError(t, json.Unmarshal([]byte(out), &res))
		return res, meter
	}

	linkPlan(t, fixedPlan{limits: planlimits.Limits{MaxImageQuality: "medium"}})
	res, meter := run(t, "high")
	require.Equal(t, "medium", asked, "rendered at the plan's quality")
	require.Equal(t, "medium", res.Quality)
	require.Contains(t, res.QualityNote, "isn't on the user's plan")
	require.Equal(t, "medium", meter.records[0].ImageQuality, "and charged at it")

	res, _ = run(t, "low")
	require.Equal(t, "low", res.Quality)
	require.Empty(t, res.QualityNote)

	// Where accounts bring their own keys the image is made on the owner's key, so no plan limits it.
	keys = perCallerKeys{keys: map[models.ModelProvider]string{models.ModelProviderOpenAI: "k"}}
	res, _ = run(t, "high")
	require.Equal(t, "high", asked)
	require.Empty(t, res.QualityNote)
	keys = nil

	linkPlan(t, fixedPlan{err: errors.New("db down")})
	res, meter = run(t, "high")
	require.False(t, res.Success)
	require.Contains(t, res.Error, "try again")
	require.Empty(t, meter.records)
}
