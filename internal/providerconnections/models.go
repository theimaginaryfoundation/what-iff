package providerconnections

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"

	"github.com/theimaginaryfoundation/what-iff/ent"
	entmodel "github.com/theimaginaryfoundation/what-iff/ent/model"
	"github.com/theimaginaryfoundation/what-iff/ent/predicate"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/ent/userpreference"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// maxModelIDLen bounds a model id an account enables; provider ids are far
// shorter.
const maxModelIDLen = 200

// maxModelNameLen bounds the name an account gives a model, as a connection's.
const maxModelNameLen = 100

// maxEnabledModels bounds how many models an account enables on one
// connection. Choosing models is for the handful an account chats with.
const maxEnabledModels = 200

var (
	// ErrDefaultModelInUse is returned when a change would take away the
	// account's default model: disabling it, or removing its connection. The
	// account chooses another default first.
	ErrDefaultModelInUse = errors.New("that is your default model; choose another default first")
	ErrInvalidModelID    = errors.New("model id must be 1 to 200 characters")
	ErrTooManyModels     = fmt.Errorf("a connection can have at most %d models enabled", maxEnabledModels)
	ErrInvalidModelName  = fmt.Errorf("a model's name must be at most %d characters", maxModelNameLen)
	// ErrModelsChanged is returned when another change to the same models won
	// the race; the account reloads and tries again.
	ErrModelsChanged = errors.New("these models were changed at the same time; reload and try again")
)

// UnknownModelError is returned when a model to enable isn't in the
// connection's listing.
type UnknownModelError struct{ ID string }

func (e *UnknownModelError) Error() string {
	return fmt.Sprintf("%s isn't one of this connection's models", e.ID)
}

// ModelNameTakenError is returned when a model would share its name, ignoring
// case, with another of the connection's, or with the deployment's own model of
// that provider: in the picker they would be two entries alike.
type ModelNameTakenError struct {
	Name string
	// Catalog is true when the deployment's own model has the name.
	Catalog bool
}

func (e *ModelNameTakenError) Error() string {
	if e.Catalog {
		return fmt.Sprintf("%s is already available from this deployment; give yours another name", e.Name)
	}
	return fmt.Sprintf("another of this connection's models is called %s; give one another name", e.Name)
}

// ConnectionModel is one of a connection's models as the account sees it: what
// the provider lists, whether the account enabled it, and its capabilities
// (the enabled row's, or what the provider reports).
type ConnectionModel struct {
	ListedModel
	// DefaultName is the name the listing offers the model under, which a name
	// the account clears goes back to.
	DefaultName string `json:"default_name,omitempty"`
	Enabled     bool   `json:"enabled"`
}

// ModelChoice enables or disables one model on a connection. The capabilities
// are what the account confirmed, prefilled from what the provider reports;
// nil leaves an enabled model's as they are, or off for a new one.
type ModelChoice struct {
	ID            string `json:"id"`
	Enabled       bool   `json:"enabled"`
	DisplayName   string `json:"display_name,omitempty"`
	ToolSupport   *bool  `json:"tool_support,omitempty"`
	VisionSupport *bool  `json:"vision_support,omitempty"`
	// Kind is the model's kind for a model the known speech table doesn't
	// know: any model on an open-ended connection (OpenRouter, Ollama, Custom),
	// or a built-in provider's speech model newer than the table. A known
	// model always takes the table's; empty is chat (ADR 0x052).
	Kind models.ModelKind `json:"kind,omitempty"`
	// Voices are the voices a speech model offers: narrowed or relabelled from
	// the known table's, or typed for a model the table doesn't know. Nil keeps
	// an enabled model's, or takes the table's for a new one.
	Voices []models.SpeechVoice `json:"voices,omitempty"`
}

// enabledModels returns the connection's enabled model rows by name.
func (s *Store) enabledModels(ctx context.Context, connectionID uuid.UUID) (map[string]*ent.Model, error) {
	return s.modelRows(ctx, connectionID, entmodel.Deleted(false))
}

// modelRows maps the connection's model rows, filtered by where, by name.
func (s *Store) modelRows(ctx context.Context, connectionID uuid.UUID, where ...predicate.Model) (map[string]*ent.Model, error) {
	rows, err := s.client.Model.Query().
		Where(append(where, entmodel.ConnectionID(connectionID))...).
		All(ctx)
	if err != nil {
		return nil, fmt.Errorf("read a connection's models: %w", err)
	}
	out := make(map[string]*ent.Model, len(rows))
	for _, row := range rows {
		out[row.Name] = row
	}
	return out, nil
}

// withEnabled merges a provider's listing with the connection's enabled
// models. An enabled model keeps the capabilities the account confirmed; a
// model the provider no longer lists still appears while it is enabled, so it
// can be seen and turned off.
func (s *Store) withEnabled(ctx context.Context, connectionID uuid.UUID, listed []ListedModel) ([]ConnectionModel, error) {
	rows, err := s.modelRows(ctx, connectionID)
	if err != nil {
		return nil, err
	}
	enabled := make(map[string]*ent.Model, len(rows))
	for name, row := range rows {
		if !row.Deleted {
			enabled[name] = row
		}
	}
	out := make([]ConnectionModel, 0, len(listed)+len(enabled))
	for _, m := range listed {
		cm := ConnectionModel{ListedModel: m, DefaultName: listedName(m)}
		// The name the account gave it, or the one it was enabled under, kept
		// while it is turned off too. A model saved without one is under its id.
		if row, ok := rows[m.ID]; ok && row.DisplayName != row.Name {
			cm.DisplayName = row.DisplayName
		}
		if row, ok := enabled[m.ID]; ok {
			cm.Enabled = true
			cm.ToolSupport, cm.VisionSupport = capabilitiesOf(row)
			withRowSpeech(&cm.ListedModel, row)
			delete(enabled, m.ID)
		}
		out = append(out, cm)
	}
	for _, row := range enabled {
		cm := ConnectionModel{ListedModel: ListedModel{ID: row.Name, DisplayName: row.DisplayName}, Enabled: true}
		cm.ToolSupport, cm.VisionSupport = capabilitiesOf(row)
		withRowSpeech(&cm.ListedModel, row)
		out = append(out, cm)
	}
	return out, nil
}

func capabilitiesOf(row *ent.Model) (*bool, *bool) {
	tools := row.ToolSupport
	vision := row.VisionSupport != nil && *row.VisionSupport
	return &tools, &vision
}

// defaultModelOn reports whether the account's default model is one of the
// connection's, or one of names on it when names is given.
func (s *Store) defaultModelOn(ctx context.Context, userID, connectionID uuid.UUID, names ...string) (bool, error) {
	where := []predicate.Model{entmodel.ConnectionID(connectionID), entmodel.Deleted(false)}
	if len(names) > 0 {
		where = append(where, entmodel.NameIn(names...))
	}
	return s.client.UserPreference.Query().
		Where(
			userpreference.HasUserWith(user.ID(userID)),
			userpreference.HasModelWith(where...),
		).
		Exist(ctx)
}

// SetModels enables and disables models on one of the account's connections,
// as one change. A model is enabled by creating its row, or bringing back the
// one disabled before; it is disabled by soft-deleting its row, so a chat or
// job that names it fails clearly instead of pointing at nothing.
func (s *Store) SetModels(ctx context.Context, userID uuid.UUID, conn *ent.ProviderConnection, choices []ModelChoice) error {
	var disable []string
	for i, c := range choices {
		c.ID = strings.TrimSpace(c.ID)
		if c.ID == "" || len(c.ID) > maxModelIDLen {
			return ErrInvalidModelID
		}
		if utf8.RuneCountInString(strings.TrimSpace(c.DisplayName)) > maxModelNameLen {
			return ErrInvalidModelName
		}
		choices[i] = c
		if !c.Enabled {
			disable = append(disable, c.ID)
		}
	}

	tx, err := s.client.Tx(ctx)
	if err != nil {
		return fmt.Errorf("begin changing a connection's models: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if len(disable) > 0 {
		inUse, err := lockedDefaultIsOneOf(ctx, tx, userID, conn.ID, disable)
		if err != nil {
			return fmt.Errorf("check the default model: %w", err)
		}
		if inUse {
			return ErrDefaultModelInUse
		}
	}
	for _, c := range choices {
		if !c.Enabled {
			if _, err := tx.Model.Update().
				Where(entmodel.ConnectionID(conn.ID), entmodel.Name(c.ID)).
				SetDeleted(true).
				Save(ctx); err != nil {
				return fmt.Errorf("disable model %s: %w", c.ID, err)
			}
			continue
		}
		id, kind, err := enableModel(ctx, tx, conn, c)
		if err != nil {
			if ent.IsConstraintError(err) {
				return ErrModelsChanged
			}
			return err
		}
		// Only a chat model can be the default: a voice is never chatted with.
		if kind != models.ModelKindChat {
			continue
		}
		if err := defaultIfNone(ctx, tx, userID, id); err != nil {
			return err
		}
	}
	enabled, err := tx.Model.Query().Where(entmodel.ConnectionID(conn.ID), entmodel.Deleted(false)).All(ctx)
	if err != nil {
		return fmt.Errorf("read a connection's models: %w", err)
	}
	if len(enabled) > maxEnabledModels {
		return ErrTooManyModels
	}
	if err := distinctModelNames(ctx, tx, conn, enabled); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit a connection's models: %w", err)
	}
	return nil
}

// lockedDefaultIsOneOf reports whether the account's default model is one of names on the connection.
// It locks the account's preferences for the rest of tx, whatever the default is, so a default being
// set at the same time (Datastore.UpdateUserPreferences takes the same lock) can't land on a model
// tx turns off: one of the two waits, then sees what the other did.
func lockedDefaultIsOneOf(ctx context.Context, tx *ent.Tx, userID, connectionID uuid.UUID, names []string) (bool, error) {
	prefs, err := tx.UserPreference.Query().
		Where(userpreference.HasUserWith(user.ID(userID))).
		Select(userpreference.FieldID, userpreference.FieldDefaultModel).
		Modify(lockRowsForUpdate).
		First(ctx)
	if ent.IsNotFound(err) {
		return false, nil
	}
	if err != nil || prefs.DefaultModel == nil {
		return false, err
	}
	return tx.Model.Query().
		Where(entmodel.ID(*prefs.DefaultModel), entmodel.ConnectionID(connectionID), entmodel.NameIn(names...)).
		Exist(ctx)
}

// distinctModelNames checks that no two of the connection's enabled models share
// a name, ignoring case, and, on a built-in provider's connection, that none
// takes the name of the deployment's own model of that provider, which the
// picker lists in the same group.
func distinctModelNames(ctx context.Context, tx *ent.Tx, conn *ent.ProviderConnection, enabled []*ent.Model) error {
	seen := make(map[string]bool, len(enabled))
	for _, m := range enabled {
		// A model saved without a name is shown by its id.
		name := strings.TrimSpace(m.DisplayName)
		if name == "" {
			name = m.Name
		}
		key := strings.ToLower(name)
		if seen[key] {
			return &ModelNameTakenError{Name: name}
		}
		seen[key] = true
	}
	if conn.Builtin == nil {
		return nil
	}
	// iF: whether a deployment with both a catalog and account keys (bring your own key)
	// should list them apart in the picker, by who pays for the turn, is still
	// to decide, together with how a connection turn is metered. Until then the
	// built-in group stays one namespace, so it can't show two entries alike.
	catalog, err := tx.Model.Query().
		Where(entmodel.ConnectionIDIsNil(), entmodel.Deleted(false), entmodel.ProviderEQ(entmodel.Provider(*conn.Builtin))).
		Select(entmodel.FieldDisplayName).
		Strings(ctx)
	if err != nil {
		return fmt.Errorf("read the deployment's models: %w", err)
	}
	for _, name := range catalog {
		if name = strings.TrimSpace(name); name != "" && seen[strings.ToLower(name)] {
			return &ModelNameTakenError{Name: name, Catalog: true}
		}
	}
	return nil
}

// NewModelIDs returns the ids among choices to enable that have no row on the
// connection yet, which are the ones to check against its listing.
func (s *Store) NewModelIDs(ctx context.Context, connectionID uuid.UUID, choices []ModelChoice) ([]string, error) {
	var ids []string
	for _, c := range choices {
		if c.Enabled {
			ids = append(ids, strings.TrimSpace(c.ID))
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	known, err := s.client.Model.Query().
		Where(entmodel.ConnectionID(connectionID), entmodel.NameIn(ids...)).
		Select(entmodel.FieldName).
		Strings(ctx)
	if err != nil {
		return nil, fmt.Errorf("read a connection's models: %w", err)
	}
	have := make(map[string]bool, len(known))
	for _, n := range known {
		have[n] = true
	}
	var fresh []string
	for _, id := range ids {
		if !have[id] {
			fresh = append(fresh, id)
		}
	}
	return fresh, nil
}

// lockRowsForUpdate locks the selected rows until the transaction ends. Only
// Postgres gets the clause: SQLite, which the tests run on, has no row locks
// and serializes writers anyway.
func lockRowsForUpdate(s *sql.Selector) {
	if s.Dialect() == dialect.Postgres {
		s.ForUpdate()
	}
}

// defaultIfNone makes modelID the account's default model when it has none,
// so the first model an account enables becomes its default (ADR 0x027).
func defaultIfNone(ctx context.Context, tx *ent.Tx, userID, modelID uuid.UUID) error {
	if _, err := tx.UserPreference.Update().
		Where(userpreference.HasUserWith(user.ID(userID)), userpreference.DefaultModelIsNil()).
		SetDefaultModel(modelID).
		Save(ctx); err != nil {
		return fmt.Errorf("set the default model: %w", err)
	}
	return nil
}

// enableModel creates or brings back a model on the connection and returns its
// ID and kind. A kind, once set, stays: a model is what it is.
func enableModel(ctx context.Context, tx *ent.Tx, conn *ent.ProviderConnection, c ModelChoice) (uuid.UUID, models.ModelKind, error) {
	displayName := strings.TrimSpace(c.DisplayName)
	if displayName == "" {
		displayName = c.ID
	}
	existing, err := tx.Model.Query().
		Where(entmodel.ConnectionID(conn.ID), entmodel.Name(c.ID)).
		Only(ctx)
	switch {
	case ent.IsNotFound(err):
		kind, voices, err := models.ResolveSpeechModel(models.ModelProvider(conn.Preset), c.ID, c.Kind, c.Voices)
		if err != nil {
			return uuid.Nil, "", err
		}
		create := tx.Model.Create().
			SetConnectionID(conn.ID).
			SetName(c.ID).
			SetDisplayName(displayName).
			SetDescription("").
			SetProvider(entmodel.Provider(conn.Preset)).
			SetKind(entmodel.Kind(kind)).
			SetToolSupport(!kind.IsAudio() && c.ToolSupport != nil && *c.ToolSupport).
			SetVisionSupport(!kind.IsAudio() && c.VisionSupport != nil && *c.VisionSupport)
		if voices != nil {
			create.SetSpeechVoices(voices)
		}
		created, err := create.Save(ctx)
		if err != nil {
			return uuid.Nil, "", fmt.Errorf("enable model %s: %w", c.ID, err)
		}
		return created.ID, kind, nil
	case err != nil:
		return uuid.Nil, "", fmt.Errorf("read model %s: %w", c.ID, err)
	}
	kind := models.ModelKind(existing.Kind)
	update := existing.Update().SetDeleted(false).SetDisplayName(displayName)
	if !kind.IsAudio() {
		if c.ToolSupport != nil {
			update.SetToolSupport(*c.ToolSupport)
		}
		if c.VisionSupport != nil {
			update.SetVisionSupport(*c.VisionSupport)
		}
	}
	// Voices sent for an enabled speech model replace the ones it offers: this is
	// how an account narrows or relabels them. Left out, they stay.
	if kind == models.ModelKindSpeech && c.Voices != nil {
		v, err := models.CheckSpeechVoices(models.ModelProvider(conn.Preset), c.ID, c.Voices)
		if err != nil {
			return uuid.Nil, "", err
		}
		update.SetSpeechVoices(v)
	}
	if _, err := update.Save(ctx); err != nil {
		return uuid.Nil, "", fmt.Errorf("enable model %s: %w", c.ID, err)
	}
	return existing.ID, kind, nil
}

// withRowSpeech shows an enabled row's kind and voices in place of the listing's guess:
// once enabled, a model is what its row says.
func withRowSpeech(m *ListedModel, row *ent.Model) {
	m.Kind, m.Voices = "", nil
	kind := models.ModelKind(row.Kind)
	if kind.IsAudio() {
		m.Kind = kind
	}
	if kind == models.ModelKindSpeech {
		m.Voices = row.SpeechVoices
	}
}
