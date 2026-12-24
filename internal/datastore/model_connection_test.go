package datastore

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	entmodel "github.com/theimaginaryfoundation/what-iff/ent/model"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// createConnectionModelsTestSchema creates the tables a connection's models
// touch: users, provider connections and models (ADR 0x027).
func createConnectionModelsTestSchema(t *testing.T, db *sql.DB) {
	t.Helper()
	for _, stmt := range []string{
		`CREATE TABLE users (id uuid PRIMARY KEY)`,
		`CREATE TABLE provider_connections (
			id uuid PRIMARY KEY, created_at datetime NOT NULL, updated_at datetime NOT NULL,
			user_id uuid NULL REFERENCES users(id) ON DELETE CASCADE,
			preset text NOT NULL, flavor text NOT NULL DEFAULT '', name text NOT NULL,
			base_url text NOT NULL DEFAULT '', key text NOT NULL DEFAULT '', hint text NOT NULL DEFAULT '',
			source text NOT NULL DEFAULT '', builtin text NULL
		)`,
		`CREATE TABLE models (
			id uuid PRIMARY KEY, name text NOT NULL, display_name text NOT NULL, description text NOT NULL,
			provider text NOT NULL DEFAULT 'openai', tool_support bool NOT NULL DEFAULT false,
			reasoning_support_override text NULL, vision_support bool NULL,
			base_credits_per_slab integer NOT NULL DEFAULT 1, credits_per_1k_chars real NOT NULL DEFAULT 0, credits_per_minute real NOT NULL DEFAULT 0, subscription_tier text NOT NULL DEFAULT 'high',
			deleted bool NOT NULL DEFAULT false, is_default bool NOT NULL DEFAULT false,
			kind text NOT NULL DEFAULT 'chat', speech_voices json NULL,
			connection_id uuid NULL REFERENCES provider_connections(id) ON DELETE CASCADE,
			UNIQUE (connection_id, name)
		)`,
	} {
		_, err := db.Exec(stmt)
		require.NoError(t, err)
	}
}

type connectionModelsFixture struct {
	ds                *Datastore
	alice, bob        uuid.UUID
	catalog, aliceOwn uuid.UUID
}

func newConnectionModelsFixture(t *testing.T) connectionModelsFixture {
	t.Helper()
	ds, cleanup := newTestDatastore(t, createConnectionModelsTestSchema)
	t.Cleanup(cleanup)
	ctx := context.Background()
	f := connectionModelsFixture{ds: ds, alice: uuid.New(), bob: uuid.New()}
	for _, id := range []uuid.UUID{f.alice, f.bob} {
		_, err := ds.sqlDB.ExecContext(ctx, `INSERT INTO users (id) VALUES (?)`, id)
		require.NoError(t, err)
	}
	conn, err := ds.dbClient.ProviderConnection.Create().
		SetUserID(f.alice).SetPreset("ollama").SetName("Ollama").
		Save(ctx)
	require.NoError(t, err)
	catalog, err := ds.dbClient.Model.Create().
		SetName("gpt-5.6-luna").SetDisplayName("GPT-5.6 Luna").SetDescription("").
		Save(ctx)
	require.NoError(t, err)
	own, err := ds.dbClient.Model.Create().
		SetName("qwen3:4b").SetDisplayName("qwen3:4b").SetDescription("").
		SetProvider("ollama").SetConnectionID(conn.ID).
		Save(ctx)
	require.NoError(t, err)
	f.catalog, f.aliceOwn = catalog.ID, own.ID
	return f
}

// The catalog lists only the deployment's own models; an account's connection
// models are its own.
func TestListModels_IsTheCatalogOnly(t *testing.T) {
	f := newConnectionModelsFixture(t)
	all, err := f.ds.ListModels(context.Background())
	require.NoError(t, err)
	require.Len(t, all, 1)
	require.Equal(t, f.catalog, all[0].ID)
	require.Nil(t, all[0].ConnectionID)
}

func TestConnectionModels_AreTheOwnersOnly(t *testing.T) {
	f := newConnectionModelsFixture(t)
	own, err := f.ds.connectionModels(context.Background(), f.alice)
	require.NoError(t, err)
	require.Len(t, own, 1)
	require.Equal(t, f.aliceOwn, own[0].ID)
	require.NotNil(t, own[0].ConnectionID)

	others, err := f.ds.connectionModels(context.Background(), f.bob)
	require.NoError(t, err)
	require.Empty(t, others)
}

// Another account's connection model does not exist to the usage check, so it
// can't be set on a chat, job or preference.
func TestAssertUserCanUseModelTx_ConnectionModelsOnlyForTheirOwner(t *testing.T) {
	f := newConnectionModelsFixture(t)
	ctx := context.Background()
	tx, err := f.ds.dbClient.Tx(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()

	require.NoError(t, assertUserCanUseModelTx(ctx, tx, f.alice, f.aliceOwn))
	err = assertUserCanUseModelTx(ctx, tx, f.bob, f.aliceOwn)
	require.True(t, errors.Is(err, ErrModelNotFound), "got %v", err)
}

// An account may enable a model with a catalog model's name on its own
// connection. Lookups by name that mean the catalog must find the catalog's
// one, and the catalog's own name checks must not see the account's.
func TestCatalogNameLookups_IgnoreConnectionModels(t *testing.T) {
	f := newConnectionModelsFixture(t)
	ctx := context.Background()
	conn, err := f.ds.dbClient.ProviderConnection.Create().
		SetUserID(f.alice).SetPreset("openai").SetBuiltin("openai").SetName("OpenAI").
		Save(ctx)
	require.NoError(t, err)
	_, err = f.ds.dbClient.Model.Create().
		SetName("gpt-5.6-luna").SetDisplayName("mine").SetDescription("").
		SetProvider("openai").SetConnectionID(conn.ID).
		Save(ctx)
	require.NoError(t, err)

	got, err := f.ds.GetModelByName(ctx, "gpt-5.6-luna")
	require.NoError(t, err, "not ambiguous with the account's model")
	require.Equal(t, f.catalog, got.ID)

	t.Setenv("DEFAULT_MODEL_NAME", "gpt-5.6-luna")
	tx, err := f.ds.dbClient.Tx(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	def, err := resolveDefaultModelTx(ctx, tx)
	require.NoError(t, err, "a new account's default is found, so signup works")
	require.Equal(t, f.catalog, def.ID)
	require.NoError(t, tx.Rollback())

	created, err := f.ds.AdminCreateModel(ctx, models.CreateModelRequest{Name: "qwen3:4b", DisplayName: "Qwen", Provider: "qwen"})
	require.NoError(t, err, "an account's model of that name is not the catalog's")
	require.Nil(t, created.ConnectionID)
	newName := "gpt-5.6-luna"
	_, err = f.ds.AdminUpdateModel(ctx, created.ID, models.UpdateModelRequest{Name: newName})
	require.Error(t, err, "renaming onto a catalog model's name is still refused")
}

// The admin model functions see only the catalog: an account's connection model
// can't be listed, read, renamed, deleted or made the default through them.
func TestAdminModelFunctions_AreTheCatalogOnly(t *testing.T) {
	f := newConnectionModelsFixture(t)
	ctx := context.Background()

	listed, err := f.ds.AdminListModels(ctx, false)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.Equal(t, f.catalog, listed[0].ID)

	_, err = f.ds.AdminGetModel(ctx, f.aliceOwn)
	require.ErrorIs(t, err, ErrModelNotFound)
	_, err = f.ds.AdminUpdateModel(ctx, f.aliceOwn, models.UpdateModelRequest{DisplayName: "renamed"})
	require.ErrorIs(t, err, ErrModelNotFound)
	require.ErrorIs(t, f.ds.AdminDeleteModel(ctx, f.aliceOwn), ErrModelNotFound)
	_, err = f.ds.AdminSetDefaultModel(ctx, f.aliceOwn)
	require.ErrorIs(t, err, ErrModelNotFound)

	own, err := f.ds.dbClient.Model.Get(ctx, f.aliceOwn)
	require.NoError(t, err)
	require.False(t, own.Deleted)
	require.False(t, own.IsDefault)
}

// Speech and transcription models are never offered for chat (ADR 0x052): the
// lists that feed chat pickers, and the usage check a chat's model passes,
// see only chat models.
func TestSpeechModels_AreNotChatModels(t *testing.T) {
	f := newConnectionModelsFixture(t)
	ctx := context.Background()
	conn, err := f.ds.dbClient.ProviderConnection.Query().Only(ctx)
	require.NoError(t, err)
	voice, err := f.ds.dbClient.Model.Create().
		SetName("phonon").SetDisplayName("Phonon").SetDescription("").
		SetProvider("ollama").SetConnectionID(conn.ID).SetKind("speech").
		SetSpeechVoices([]models.SpeechVoice{{ID: "af_bella", Name: "Bella"}}).
		Save(ctx)
	require.NoError(t, err)
	_, err = f.ds.dbClient.Model.Create().
		SetName("gemini-3.8-flash-tts").SetDisplayName("Gemini TTS").SetDescription("").
		SetProvider("google").SetKind("speech").
		Save(ctx)
	require.NoError(t, err)

	catalog, err := f.ds.ListModels(ctx)
	require.NoError(t, err)
	require.Len(t, catalog, 1, "the catalog's speech model is not a chat model")

	own, err := f.ds.connectionModels(ctx, f.alice)
	require.NoError(t, err)
	require.Len(t, own, 1)
	require.Equal(t, f.aliceOwn, own[0].ID)

	tx, err := f.ds.dbClient.Tx(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	err = assertUserCanUseModelTx(ctx, tx, f.alice, voice.ID)
	require.ErrorIs(t, err, ErrModelNotFound, "a chat can't be set to a voice")

	got, err := f.ds.GetModel(ctx, voice.ID)
	require.NoError(t, err, "speech code still finds it by id")
	require.Equal(t, models.ModelKindSpeech, got.Kind)
	require.Equal(t, []models.SpeechVoice{{ID: "af_bella", Name: "Bella"}}, got.SpeechVoices)
}

// A deployment adds speech models to its catalog: a model the known table knows
// takes its kind and voices; one it doesn't needs its kind and voices given.
func TestAdminCreateModel_SpeechModels(t *testing.T) {
	f := newConnectionModelsFixture(t)
	ctx := context.Background()

	gemini, err := f.ds.AdminCreateModel(ctx, models.CreateModelRequest{
		Name: "gemini-3.8-flash-tts", DisplayName: "Gemini TTS", Provider: "google", ToolSupport: true,
	})
	require.NoError(t, err)
	require.Equal(t, models.ModelKindSpeech, gemini.Kind)
	require.Len(t, gemini.SpeechVoices, 30)
	require.False(t, gemini.ToolSupport, "a voice takes no tools")

	_, err = f.ds.AdminCreateModel(ctx, models.CreateModelRequest{
		Name: "house-voice", DisplayName: "House voice", Provider: "openai", Kind: models.ModelKindSpeech,
	})
	require.ErrorIs(t, err, models.ErrInvalidSpeechVoices, "a voice the table doesn't know needs voices")

	_, err = f.ds.AdminCreateModel(ctx, models.CreateModelRequest{
		Name: "house-voice", DisplayName: "House voice", Provider: "openai", Kind: "video",
	})
	require.ErrorIs(t, err, models.ErrInvalidModelKind)

	yes := true
	edited, err := f.ds.AdminUpdateModel(ctx, gemini.ID, models.UpdateModelRequest{ToolSupport: &yes, VisionSupport: &yes})
	require.NoError(t, err)
	require.False(t, edited.ToolSupport, "nor after an edit")
	require.False(t, edited.VisionSupport)

	narrowed, err := f.ds.AdminUpdateModel(ctx, gemini.ID, models.UpdateModelRequest{
		SpeechVoices: []models.SpeechVoice{{ID: "Kore", Name: "Kore (warm)"}},
	})
	require.NoError(t, err)
	require.Equal(t, []models.SpeechVoice{{ID: "Kore", Name: "Kore (warm)"}}, narrowed.SpeechVoices)

	_, err = f.ds.AdminUpdateModel(ctx, f.catalog, models.UpdateModelRequest{
		SpeechVoices: []models.SpeechVoice{{ID: "Kore"}},
	})
	require.ErrorIs(t, err, models.ErrInvalidSpeechVoices, "a chat model has no voices")

	_, err = f.ds.AdminUpdateModel(ctx, gemini.ID, models.UpdateModelRequest{
		SpeechVoices: []models.SpeechVoice{{ID: "Kore"}, {ID: "made-up"}},
	})
	require.ErrorIs(t, err, models.ErrInvalidSpeechVoices, "a known model's voices are narrowed, not invented")

	// A deleted model comes back as what it was, or not at all: chats and personalities may still name it.
	require.NoError(t, f.ds.AdminDeleteModel(ctx, gemini.ID))
	_, err = f.ds.AdminCreateModel(ctx, models.CreateModelRequest{
		Name: "gemini-3.8-flash-tts", DisplayName: "Gemini TTS", Provider: "openai", Kind: models.ModelKindChat,
	})
	require.ErrorIs(t, err, models.ErrInvalidModelKind)
	restored, err := f.ds.AdminCreateModel(ctx, models.CreateModelRequest{
		Name: "gemini-3.8-flash-tts", DisplayName: "Gemini TTS", Provider: "google",
	})
	require.NoError(t, err)
	require.Equal(t, gemini.ID, restored.ID)

	kind, err := AdminModelKind(models.CreateModelRequest{Name: "gpt-transcribe"})
	require.NoError(t, err)
	require.Equal(t, models.ModelKindTranscription, kind, "an empty provider is OpenAI's, as on create")

	_, err = f.ds.AdminSetDefaultModel(ctx, gemini.ID)
	require.ErrorIs(t, err, ErrModelNotFound, "a voice can't be the default chat model")
}

func TestListAudioModelsForUser(t *testing.T) {
	f := newConnectionModelsFixture(t)
	ctx := context.Background()
	conn, err := f.ds.dbClient.ProviderConnection.Query().Only(ctx)
	require.NoError(t, err)
	mk := func(name, kind string, connID *uuid.UUID) {
		c := f.ds.dbClient.Model.Create().SetName(name).SetDisplayName(name).SetDescription("").SetKind(entmodel.Kind(kind))
		if connID != nil {
			c.SetConnectionID(*connID)
		}
		_, err := c.Save(ctx)
		require.NoError(t, err)
	}
	mk("own-voice", "speech", &conn.ID)
	mk("catalog-voice", "speech", nil)
	mk("catalog-ears", "transcription", nil)

	voices, err := f.ds.ListAudioModelsForUser(ctx, f.alice, models.ModelKindSpeech)
	require.NoError(t, err)
	require.Len(t, voices, 2)
	require.Equal(t, "catalog-voice", voices[0].Name, "the deployment's first")
	require.Equal(t, "own-voice", voices[1].Name)

	others, err := f.ds.ListAudioModelsForUser(ctx, f.bob, models.ModelKindSpeech)
	require.NoError(t, err)
	require.Len(t, others, 1, "not another account's connection models")

	ears, err := f.ds.ListAudioModelsForUser(ctx, f.bob, models.ModelKindTranscription)
	require.NoError(t, err)
	require.Len(t, ears, 1)

	_, err = f.ds.ListAudioModelsForUser(ctx, f.bob, models.ModelKindChat)
	require.ErrorIs(t, err, models.ErrInvalidModelKind)
}

// Speech models are priced on the model row, as chat models are (ADR 0x052).
func TestSpeechPrices(t *testing.T) {
	f := newConnectionModelsFixture(t)
	ctx := context.Background()
	m, err := f.ds.AdminCreateModel(ctx, models.CreateModelRequest{
		Name: "qwen-audio-3.1-tts-flash", DisplayName: "Qwen TTS", Provider: "qwen", CreditsPer1kChars: 3.3,
	})
	require.NoError(t, err)
	require.InDelta(t, 3.3, m.CreditsPer1kChars, 1e-9)

	price := 2.25
	m, err = f.ds.AdminUpdateModel(ctx, m.ID, models.UpdateModelRequest{CreditsPerMinute: &price})
	require.NoError(t, err)
	require.InDelta(t, 2.25, m.CreditsPerMinute, 1e-9)
	require.InDelta(t, 3.3, m.CreditsPer1kChars, 1e-9, "left as it was")

	negative := -1.0
	_, err = f.ds.AdminUpdateModel(ctx, m.ID, models.UpdateModelRequest{CreditsPer1kChars: &negative})
	require.ErrorIs(t, err, ErrInvalidSpeechPrice)
	_, err = f.ds.AdminCreateModel(ctx, models.CreateModelRequest{Name: "x-tts", DisplayName: "X", Provider: "openai", Kind: models.ModelKindSpeech,
		SpeechVoices: []models.SpeechVoice{{ID: "a"}}, CreditsPer1kChars: -2})
	require.ErrorIs(t, err, ErrInvalidSpeechPrice)
}
