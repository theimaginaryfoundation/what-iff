package providerconnections

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/providerconnection"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Provisioning: managing an account's connections from code acting for the
// account, such as a backend that holds its users' keys and keeps their
// connections in step with them, rather than by the account through the
// routes (ADR 0x027, "Account connections where the deployment supplies keys").
//
// A connection is checked exactly as the routes check it: the provider's
// models are listed with the key before anything is saved, and a model enabled
// for the first time must be in that listing. What the routes ask of a person,
// confirming their password, is not asked here: the caller has already
// established that it acts for the account.

var (
	// ErrBuiltinNotAllowed is returned for a connection to a built-in provider
	// on a deployment that supplies its own keys: that provider's models run on
	// the deployment's key, so a key the account brings for it would be ignored.
	ErrBuiltinNotAllowed = errors.New("this server supplies the keys for that provider")
	// ErrPresetChanged is returned when a connection of that name exists with
	// another preset or flavor. A connection's kind does not change in place;
	// the caller removes it and provisions it again.
	ErrPresetChanged = errors.New("a connection of that name exists with another provider")
)

// SpecError is a provisioning request that is not valid as it stands. Its
// message says what to fix.
type SpecError struct{ Msg string }

func (e *SpecError) Error() string { return e.Msg }

// Spec is a connection as the caller wants it to be.
type Spec struct {
	// Name is the caller's handle for the connection, unique to the account
	// ignoring case. Provisioning the same name again updates that connection.
	Name string
	// Preset is the preset the connection is made from.
	Preset string
	// Flavor is the API a Custom connection speaks; presets imply their own.
	Flavor Flavor
	// BaseURL is the address, for a preset whose address may be chosen. Empty
	// means the preset's own.
	BaseURL string
	// Key is the connection's key; empty for a server that needs none.
	Key string
	// Models are enabled, or changed, on the connection. Models it has that are
	// not named are left as they are. A model's capabilities left out are what
	// the provider reports, or off where it reports nothing.
	Models []ModelChoice
}

// Provisioned is a connection after provisioning.
type Provisioned struct {
	Connection Connection `json:"connection"`
	// Models are the connection's enabled models.
	Models []ConnectionModel `json:"models"`
	// Changed is false when the connection already was as asked, in which case
	// nothing was written and the provider was not called.
	Changed bool `json:"changed"`
}

// Provisioner manages accounts' connections for code acting on their behalf.
type Provisioner struct {
	store   *Store
	lister  *Lister
	presets []Preset
	// builtinAllowed is whether accounts may hold connections to the built-in
	// providers: only where accounts supply the keys.
	builtinAllowed bool
}

// NewProvisioner builds a Provisioner over the same store, lister and presets
// as the routes. builtinAllowed is whether accounts supply the keys for the
// built-in providers; where the deployment supplies them, a connection to a
// built-in provider is refused.
func NewProvisioner(store *Store, lister *Lister, presets []Preset, builtinAllowed bool) *Provisioner {
	return &Provisioner{store: store, lister: lister, presets: presets, builtinAllowed: builtinAllowed}
}

// List describes the account's connections, as the routes do.
func (p *Provisioner) List(ctx context.Context, userID uuid.UUID) ([]Connection, error) {
	return p.store.List(ctx, userID)
}

// Find returns the account's connection called name, ignoring case, or
// ErrNotFound.
func (p *Provisioner) Find(ctx context.Context, userID uuid.UUID, name string) (Connection, error) {
	row, err := p.store.byName(ctx, userID, name)
	if err != nil {
		return Connection{}, err
	}
	return toConnection(row), nil
}

// Models returns the enabled models on the account's connection called name.
func (p *Provisioner) Models(ctx context.Context, userID uuid.UUID, name string) ([]ConnectionModel, error) {
	row, err := p.store.byName(ctx, userID, name)
	if err != nil {
		return nil, err
	}
	return p.store.withEnabled(ctx, row.ID, nil)
}

// Remove deletes the account's connection called name and its models, as the
// routes do: refused with ErrDefaultModelInUse while the account's default
// model is one of them, and ErrNotFound when there is no such connection.
func (p *Provisioner) Remove(ctx context.Context, userID uuid.UUID, name string) error {
	row, err := p.store.byName(ctx, userID, name)
	if err != nil {
		return err
	}
	return p.store.Delete(ctx, userID, row.ID)
}

// Ensure makes the account's connection called spec.Name what spec says,
// creating it or changing its address and key, and enables spec.Models on it.
// When it already is, Ensure writes nothing and does not call the provider, so
// a caller can run it before every use.
//
// When something changed, Ensure waits for the provider's model listing, for up
// to listTimeout. That is longer than the server gives a response, so a request
// handler extends its deadline first (handlerutils.RefreshResponseWriteDeadline).
//
// Errors: *SpecError for a request to fix; ErrBuiltinNotAllowed,
// ErrAddressNotAllowed, ErrBuiltinExists or ErrPresetChanged for a connection
// this account can't have as asked; *ConnectError when the provider's listing
// fails; and SetModels' errors for the models.
func (p *Provisioner) Ensure(ctx context.Context, userID uuid.UUID, spec Spec) (Provisioned, error) {
	preset, ok := findPreset(p.presets, spec.Preset)
	if !ok {
		return Provisioned{}, &SpecError{Msg: "Unknown preset"}
	}
	if preset.Builtin && !p.builtinAllowed {
		return Provisioned{}, ErrBuiltinNotAllowed
	}
	if preset.AddressEditable && !CustomAddressesAllowed() {
		return Provisioned{}, ErrAddressNotAllowed
	}
	if strings.TrimSpace(spec.Name) == "" {
		return Provisioned{}, &SpecError{Msg: "Name the connection"}
	}
	nc, flavor, address, msg := resolveNew(preset, createRequest{
		Preset: spec.Preset, Name: spec.Name, Flavor: spec.Flavor, BaseURL: spec.BaseURL, Key: spec.Key,
	})
	if msg != "" {
		return Provisioned{}, &SpecError{Msg: msg}
	}

	changed := false
	var listed []ListedModel
	row, err := p.store.byName(ctx, userID, nc.Name)
	switch {
	case errors.Is(err, ErrNotFound):
		if preset.Builtin {
			exists, err := p.store.hasBuiltin(ctx, userID, preset.ID)
			if err != nil {
				return Provisioned{}, err
			}
			if exists {
				return Provisioned{}, ErrBuiltinExists
			}
		}
		if listed, err = p.lister.List(ctx, preset.target(flavor, address, nc.Key)); err != nil {
			return Provisioned{}, err
		}
		conn, err := p.store.Create(ctx, userID, nc)
		if err != nil {
			return Provisioned{}, err
		}
		if row, err = p.store.get(ctx, userID, conn.ID); err != nil {
			return Provisioned{}, err
		}
		changed = true
	case err != nil:
		return Provisioned{}, err
	default:
		if row.Preset != preset.ID || flavorOf(row, preset) != flavor {
			return Provisioned{}, ErrPresetChanged
		}
		changes, err := p.changesTo(row, nc)
		if err != nil {
			return Provisioned{}, err
		}
		if changes.BaseURL != nil || changes.Key != nil {
			if listed, err = p.lister.List(ctx, preset.target(flavor, address, nc.Key)); err != nil {
				return Provisioned{}, err
			}
			if _, err := p.store.Update(ctx, userID, row.ID, changes); err != nil {
				return Provisioned{}, err
			}
			if row, err = p.store.get(ctx, userID, row.ID); err != nil {
				return Provisioned{}, err
			}
			changed = true
		}
	}

	modelsChanged, err := p.ensureModels(ctx, userID, row, preset, flavor, address, nc.Key, listed, spec.Models)
	if err != nil {
		return Provisioned{}, err
	}
	enabled, err := p.store.withEnabled(ctx, row.ID, nil)
	if err != nil {
		return Provisioned{}, err
	}
	return Provisioned{Connection: toConnection(row), Models: enabled, Changed: changed || modelsChanged}, nil
}

// changesTo is what has to change on row for it to match nc: its address and
// its key, each only when different.
func (p *Provisioner) changesTo(row *ent.ProviderConnection, nc NewConnection) (Changes, error) {
	var changes Changes
	if row.BaseURL != nc.BaseURL {
		addr := nc.BaseURL
		changes.BaseURL = &addr
	}
	key, err := p.store.keyOf(row)
	if err != nil {
		return Changes{}, err
	}
	if key != nc.Key {
		k := nc.Key
		changes.Key = &k
	}
	return changes, nil
}

// ensureModels enables the models asked for that are not already enabled as
// asked, checking new ones against the provider's listing (fetched only when
// one is new and listed is nil). It reports whether anything was written.
func (p *Provisioner) ensureModels(ctx context.Context, userID uuid.UUID, row *ent.ProviderConnection, preset Preset,
	flavor Flavor, address, key string, listed []ListedModel, asked []ModelChoice) (bool, error) {
	if len(asked) == 0 {
		return false, nil
	}
	enabled, err := p.store.enabledModels(ctx, row.ID)
	if err != nil {
		return false, err
	}
	var need []ModelChoice
	for _, c := range asked {
		c.ID = strings.TrimSpace(c.ID)
		if c.Enabled && !sameAsEnabled(c, enabled[c.ID]) {
			need = append(need, c)
		} else if !c.Enabled && enabled[c.ID] != nil {
			need = append(need, c)
		}
	}
	if len(need) == 0 {
		return false, nil
	}
	fresh, err := p.store.NewModelIDs(ctx, row.ID, listedChoices(preset, need))
	if err != nil {
		return false, err
	}
	if len(fresh) > 0 {
		if listed == nil {
			if listed, err = p.lister.List(ctx, preset.target(flavor, address, key)); err != nil {
				return false, err
			}
		}
		reported := make(map[string]ListedModel, len(listed))
		for _, m := range withKnownCapabilities(preset, flavor, listed) {
			reported[m.ID] = m
		}
		isFresh := make(map[string]bool, len(fresh))
		for _, id := range fresh {
			if _, ok := reported[id]; !ok {
				return false, &UnknownModelError{ID: id}
			}
			isFresh[id] = true
		}
		// A new model's capabilities left out are what the provider reports.
		for i, c := range need {
			if !isFresh[c.ID] {
				continue
			}
			m := reported[c.ID]
			if c.ToolSupport == nil {
				need[i].ToolSupport = m.ToolSupport
			}
			if c.VisionSupport == nil {
				need[i].VisionSupport = m.VisionSupport
			}
		}
	}
	if err := p.store.SetModels(ctx, userID, row, need); err != nil {
		return false, err
	}
	return true, nil
}

// sameAsEnabled reports whether an enabled model row already is what c asks
// for. A field c leaves out asks for nothing, so a blank name keeps the row's.
// Like enableModel, it passes over what an enabled model doesn't take: another
// kind, tools or images on a speech or transcription model, and voices on any
// other.
func sameAsEnabled(c ModelChoice, row *ent.Model) bool {
	if row == nil {
		return false
	}
	kind := models.ModelKind(row.Kind)
	if !kind.IsAudio() && c.ToolSupport != nil && *c.ToolSupport != row.ToolSupport {
		return false
	}
	if !kind.IsAudio() && c.VisionSupport != nil && *c.VisionSupport != (row.VisionSupport != nil && *row.VisionSupport) {
		return false
	}
	if name := strings.TrimSpace(c.DisplayName); name != "" && name != row.DisplayName {
		return false
	}
	if kind == models.ModelKindSpeech && c.Voices != nil {
		// Voices the model can't have are a difference, so SetModels gets to refuse them.
		voices, err := models.CheckSpeechVoices(models.ModelProvider(row.Provider), c.ID, c.Voices)
		return err == nil && slices.Equal(voices, row.SpeechVoices)
	}
	return true
}

// byName returns the account's connection called name, ignoring case. Names
// are kept distinct by the routes and by Ensure; should two ever match, the
// oldest is the one.
func (s *Store) byName(ctx context.Context, userID uuid.UUID, name string) (*ent.ProviderConnection, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, ErrNotFound
	}
	row, err := s.client.ProviderConnection.Query().
		Where(providerconnection.UserID(userID), providerconnection.NameEqualFold(name)).
		Order(ent.Asc(providerconnection.FieldCreatedAt)).
		First(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read provider connection: %w", err)
	}
	return row, nil
}
