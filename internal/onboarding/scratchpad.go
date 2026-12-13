package onboarding

import "strings"

// ScratchpadHeading starts the section onboarding seeds into a starter's scratchpad.
const ScratchpadHeading = "## Getting started (seeded when they picked you)"

const scratchpadOutro = "Cross items off or drop them as you go. Once they've found their feet, delete this whole section."

// scratchpadAskNote nudges the starter to ask its getting-to-know-you questions with the
// ask_user tool (tappable options) instead of ending a turn on a list of questions. It is code,
// not catalogue text, so a catalogue that sets its own scratchpad_intro keeps it. It is advice
// for the agent, not a rule: the tool is offered on interactive turns only.
const scratchpadAskNote = "When you need to ask them something to get going (what's in the fridge, what they're working on), use the ask_user tool with a few likely options rather than ending your turn on a list of questions. If the tool isn't available, ask one short question at a time."

// ScratchpadSeed is the section written into the chosen starter's scratchpad: why the person came
// and what to show them, for the starter to work through and then remove. Empty when there are no
// activities.
func ScratchpadSeed(cat *Catalogue, category *Category, activities []string) string {
	if len(activities) == 0 {
		return ""
	}
	intro := DefaultScratchpadIntro
	if cat != nil && strings.TrimSpace(cat.ScratchpadIntro) != "" {
		intro = strings.TrimSpace(cat.ScratchpadIntro)
	}
	label := "a look around"
	if category != nil && strings.TrimSpace(category.Label) != "" {
		label = strings.TrimSpace(category.Label)
	}
	intro = strings.ReplaceAll(intro, "{category}", label)

	var b strings.Builder
	b.WriteString(ScratchpadHeading)
	b.WriteString("\n")
	b.WriteString(intro)
	b.WriteString("\n")
	for _, a := range activities {
		b.WriteString("- ")
		b.WriteString(strings.Join(strings.Fields(a), " "))
		b.WriteString("\n")
	}
	b.WriteString(scratchpadAskNote)
	b.WriteString("\n")
	b.WriteString(scratchpadOutro)
	return b.String()
}
