package models

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The reasoning and context-window tables fail closed: a model they do not list has no reasoning
// setting and the default window, and nothing else reports it. So every seeded model has to be in
// the tables or named here with the reason. A model that is added to the tables later has to
// leave these lists.
func TestAvailableModels_AreInTheModelTables(t *testing.T) {
	noReasoning := map[string]string{
		"gpt-4o":       "does not reason",
		"gpt-4o-mini":  "does not reason",
		"gpt-4.1-mini": "does not reason",
		"gpt-6-sol":    "to verify against OpenAI's model page",
		"gpt-6-luna":   "to verify against OpenAI's model page",
	}
	defaultWindow := map[string]string{
		"gpt-6-sol":       "to verify against OpenAI's model page",
		"gpt-6-luna":      "to verify against OpenAI's model page",
		"mimo-v2.6-pro":   "to verify against Xiaomi's model page",
		"mimo-v2.6-flash": "to verify against Xiaomi's model page",
	}
	seeded := map[string]bool{}
	for _, m := range AvailableModels {
		seeded[m.Name] = true

		_, excepted := noReasoning[m.Name]
		support := ReasoningSupportFor(string(m.Provider), m.Name)
		assert.Equal(t, excepted, support == ReasoningSupportNone,
			"%s: reasoning support is %q; add it to reasoning_models.go or to the exceptions here, not both", m.Name, support)

		_, excepted = defaultWindow[m.Name]
		listed := slices.ContainsFunc(contextWindows, func(w struct {
			prefix string
			tokens int64
		}) bool {
			return strings.HasPrefix(normalizeModelName(m.Name), w.prefix)
		})
		assert.Equal(t, excepted, !listed,
			"%s: add it to context_window.go or to the exceptions here, not both", m.Name)
	}
	for _, exceptions := range []map[string]string{noReasoning, defaultWindow} {
		for name := range exceptions {
			require.True(t, seeded[name], "%s is no longer seeded; remove its exception", name)
		}
	}
}
