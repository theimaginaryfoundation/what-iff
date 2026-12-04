// Package onboarding gives a brand-new account a starting point: a starter ("guide") personality,
// made the account's default, that the app opens the first chat with. The guide can then walk
// the person through the app and, if they want one, create a personality of their own.
//
// It runs once per account, right after the account is created (a datastore
// UserProvisionedHook), and never blocks or fails the signup.
//
// Where the starter comes from:
//   - A build may link a Source (SetSource) that installs its own guide. If the Source fails or
//     is not configured, the built-in guide (starter_personality.go) is installed instead.
//   - Without a linked Source the built-in guide is installed only when the deployment opts in
//     (Mode "builtin"); by default such a build installs nothing and keeps the
//     create-your-first-personality flow.
package onboarding

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// Mode is the deployment's onboarding setting (STARTER_PERSONALITY).
type Mode string

const (
	// ModeAuto installs a starter when the build links a Source (falling back to the built-in
	// guide), and nothing otherwise. The default.
	ModeAuto Mode = ""
	// ModeBuiltin always installs a starter: the build's Source when linked, else the built-in guide.
	ModeBuiltin Mode = "builtin"
	// ModeOff installs nothing, whatever the build links.
	ModeOff Mode = "off"
)

// ParseMode reads a STARTER_PERSONALITY value. Unknown values are ModeAuto, reported by ok=false
// so the caller can warn.
func ParseMode(v string) (Mode, bool) {
	switch m := Mode(strings.ToLower(strings.TrimSpace(v))); m {
	case ModeAuto, ModeBuiltin, ModeOff:
		return m, true
	default:
		return ModeAuto, false
	}
}

// SourceBuiltin is the Installed.Source of the built-in guide.
const SourceBuiltin = "builtin"

// Installed is a starter personality a Source put in the account.
type Installed struct {
	PersonalityID uuid.UUID
	Name          string
	// Source names where it came from, for the audit trail.
	Source string
}

// Source installs a build-chosen starter personality into a new account. Return
// ErrSourceNotConfigured when the build has nothing configured to install (the built-in guide is
// used instead, without logging a failure).
type Source func(ctx context.Context, userID uuid.UUID) (Installed, error)

// ErrSourceNotConfigured is a Source's answer when it has no starter configured.
var ErrSourceNotConfigured = errors.New("onboarding: no starter configured")

var (
	sourceMu sync.RWMutex
	source   Source
)

// SetSource links the build's starter Source (nil unlinks it). A private build calls it from a
// plugin; the open-source build links none.
func SetSource(s Source) {
	sourceMu.Lock()
	defer sourceMu.Unlock()
	source = s
}

func linkedSource() Source {
	sourceMu.RLock()
	defer sourceMu.RUnlock()
	return source
}

// Store is what provisioning needs from the datastore.
type Store interface {
	ClaimStarterProvisioning(ctx context.Context, userID uuid.UUID) (bool, error)
	CreatePersonality(ctx context.Context, userID uuid.UUID, p models.Personality) (*models.Personality, error)
	SetDefaultPersonality(ctx context.Context, userID, personalityID uuid.UUID) error
	RecordStarterPersonality(ctx context.Context, rec datastore.StarterProvisioningRecord) error
}

// DefaultTimeout bounds one account's provisioning. It runs in the signup request, so it is kept
// short; a slow Source falls back to the built-in guide only if time remains.
const DefaultTimeout = 15 * time.Second

// Provisioner installs the starter personality into new accounts.
type Provisioner struct {
	store   Store
	logger  *zap.Logger
	mode    Mode
	timeout time.Duration
	// source overrides the linked Source (tests).
	source func() Source
}

// NewProvisioner returns a Provisioner for the deployment's mode.
func NewProvisioner(store Store, logger *zap.Logger, mode Mode) *Provisioner {
	if logger == nil {
		logger = zap.NewNop()
	}
	return &Provisioner{store: store, logger: logger, mode: mode, timeout: DefaultTimeout, source: linkedSource}
}

// Enabled reports whether new accounts get a starter under the current mode and linked Source.
func (p *Provisioner) Enabled() bool {
	switch p.mode {
	case ModeOff:
		return false
	case ModeBuiltin:
		return true
	default:
		return p.source() != nil
	}
}

// Provision gives a just-created account its starter personality. It is a
// datastore.UserProvisionedHook: best-effort, idempotent per account (the claim is recorded
// before anything is installed, so it never runs twice), and it never returns an error.
func (p *Provisioner) Provision(ctx context.Context, userID uuid.UUID) {
	if p == nil || p.store == nil || !p.Enabled() {
		return
	}
	// Outlive a client that hangs up mid-signup, but not forever.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), p.timeout)
	defer cancel()
	log := p.logger.With(zap.String("user_id", userID.String()))

	claimed, err := p.store.ClaimStarterProvisioning(ctx, userID)
	if err != nil {
		log.Warn("onboarding: could not claim starter provisioning", zap.Error(err))
		return
	}
	if !claimed {
		return
	}

	rec := datastore.StarterProvisioningRecord{UserID: userID}
	installed, fallbackReason := p.installFromSource(ctx, userID, log)
	rec.FallbackReason = fallbackReason
	if installed.PersonalityID == uuid.Nil {
		installed, err = p.installBuiltin(ctx, userID)
		if err != nil {
			rec.Err = err
			log.Error("onboarding: could not install any starter personality",
				zap.String("fallback_reason", fallbackReason), zap.Error(err))
			if rerr := p.store.RecordStarterPersonality(ctx, rec); rerr != nil {
				log.Warn("onboarding: could not record the failed provisioning", zap.Error(rerr))
			}
			return
		}
	}
	rec.PersonalityID = installed.PersonalityID
	rec.PersonalityName = installed.Name
	rec.Source = installed.Source

	if err := p.store.SetDefaultPersonality(ctx, userID, installed.PersonalityID); err != nil {
		log.Warn("onboarding: could not make the starter the default personality",
			zap.String("personality_id", installed.PersonalityID.String()), zap.Error(err))
	}
	if err := p.store.RecordStarterPersonality(ctx, rec); err != nil {
		log.Warn("onboarding: could not record the starter personality", zap.Error(err))
	}
	log.Info("onboarding: starter personality installed",
		zap.String("personality_id", installed.PersonalityID.String()),
		zap.String("source", installed.Source),
		zap.String("fallback_reason", fallbackReason))
}

// installFromSource tries the linked Source. It returns a zero Installed (and why) when the
// built-in guide should be used instead.
func (p *Provisioner) installFromSource(ctx context.Context, userID uuid.UUID, log *zap.Logger) (Installed, string) {
	src := p.source()
	if src == nil {
		return Installed{}, ""
	}
	// Leave the built-in fallback time to run if the source hangs.
	sctx, cancel := context.WithTimeout(ctx, p.timeout*2/3)
	defer cancel()
	installed, err := callSource(sctx, src, userID)
	switch {
	case errors.Is(err, ErrSourceNotConfigured):
		return Installed{}, "not configured"
	case err != nil:
		log.Warn("onboarding: starter source failed; installing the built-in guide", zap.Error(err))
		return Installed{}, err.Error()
	case installed.PersonalityID == uuid.Nil:
		log.Warn("onboarding: starter source installed nothing; installing the built-in guide")
		return Installed{}, "source returned no personality"
	}
	if installed.Source == "" {
		installed.Source = "source"
	}
	return installed, ""
}

// callSource runs a Source, turning a panic into an error so the built-in fallback still runs.
func callSource(ctx context.Context, src Source, userID uuid.UUID) (installed Installed, err error) {
	defer func() {
		if v := recover(); v != nil {
			installed, err = Installed{}, errors.New("onboarding: starter source panicked")
		}
	}()
	return src(ctx, userID)
}

func (p *Provisioner) installBuiltin(ctx context.Context, userID uuid.UUID) (Installed, error) {
	created, err := p.store.CreatePersonality(ctx, userID, BuiltinStarter())
	if err != nil {
		return Installed{}, err
	}
	return Installed{PersonalityID: created.ID, Name: created.Name, Source: SourceBuiltin}, nil
}
