package onboarding

import "strings"

// ScratchpadHeading starts the section onboarding seeds into a starter's scratchpad.
const ScratchpadHeading = "## Getting started (seeded when they picked you)"

const scratchpadOutro = "Cross items off or drop them as you go. Once they've found their feet, delete this whole section."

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
	b.WriteString(scratchpadOutro)
	return b.String()
}
