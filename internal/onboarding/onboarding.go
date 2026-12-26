// Package onboarding starts a brand-new account in a conversation (ADR 0x057). The account answers
// "what brings you here?" from a catalogue of categories, picks one of that category's starter
// personalities, and the app opens its first thread with it. The chosen starter is installed,
// made the default, and has a short list of activities (things worth showing someone who came for
// that reason) seeded into its scratchpad.
//
// Flow:
//   - Signup (a datastore UserProvisionedHook, MarkNewAccount) marks the account pending when the
//     deployment has a catalogue. Nothing else happens during signup.
//   - The app reads State, shows the chooser while pending, and calls Choose or Skip.
//
// Where the catalogue comes from (see Config): the built-in one embedded in catalogue/, a JSON
// file, or a build-linked CatalogueSource (SetCatalogueSource). An option's personality is inline
// in the catalogue, or a reference a build-registered Installer resolves (RegisterInstaller), such
// as a marketplace listing.
package onboarding

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// Mode is how the deployment configures onboarding (ONBOARDING_CATALOGUE).
type Mode string

const (
	// ModeAuto offers onboarding only when the build links a CatalogueSource (using the built-in
	// catalogue while the source has none configured). The default; the open-source build links
	// none, so it keeps the create-your-first-personality flow.
	ModeAuto Mode = ""
	// ModeBuiltin offers the built-in catalogue (or a linked source's).
	ModeBuiltin Mode = "builtin"
	// ModeFile offers the catalogue in Config.File (or a linked source's).
	ModeFile Mode = "file"
	// ModeOff never offers onboarding, whatever the build links.
	ModeOff Mode = "off"
)

// Config is the deployment's onboarding setting.
type Config struct {
	Mode Mode
	// File is the catalogue file for ModeFile.
	File string
}

// ParseConfig reads ONBOARDING_CATALOGUE: unset, "builtin", "off", or a path to a catalogue JSON
// file.
func ParseConfig(v string) Config {
	v = strings.TrimSpace(v)
	switch Mode(strings.ToLower(v)) {
	case ModeAuto:
		return Config{Mode: ModeAuto}
	case ModeBuiltin:
		return Config{Mode: ModeBuiltin}
	case ModeOff:
		return Config{Mode: ModeOff}
	}
	return Config{Mode: ModeFile, File: v}
}

// CatalogueSource supplies a build's catalogue (for example one edited in an admin app). Return
// ErrCatalogueNotConfigured when it has none, and the built-in catalogue is used.
type CatalogueSource func(ctx context.Context) (*Catalogue, error)

// ErrCatalogueNotConfigured is a CatalogueSource's answer when it has nothing configured.
var ErrCatalogueNotConfigured = errors.New("onboarding: no catalogue configured")

// Installed is a starter personality an Installer put in the account.
type Installed struct {
	PersonalityID uuid.UUID
	Name          string
}

// Installer installs the personality a SourceRef of its kind names into the account.
type Installer func(ctx context.Context, userID uuid.UUID, ref SourceRef) (Installed, error)

// Presentation is what the chooser can tell about the personality a source names before it is
// installed.
type Presentation struct {
	// AvatarPath is the starter's portrait as a path on the API (e.g. "/nexus/listings/{id}/cover");
	// the app prefixes its API URL. Empty: no portrait.
	AvatarPath string
	// NoPictures is true when the starter comes without a portrait and pictures (no expressions,
	// or image style "none"), so the chooser can say so before someone picks it.
	NoPictures bool
}

// Presenter describes the personality a SourceRef of its kind names, for the chooser. ok false
// means it does not know (the option is shown without a portrait or a pictures label). It runs on
// every catalogue read for a pending account, so it should be quick (cache what it looks up).
type Presenter func(ctx context.Context, ref SourceRef) (p Presentation, ok bool)

// presentTimeout bounds describing all of a catalogue's sources on one read.
const presentTimeout = 2 * time.Second

var (
	seamMu     sync.RWMutex
	catSource  CatalogueSource
	installers = map[string]Installer{}
	presenters = map[string]Presenter{}
)

// SetCatalogueSource links the build's catalogue source (nil unlinks it).
func SetCatalogueSource(s CatalogueSource) {
	seamMu.Lock()
	defer seamMu.Unlock()
	catSource = s
}

// RegisterInstaller links the installer for SourceRef.Kind kind (nil unregisters it).
func RegisterInstaller(kind string, inst Installer) {
	seamMu.Lock()
	defer seamMu.Unlock()
	if inst == nil {
		delete(installers, kind)
		return
	}
	installers[kind] = inst
}

// RegisterPresenter links the presenter for SourceRef.Kind kind (nil unregisters it).
func RegisterPresenter(kind string, p Presenter) {
	seamMu.Lock()
	defer seamMu.Unlock()
	if p == nil {
		delete(presenters, kind)
		return
	}
	presenters[kind] = p
}

func linkedPresenter(kind string) Presenter {
	seamMu.RLock()
	defer seamMu.RUnlock()
	return presenters[kind]
}

func linkedSource() CatalogueSource {
	seamMu.RLock()
	defer seamMu.RUnlock()
	return catSource
}

func linkedInstaller(kind string) Installer {
	seamMu.RLock()
	defer seamMu.RUnlock()
	return installers[kind]
}

// Store is what onboarding needs from the datastore.
type Store interface {
	MarkOnboardingPending(ctx context.Context, userID uuid.UUID) (bool, error)
	GetOnboardingState(ctx context.Context, userID uuid.UUID) (datastore.OnboardingState, error)
	ClaimOnboardingChoice(ctx context.Context, userID uuid.UUID, optionID string) (bool, error)
	ReleaseOnboardingChoice(ctx context.Context, userID uuid.UUID, optionID string) error
	RecordOnboardingChoice(ctx context.Context, rec datastore.OnboardingChoiceRecord) error
	SkipOnboarding(ctx context.Context, userID uuid.UUID) error
	RestartOnboarding(ctx context.Context, userID uuid.UUID) error
	HasPersonality(ctx context.Context, userID uuid.UUID) (bool, error)
	CreatePersonality(ctx context.Context, userID uuid.UUID, p models.Personality) (*models.Personality, error)
	SetDefaultPersonality(ctx context.Context, userID, personalityID uuid.UUID) error
	AppendPersonalityScratchpad(ctx context.Context, userID, personalityID uuid.UUID, note string, maxChars int) (*models.Personality, error)
}

// Errors Choose and Skip report to the caller.
var (
	// ErrUnavailable: the deployment offers no onboarding (off, or no catalogue).
	ErrUnavailable = errors.New("onboarding is not available")
	// ErrUnknownOption: the option is not in the current catalogue.
	ErrUnknownOption = errors.New("that starter is not in the onboarding catalogue")
	// ErrNotPending: the account already chose or skipped, or was never offered onboarding.
	ErrNotPending = errors.New("onboarding is not pending for this account")
	// ErrNotRestartable: onboarding cannot start over for this account (see Restart).
	ErrNotRestartable = errors.New("onboarding cannot be restarted for this account")
	// ErrInstallFailed: the chosen starter could not be installed; the account may choose again.
	ErrInstallFailed = errors.New("the starter could not be set up")
)

// DefaultTimeout bounds one choice's install (a marketplace install copies pictures). A source
// gets two thirds of it, leaving the inline fallback time to run.
const DefaultTimeout = 20 * time.Second

// settleTimeout bounds the writes that follow an install.
const settleTimeout = 10 * time.Second

// SourceInline is the audit source of an option installed from its inline personality.
const SourceInline = "inline"

// Service runs new-account onboarding.
type Service struct {
	store   Store
	logger  *zap.Logger
	cfg     Config
	timeout time.Duration
	// file is the ModeFile catalogue, loaded once at start.
	file *Catalogue
	// source and installer override the linked seams (tests).
	source    func() CatalogueSource
	installer func(kind string) Installer
}

// NewService returns the onboarding service for the deployment's config. A catalogue file that
// fails to load is logged and the built-in catalogue used instead.
func NewService(store Store, logger *zap.Logger, cfg Config) *Service {
	if logger == nil {
		logger = zap.NewNop()
	}
	s := &Service{store: store, logger: logger, cfg: cfg, timeout: DefaultTimeout, source: linkedSource, installer: linkedInstaller}
	if cfg.Mode == ModeFile {
		cat, err := LoadCatalogueFile(cfg.File)
		if err != nil {
			logger.Error("onboarding: could not load ONBOARDING_CATALOGUE; using the built-in catalogue",
				zap.String("file", cfg.File), zap.Error(err))
		} else {
			s.file = cat
		}
	}
	if _, err := BuiltinCatalogue(); err != nil {
		logger.Error("onboarding: the built-in catalogue does not load", zap.Error(err))
	}
	return s
}

// Enabled reports whether new accounts are offered onboarding.
func (s *Service) Enabled() bool {
	if s == nil {
		return false
	}
	switch s.cfg.Mode {
	case ModeOff:
		return false
	case ModeAuto:
		return s.source() != nil
	default:
		return true
	}
}

// MarkNewAccount offers onboarding to a just-created account. It is a datastore
// UserProvisionedHook: best-effort, and it never fails the signup.
func (s *Service) MarkNewAccount(ctx context.Context, userID uuid.UUID) {
	if !s.Enabled() || s.store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, err := s.store.MarkOnboardingPending(ctx, userID); err != nil {
		s.logger.Warn("onboarding: could not mark the new account", zap.String("user_id", userID.String()), zap.Error(err))
	}
}

// Catalogue returns the catalogue the chooser offers now. ErrUnavailable when there is none.
func (s *Service) Catalogue(ctx context.Context) (*Catalogue, error) {
	if !s.Enabled() {
		return nil, ErrUnavailable
	}
	if src := s.source(); src != nil {
		cat, err := callSource(ctx, src)
		switch {
		case err == nil:
			verr := cat.Validate()
			if verr == nil {
				return cat, nil
			}
			s.logger.Error("onboarding: the linked catalogue is invalid; using the built-in one", zap.Error(verr))
		case errors.Is(err, ErrCatalogueNotConfigured):
		default:
			s.logger.Warn("onboarding: the linked catalogue failed; using the built-in one", zap.Error(err))
		}
	}
	if s.cfg.Mode == ModeFile && s.file != nil {
		return cloneCatalogue(s.file)
	}
	cat, err := BuiltinCatalogue()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return cat, nil
}

func callSource(ctx context.Context, src CatalogueSource) (cat *Catalogue, err error) {
	defer func() {
		if v := recover(); v != nil {
			cat, err = nil, fmt.Errorf("onboarding: catalogue source panicked: %v", v)
		}
	}()
	cat, err = src(ctx)
	if err == nil && cat == nil {
		err = ErrCatalogueNotConfigured
	}
	return cat, err
}

// State is an account's onboarding as the app sees it.
type State struct {
	// Status is "pending", "chosen", "skipped", or "" (never offered).
	Status string `json:"status"`
	// OptionID is the option chosen.
	OptionID string `json:"option_id,omitempty"`
	// StarterPersonalityID is the installed starter.
	StarterPersonalityID *uuid.UUID `json:"starter_personality_id"`
	// Catalogue is what the chooser offers, while pending and when there is one.
	Catalogue *PublicCatalogue `json:"catalogue,omitempty"`
	// Starters are the chosen option's chips (empty: the app's generic set).
	Starters []Starter `json:"starters,omitempty"`
	// CanRestart is true when onboarding is over (chosen or skipped) and the deployment still has
	// a catalogue, so the account may pick a starter again (Restart): after deleting every
	// personality, or from the personalities page's "add" card.
	CanRestart bool `json:"can_restart,omitempty"`
}

// PublicCatalogue is the catalogue without prompts or source references.
type PublicCatalogue struct {
	Heading    string           `json:"heading"`
	Subheading string           `json:"subheading,omitempty"`
	Categories []PublicCategory `json:"categories"`
}

// PublicCategory is a category as the chooser shows it.
type PublicCategory struct {
	ID          string         `json:"id"`
	Label       string         `json:"label"`
	Description string         `json:"description,omitempty"`
	Emoji       string         `json:"emoji,omitempty"`
	Options     []PublicOption `json:"options"`
}

// PublicOption is a starter as the chooser shows it.
type PublicOption struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Tagline     string `json:"tagline,omitempty"`
	AccentColor string `json:"accent_color,omitempty"`
	// AvatarURL is the picture the catalogue sets for the card.
	AvatarURL string `json:"avatar_url,omitempty"`
	// AvatarPath, when AvatarURL is empty, is the starter's own portrait as a path on the API
	// (from a Presenter); the app prefixes its API URL.
	AvatarPath string `json:"avatar_path,omitempty"`
	// NoPictures is true when the starter comes without a portrait or pictures: an inline
	// personality (it is installed from its prompt alone), or a source its Presenter says has none.
	NoPictures bool `json:"no_pictures,omitempty"`
}

// Public strips the catalogue down to what the chooser shows.
func (c *Catalogue) Public() *PublicCatalogue {
	out := &PublicCatalogue{Heading: c.Heading, Subheading: c.Subheading, Categories: []PublicCategory{}}
	if strings.TrimSpace(out.Heading) == "" {
		out.Heading = DefaultHeading
	}
	for _, cat := range c.Categories {
		pc := PublicCategory{ID: cat.ID, Label: cat.Label, Description: cat.Description, Emoji: cat.Emoji, Options: []PublicOption{}}
		for _, o := range cat.Options {
			accent := o.AccentColor
			if accent == "" && o.Personality != nil {
				accent = o.Personality.AccentColor
			}
			pc.Options = append(pc.Options, PublicOption{
				ID: o.ID, Name: o.Name, Tagline: o.Tagline, AccentColor: accent, AvatarURL: o.AvatarURL,
				// An inline personality is installed from its prompt alone: no portrait, no pictures.
				NoPictures: o.Source == nil,
			})
		}
		out.Categories = append(out.Categories, pc)
	}
	return out
}

// State returns the account's onboarding, with the catalogue while it is pending.
func (s *Service) State(ctx context.Context, userID uuid.UUID) (State, error) {
	st, err := s.store.GetOnboardingState(ctx, userID)
	if err != nil {
		return State{}, err
	}
	out := State{Status: st.Status, OptionID: st.OptionID, StarterPersonalityID: st.PersonalityID}
	switch st.Status {
	case datastore.OnboardingPending:
		// No catalogue (onboarding since turned off, or it fails to load): the app falls back to
		// the wizard.
		if cat, err := s.Catalogue(ctx); err == nil {
			out.Catalogue = s.present(ctx, cat)
		}
	case datastore.OnboardingChosen:
		if cat, err := s.Catalogue(ctx); err == nil {
			out.CanRestart = st.PersonalityID != nil || st.Abandoned
			if category, opt, ok := cat.FindOption(st.OptionID); ok {
				out.Starters = StartersFor(category, opt)
			}
		}
	case datastore.OnboardingSkipped, "":
		// Skipped, or never offered (an account from before the deployment had onboarding): the
		// starters can still be picked from the personalities page.
		_, err := s.Catalogue(ctx)
		out.CanRestart = err == nil
	}
	return out, nil
}

// present is cat.Public() with what each source's Presenter knows about its personality filled in.
// A presenter that fails, panics or runs out of time leaves its option as Public() made it.
func (s *Service) present(ctx context.Context, cat *Catalogue) *PublicCatalogue {
	out := cat.Public()
	pctx, cancel := context.WithTimeout(ctx, presentTimeout)
	defer cancel()
	for i, c := range cat.Categories {
		for j, o := range c.Options {
			if o.Source == nil {
				continue
			}
			p := linkedPresenter(o.Source.Kind)
			if p == nil || pctx.Err() != nil {
				continue
			}
			got, ok := callPresenter(pctx, p, *o.Source)
			if !ok {
				continue
			}
			pub := &out.Categories[i].Options[j]
			if pub.AvatarURL == "" {
				pub.AvatarPath = got.AvatarPath
			}
			pub.NoPictures = got.NoPictures
		}
	}
	return out
}

// callPresenter runs a Presenter, reading a panic as "does not know".
func callPresenter(ctx context.Context, p Presenter, ref SourceRef) (got Presentation, ok bool) {
	defer func() {
		if v := recover(); v != nil {
			got, ok = Presentation{}, false
		}
	}()
	return p(ctx, ref)
}

// Choice is the starter a Choose installed.
type Choice struct {
	PersonalityID uuid.UUID `json:"personality_id"`
	Name          string    `json:"name"`
	Starters      []Starter `json:"starters,omitempty"`
}

// Choose installs the option's starter for a pending account: claims the choice (once), installs
// the personality, seeds its scratchpad with the activities, makes it the default (unless the
// account already has personalities) and records it.
// If the install fails the claim is released, so the person can choose again. Choosing the same
// option again after it succeeded returns the same starter.
func (s *Service) Choose(ctx context.Context, userID uuid.UUID, optionID string) (Choice, error) {
	cat, err := s.Catalogue(ctx)
	if err != nil {
		return Choice{}, ErrUnavailable
	}
	category, opt, ok := cat.FindOption(optionID)
	if !ok {
		return Choice{}, ErrUnknownOption
	}
	starters := StartersFor(category, opt)

	claimed, err := s.store.ClaimOnboardingChoice(ctx, userID, optionID)
	if err != nil {
		return Choice{}, err
	}
	if !claimed {
		st, err := s.store.GetOnboardingState(ctx, userID)
		if err == nil && st.Status == datastore.OnboardingChosen && st.OptionID == optionID && st.PersonalityID != nil {
			return Choice{PersonalityID: *st.PersonalityID, Name: opt.Name, Starters: starters}, nil
		}
		return Choice{}, ErrNotPending
	}

	// Outlive a client that hangs up mid-install, but not forever.
	ictx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.timeout)
	defer cancel()
	log := s.logger.With(zap.String("user_id", userID.String()), zap.String("option_id", optionID))

	// An account that already has personalities (it came back through the "add" card) keeps its
	// default: the starter is added beside them rather than taking over. If this cannot be
	// read, treat the account as having some, which also leaves its default alone.
	hadPersonality, perr := s.store.HasPersonality(ictx, userID)
	if perr != nil {
		log.Warn("onboarding: could not check the account's personalities", zap.Error(perr))
		hadPersonality = true
	}

	rec := datastore.OnboardingChoiceRecord{UserID: userID, OptionID: optionID}
	installed, source, fallbackReason, err := s.install(ictx, userID, opt)
	// The install may have used all of its time; the account still has to learn how it ended.
	ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), settleTimeout)
	defer cancel()
	rec.FallbackReason = fallbackReason
	if err != nil {
		rec.Err = err
		log.Error("onboarding: could not install the chosen starter", zap.Error(err))
		if rerr := s.store.RecordOnboardingChoice(ctx, rec); rerr != nil {
			log.Warn("onboarding: could not record the failed choice", zap.Error(rerr))
		}
		if rerr := s.store.ReleaseOnboardingChoice(ctx, userID, optionID); rerr != nil {
			log.Warn("onboarding: could not release the failed choice", zap.Error(rerr))
		}
		return Choice{}, fmt.Errorf("%w: %v", ErrInstallFailed, err)
	}
	rec.PersonalityID, rec.PersonalityName, rec.Source = installed.PersonalityID, installed.Name, source

	if seed := ScratchpadSeed(cat, category, ActivitiesFor(category, opt)); seed != "" {
		if _, err := s.store.AppendPersonalityScratchpad(ctx, userID, installed.PersonalityID, seed, 0); err != nil {
			log.Warn("onboarding: could not seed the starter's scratchpad", zap.Error(err))
		}
	}
	if !hadPersonality {
		if err := s.store.SetDefaultPersonality(ctx, userID, installed.PersonalityID); err != nil {
			log.Warn("onboarding: could not make the starter the default personality", zap.Error(err))
		}
	}
	if err := s.store.RecordOnboardingChoice(ctx, rec); err != nil {
		log.Warn("onboarding: could not record the starter", zap.Error(err))
	}
	log.Info("onboarding: starter installed",
		zap.String("personality_id", installed.PersonalityID.String()),
		zap.String("source", source), zap.String("fallback_reason", fallbackReason))
	return Choice{PersonalityID: installed.PersonalityID, Name: installed.Name, Starters: starters}, nil
}

// install puts the option's personality in the account: its source first, then its inline
// personality. It returns the audit source and, when the source was not used, why.
func (s *Service) install(ctx context.Context, userID uuid.UUID, opt *Option) (Installed, string, string, error) {
	var reason string
	if ref := opt.Source; ref != nil {
		inst := s.installer(ref.Kind)
		if inst == nil {
			reason = fmt.Sprintf("no installer for source kind %q", ref.Kind)
		} else {
			sctx, cancel := context.WithTimeout(ctx, s.timeout*2/3)
			installed, err := callInstaller(sctx, inst, userID, *ref)
			cancel()
			switch {
			case err != nil:
				reason = err.Error()
			case installed.PersonalityID == uuid.Nil:
				reason = "source installed no personality"
			default:
				if installed.Name == "" {
					installed.Name = opt.Name
				}
				return installed, ref.Kind, "", nil
			}
		}
		if opt.Personality == nil {
			return Installed{}, ref.Kind, reason, errors.New(reason)
		}
		s.logger.Warn("onboarding: starter source failed; installing the inline personality",
			zap.String("option_id", opt.ID), zap.String("reason", reason))
	}
	p := opt.Personality
	if p == nil {
		return Installed{}, SourceInline, reason, errors.New("option has no personality")
	}
	accent := p.AccentColor
	if accent == "" {
		accent = opt.AccentColor
	}
	model := models.Personality{Name: p.Name, SystemPrompt: p.SystemPrompt, ImageStyle: p.ImageStyle, ExpressionsEnabled: p.expressionsOn()}
	if accent != "" {
		model.AccentColor = &accent
	}
	created, err := s.store.CreatePersonality(ctx, userID, model)
	if err != nil {
		return Installed{}, SourceInline, reason, err
	}
	return Installed{PersonalityID: created.ID, Name: created.Name}, SourceInline, reason, nil
}

// callInstaller runs an Installer, turning a panic into an error so the fallback still runs.
func callInstaller(ctx context.Context, inst Installer, userID uuid.UUID, ref SourceRef) (installed Installed, err error) {
	defer func() {
		if v := recover(); v != nil {
			installed, err = Installed{}, fmt.Errorf("onboarding: %s installer panicked", ref.Kind)
		}
	}()
	return inst(ctx, userID, ref)
}

// Skip records that a pending account sets things up itself (the wizard).
func (s *Service) Skip(ctx context.Context, userID uuid.UUID) error {
	if err := s.store.SkipOnboarding(ctx, userID); err != nil {
		if errors.Is(err, datastore.ErrOnboardingNotPending) {
			return ErrNotPending
		}
		return err
	}
	return nil
}

// Restart puts an account's onboarding to pending so it can pick a starter: one that finished
// onboarding (chose a starter, or skipped) or was never offered it (made before the deployment had
// onboarding). The personalities page offers it from its "add" card and its empty state. It
// refuses an account that is already choosing, one still installing its choice (unless that install
// was abandoned, see datastore.OnboardingState), and a deployment with no catalogue.
func (s *Service) Restart(ctx context.Context, userID uuid.UUID) error {
	if _, err := s.Catalogue(ctx); err != nil {
		return ErrUnavailable
	}
	if err := s.store.RestartOnboarding(ctx, userID); err != nil {
		if errors.Is(err, datastore.ErrOnboardingNotRestartable) {
			return ErrNotRestartable
		}
		return err
	}
	return nil
}
