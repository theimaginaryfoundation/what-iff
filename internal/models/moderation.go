package models

import (
	"errors"
	"fmt"
	"strings"
)

// Content moderation (ADR 0x055): what a turn refused by the deployment's moderation check looks
// like to callers. The check itself is a build's (agent.moderateTurnText); by default there is none.

// ModerationStage says which text a moderation check looked at.
type ModerationStage string

const (
	// ModerationStageInput is the user message a turn answers, checked before the model is called.
	ModerationStageInput ModerationStage = "input"
	// ModerationStageOutput is the reply a turn generated, checked before it is saved.
	ModerationStageOutput ModerationStage = "output"
)

// ErrContentBlocked matches every *ContentBlockedError (errors.Is).
var ErrContentBlocked = errors.New("content blocked by moderation")

// ErrModerationUnavailable: the moderation check could not run, and the deployment refuses turns
// it cannot check.
var ErrModerationUnavailable = errors.New("content moderation is unavailable")

// ContentBlockedError is a turn refused by a moderation check.
type ContentBlockedError struct {
	Stage ModerationStage
	// Categories names what the text was blocked for, in the deployment's own vocabulary.
	Categories []string
	// Strikes and StrikeLimit are how many standing violations the sender has and how many the
	// deployment allows (0: it counts none, or sets no limit). Suspended: the sender is held back
	// and every turn is refused until someone reviews the account.
	Strikes     int
	StrikeLimit int
	Suspended   bool
}

func (e *ContentBlockedError) Error() string {
	what := "message"
	if e.Stage == ModerationStageOutput {
		what = "reply"
	}
	switch {
	case e.Suspended && len(e.Categories) == 0:
		return "content blocked by moderation: the account is suspended pending review"
	case len(e.Categories) == 0:
		return fmt.Sprintf("content blocked by moderation: the %s was refused", what)
	default:
		return fmt.Sprintf("content blocked by moderation: the %s was refused (%s)", what, strings.Join(e.Categories, ", "))
	}
}

// Is makes errors.Is(err, ErrContentBlocked) true.
func (e *ContentBlockedError) Is(target error) bool { return target == ErrContentBlocked }

// ContentBlockedDetails is ErrorResponse.Details for ErrCodeContentBlocked.
type ContentBlockedDetails struct {
	Stage       ModerationStage `json:"stage"`
	Categories  []string        `json:"categories"`
	Strikes     int             `json:"strikes"`
	StrikeLimit int             `json:"strike_limit"`
	Suspended   bool            `json:"suspended"`
}

// Details is the error's ContentBlockedDetails; Categories is never null.
func (e *ContentBlockedError) Details() ContentBlockedDetails {
	cats := e.Categories
	if cats == nil {
		cats = []string{}
	}
	return ContentBlockedDetails{Stage: e.Stage, Categories: cats, Strikes: e.Strikes, StrikeLimit: e.StrikeLimit, Suspended: e.Suspended}
}
