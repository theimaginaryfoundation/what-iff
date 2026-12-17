package agent

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

var backgroundCallTest = models.BackgroundCall{Instructions: "Answer JOIN or WAIT.", Input: "alice (Discord, #general): anyone?", MaxOutputTokens: 512, Source: "discord"}

// A plugin's background call runs on the account's simple-role model as a metered completion.
func TestCallSimple_RunsOnTheSimpleModelAndIsMetered(t *testing.T) {
	f := newConnectionFixture(t)
	ctx := context.Background()
	rec := newChatCompletionsRecorder(t, http.StatusOK, chatCompletionTextBody("JOIN"))
	f.serve(f.aliceModel, ConnectionEndpoint{Preset: "custom", Flavor: ConnectionFlavorOpenAI, BaseURL: rec.srv.URL + "/v1", Key: "connection-key"})
	meter := &recordingMeter{allow: true}
	f.a.meter = meter
	require.NoError(t, f.a.ds.SetUtilityModel(ctx, f.alice, models.UtilityModelSetting{Scope: models.UtilityScopeAccount, Role: models.UtilityRoleSimple, ModelID: &f.aliceModel.ID}))

	req := backgroundCallTest
	req.UserID = f.alice
	out, err := f.a.CallSimple(ctx, req)
	require.NoError(t, err)
	require.Equal(t, "JOIN", out)
	require.Equal(t, f.aliceModel.Name, rec.bodies[0]["model"])
	msgs := rec.bodies[0]["messages"].([]any)
	require.Equal(t, map[string]any{"role": "system", "content": "Answer JOIN or WAIT."}, msgs[0])

	require.Equal(t, []string{models.ActionTypeChatMessage}, meter.checks, "checked against the quota")
	require.Len(t, meter.records, 1)
	require.Equal(t, "discord", meter.records[0].Source, "metered with the plugin's source")
}

// A role switched off, or set nowhere, fails before anything is sent; so does a refused quota.
func TestCallSimple_RefusesWithoutARoleOrQuota(t *testing.T) {
	f := newConnectionFixture(t)
	ctx := context.Background()
	rec := newChatCompletionsRecorder(t, http.StatusOK, chatCompletionTextBody("JOIN"))
	f.serve(f.aliceModel, ConnectionEndpoint{Preset: "custom", Flavor: ConnectionFlavorOpenAI, BaseURL: rec.srv.URL + "/v1", Key: "connection-key"})
	req := backgroundCallTest
	req.UserID = f.alice

	_, err := f.a.CallSimple(ctx, req)
	require.ErrorIs(t, err, ErrUtilityRoleNotSet)
	require.NoError(t, f.a.ds.SetUtilityModel(ctx, f.alice, models.UtilityModelSetting{Scope: models.UtilityScopeAccount, Role: models.UtilityRoleSimple}))
	_, err = f.a.CallSimple(ctx, req)
	require.ErrorIs(t, err, ErrUtilityRoleOff)

	require.NoError(t, f.a.ds.SetUtilityModel(ctx, f.alice, models.UtilityModelSetting{Scope: models.UtilityScopeAccount, Role: models.UtilityRoleSimple, ModelID: &f.aliceModel.ID}))
	f.a.meter = &recordingMeter{allow: false}
	_, err = f.a.CallSimple(ctx, req)
	require.ErrorIs(t, err, ErrQuotaExceeded)
	require.Empty(t, rec.paths, "nothing was sent")
}
