package onboarding

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Catalogue is what the new-account chooser offers: categories ("what brings you here?"), each
// with the starter personalities ("options") someone who came for it can start with, plus the
// activities seeded into the chosen starter's scratchpad and the starter chips its first thread
// shows. It is JSON: the built-in one is embedded (catalogue/), a deployment may load its own
// from a file, and a build may link a CatalogueSource (the hosted admin app edits one).
type Catalogue struct {
	// Heading is the chooser's first question; empty uses DefaultHeading.
	Heading string `json:"heading,omitempty"`
	// Subheading is an optional line under the heading.
	Subheading string `json:"subheading,omitempty"`
	// ScratchpadIntro is written above the activities in the starter's scratchpad; empty uses
	// DefaultScratchpadIntro. "{category}" is replaced with the chosen category's label.
	ScratchpadIntro string     `json:"scratchpad_intro,omitempty"`
	Categories      []Category `json:"categories"`
}

// Category is one answer to "what brings you here?".
type Category struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	// Emoji is shown on the category's card.
	Emoji   string   `json:"emoji,omitempty"`
	Options []Option `json:"options"`
	// Activities are seeded into the chosen starter's scratchpad: things worth showing someone
	// who came for this.
	Activities []string `json:"activities,omitempty"`
	// Starters are the chips the first thread shows; empty uses the app's generic set.
	Starters []Starter `json:"starters,omitempty"`
}

// Option is one starter personality a category offers. Its personality comes from Source (a
// reference a build's installer resolves, e.g. a Nexus listing) or Personality (inline); with both,
// Source is tried first and Personality is the fallback.
type Option struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Tagline     string `json:"tagline,omitempty"`
	AccentColor string `json:"accent_color,omitempty"`
	// AvatarURL is an optional picture for the option's card.
	AvatarURL   string           `json:"avatar_url,omitempty"`
	Source      *SourceRef       `json:"source,omitempty"`
	Personality *PersonalitySpec `json:"personality,omitempty"`
	// Activities are added after the category's.
	Activities []string `json:"activities,omitempty"`
	// Starters, when set, replace the category's.
	Starters []Starter `json:"starters,omitempty"`
}

// SourceRef names a personality a build knows how to install (RegisterInstaller).
type SourceRef struct {
	// Kind picks the installer, e.g. "nexus".
	Kind string `json:"kind"`
	// Ref is what the installer installs, e.g. a listing id.
	Ref string `json:"ref"`
	// Version optionally pins a version of Ref.
	Version *int `json:"version,omitempty"`
}

// PersonalitySpec is a starter personality defined inline.
type PersonalitySpec struct {
	Name         string `json:"name"`
	SystemPrompt string `json:"system_prompt,omitempty"`
	// SystemPromptFile, in a catalogue loaded from a file or the embedded one, names a file
	// (relative to the catalogue) holding the prompt. It is read into SystemPrompt on load.
	SystemPromptFile string `json:"system_prompt_file,omitempty"`
	AccentColor      string `json:"accent_color,omitempty"`
	// ImageStyle is the personality's image style (the same values as its settings: "auto", "anime",
	// ...). "none" is the no-pictures option: the personality never generates pictures and its
	// expressions are off, so an account that picks it lands straight in no-picture mode. Empty
	// leaves the style unset, as for any new personality.
	ImageStyle string `json:"image_style,omitempty"`
	// ExpressionsEnabled turns the personality's expression pictures on or off in chat. Unset means
	// on, except for ImageStyle "none", which always turns them off.
	ExpressionsEnabled *bool `json:"expressions_enabled,omitempty"`
}

// NoPictures reports whether the personality is the no-pictures kind: image style "none".
func (p *PersonalitySpec) NoPictures() bool {
	return p != nil && p.ImageStyle == models.ImageStyleNone
}

// expressionsOn is whether the personality's expressions are on.
func (p *PersonalitySpec) expressionsOn() bool {
	if p.NoPictures() {
		return false
	}
	return p.ExpressionsEnabled == nil || *p.ExpressionsEnabled
}

// Starter is a chip in the first thread: a label and the message choosing it sends.
type Starter struct {
	Label  string `json:"label"`
	Prompt string `json:"prompt"`
}

// DefaultHeading is the chooser's question when the catalogue sets none.
const DefaultHeading = "What brings you here?"

// DefaultScratchpadIntro heads the seeded activities when the catalogue sets none.
const DefaultScratchpadIntro = `They're new to WhatIff and picked you when they said they came for: {category}.
Ideas to weave in, one at a time, when the moment fits. Never list them all at once, and drop any that don't suit them.`

// Limits a catalogue must keep to; the chooser is laid out for them.
const (
	MaxCategories          = 8
	MaxOptionsPerCategory  = 6
	MaxActivities          = 12
	MaxStarters            = 6
	maxIDLen               = 40
	maxLabelLen            = 60
	maxDescriptionLen      = 200
	maxActivityLen         = 280
	maxStarterPromptLen    = 1000
	maxSystemPromptRunes   = 20000
	maxScratchpadIntroLen  = 600
	maxHeadingLen          = 120
	maxAvatarURLLen        = 2048
	maxImageStyleLen       = 40
	maxSourceRefLen        = 200
	maxSourceKindLen       = 40
	maxSubheadingLen       = 200
	maxTaglineLen          = 140
	maxEmojiLen            = 16
	maxStarterLabelLen     = 40
	maxAccentColorLen      = 32
	maxPersonalityNameLen  = 100
	maxCombinedActivities  = MaxActivities * 2
	maxCatalogueErrorsShow = 10
)

var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// ErrInvalidCatalogue wraps every validation failure.
var ErrInvalidCatalogue = errors.New("invalid onboarding catalogue")

// Validate checks the catalogue is one the chooser can show and every option is installable in
// principle (it names a source or carries a prompt). It reports every problem found, up to a
// handful, so an admin can fix them in one go.
func (c *Catalogue) Validate() error {
	if c == nil {
		return fmt.Errorf("%w: empty", ErrInvalidCatalogue)
	}
	v := &validator{}
	v.maxLen("heading", c.Heading, maxHeadingLen)
	v.maxLen("subheading", c.Subheading, maxSubheadingLen)
	v.maxLen("scratchpad_intro", c.ScratchpadIntro, maxScratchpadIntroLen)
	switch n := len(c.Categories); {
	case n == 0:
		v.add("categories: at least one is needed")
	case n > MaxCategories:
		v.add(fmt.Sprintf("categories: at most %d (has %d)", MaxCategories, n))
	}
	categoryIDs := map[string]bool{}
	optionIDs := map[string]bool{}
	for i, cat := range c.Categories {
		at := fmt.Sprintf("categories[%d]", i)
		if cat.ID != "" {
			at = fmt.Sprintf("category %q", cat.ID)
		}
		v.id(at+".id", cat.ID)
		if categoryIDs[cat.ID] && cat.ID != "" {
			v.add(at + ": id is used twice")
		}
		categoryIDs[cat.ID] = true
		v.required(at+".label", cat.Label, maxLabelLen)
		v.maxLen(at+".description", cat.Description, maxDescriptionLen)
		v.maxLen(at+".emoji", cat.Emoji, maxEmojiLen)
		v.activities(at, cat.Activities)
		v.starters(at, cat.Starters)
		switch n := len(cat.Options); {
		case n == 0:
			v.add(at + ": needs at least one option")
		case n > MaxOptionsPerCategory:
			v.add(fmt.Sprintf("%s: at most %d options (has %d)", at, MaxOptionsPerCategory, n))
		}
		for j, opt := range cat.Options {
			oat := fmt.Sprintf("%s.options[%d]", at, j)
			if opt.ID != "" {
				oat = fmt.Sprintf("option %q", opt.ID)
			}
			v.id(oat+".id", opt.ID)
			if optionIDs[opt.ID] && opt.ID != "" {
				v.add(oat + ": id is used twice (option ids are unique across the catalogue)")
			}
			optionIDs[opt.ID] = true
			v.required(oat+".name", opt.Name, maxPersonalityNameLen)
			v.maxLen(oat+".tagline", opt.Tagline, maxTaglineLen)
			v.maxLen(oat+".accent_color", opt.AccentColor, maxAccentColorLen)
			v.maxLen(oat+".avatar_url", opt.AvatarURL, maxAvatarURLLen)
			v.activities(oat, opt.Activities)
			v.starters(oat, opt.Starters)
			if opt.Source == nil && opt.Personality == nil {
				v.add(oat + ": needs a source or an inline personality")
			}
			if s := opt.Source; s != nil {
				v.required(oat+".source.kind", s.Kind, maxSourceKindLen)
				v.required(oat+".source.ref", s.Ref, maxSourceRefLen)
				if s.Version != nil && *s.Version <= 0 {
					v.add(oat + ".source.version: must be positive")
				}
			}
			if p := opt.Personality; p != nil {
				v.required(oat+".personality.name", p.Name, maxPersonalityNameLen)
				if strings.TrimSpace(p.SystemPrompt) == "" {
					v.add(oat + ".personality.system_prompt: required")
				} else if utf8.RuneCountInString(p.SystemPrompt) > maxSystemPromptRunes {
					v.add(fmt.Sprintf("%s.personality.system_prompt: at most %d characters", oat, maxSystemPromptRunes))
				}
				v.maxLen(oat+".personality.accent_color", p.AccentColor, maxAccentColorLen)
				v.maxLen(oat+".personality.image_style", p.ImageStyle, maxImageStyleLen)
			}
		}
	}
	return v.err()
}

// FindOption returns the option with the id and the category it is in.
func (c *Catalogue) FindOption(id string) (*Category, *Option, bool) {
	if c == nil || id == "" {
		return nil, nil, false
	}
	for i := range c.Categories {
		cat := &c.Categories[i]
		for j := range cat.Options {
			if cat.Options[j].ID == id {
				return cat, &cat.Options[j], true
			}
		}
	}
	return nil, nil, false
}

// ActivitiesFor is what the option's starter is seeded with: the category's activities, then the
// option's own, without repeats.
func ActivitiesFor(cat *Category, opt *Option) []string {
	var out []string
	seen := map[string]bool{}
	add := func(list []string) {
		for _, a := range list {
			a = strings.TrimSpace(a)
			if a == "" || seen[a] || len(out) >= maxCombinedActivities {
				continue
			}
			seen[a] = true
			out = append(out, a)
		}
	}
	if cat != nil {
		add(cat.Activities)
	}
	if opt != nil {
		add(opt.Activities)
	}
	return out
}

// StartersFor is the chips for the option's first thread: its own, else its category's. Nil means
// the app's generic set.
func StartersFor(cat *Category, opt *Option) []Starter {
	if opt != nil && len(opt.Starters) > 0 {
		return opt.Starters
	}
	if cat != nil && len(cat.Starters) > 0 {
		return cat.Starters
	}
	return nil
}

type validator struct{ problems []string }

func (v *validator) add(p string) { v.problems = append(v.problems, p) }

func (v *validator) maxLen(at, s string, n int) {
	if utf8.RuneCountInString(s) > n {
		v.add(fmt.Sprintf("%s: at most %d characters", at, n))
	}
}

func (v *validator) required(at, s string, n int) {
	if strings.TrimSpace(s) == "" {
		v.add(at + ": required")
		return
	}
	v.maxLen(at, s, n)
}

func (v *validator) id(at, id string) {
	switch {
	case id == "":
		v.add(at + ": required")
	case len(id) > maxIDLen || !idPattern.MatchString(id):
		v.add(fmt.Sprintf("%s: %q must be lowercase letters, digits, - or _ (at most %d)", at, id, maxIDLen))
	}
}

func (v *validator) activities(at string, list []string) {
	if len(list) > MaxActivities {
		v.add(fmt.Sprintf("%s.activities: at most %d", at, MaxActivities))
	}
	for i, a := range list {
		v.required(fmt.Sprintf("%s.activities[%d]", at, i), a, maxActivityLen)
	}
}

func (v *validator) starters(at string, list []Starter) {
	if len(list) > MaxStarters {
		v.add(fmt.Sprintf("%s.starters: at most %d", at, MaxStarters))
	}
	for i, s := range list {
		v.required(fmt.Sprintf("%s.starters[%d].label", at, i), s.Label, maxStarterLabelLen)
		v.required(fmt.Sprintf("%s.starters[%d].prompt", at, i), s.Prompt, maxStarterPromptLen)
	}
}

func (v *validator) err() error {
	if len(v.problems) == 0 {
		return nil
	}
	shown := v.problems
	more := ""
	if len(shown) > maxCatalogueErrorsShow {
		more = fmt.Sprintf(" (and %d more)", len(shown)-maxCatalogueErrorsShow)
		shown = shown[:maxCatalogueErrorsShow]
	}
	return fmt.Errorf("%w: %s%s", ErrInvalidCatalogue, strings.Join(shown, "; "), more)
}
