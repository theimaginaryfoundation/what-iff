package onboarding

import "github.com/theimaginaryfoundation/what-iff/internal/models"

// This file is the one place the built-in starter ("guide") personality is defined.
//
// PLACEHOLDER: the system prompt below is a deliberate placeholder until the real guide prompt is
// written. Replace BuiltinStarterSystemPrompt (and, if wanted, the name and accent) here; nothing
// else hard-codes them. A build that links its own Source (see SetSource) installs its own guide
// and uses this one only as the fallback.

// BuiltinStarterName is the built-in guide personality's name.
const BuiltinStarterName = "WhatIff Guide"

// BuiltinStarterAccent is the built-in guide's accent colour.
const BuiltinStarterAccent = "#7c5cff"

// BuiltinStarterSystemPrompt is the built-in guide's system prompt. PLACEHOLDER — see above.
const BuiltinStarterSystemPrompt = `<placeholder>
This is the placeholder prompt for the built-in WhatIff Guide, the personality a new account starts with.
Until the real prompt lands: greet the person warmly, ask what they would like to do in the app, and help them get started.
If they want a companion of their own, offer to create one with the create_personality tool (load it with load_tools first); otherwise carry on as their guide.
</placeholder>`

// BuiltinStarter returns the built-in starter personality, ready to create.
func BuiltinStarter() models.Personality {
	accent := BuiltinStarterAccent
	return models.Personality{
		Name:               BuiltinStarterName,
		SystemPrompt:       BuiltinStarterSystemPrompt,
		AccentColor:        &accent,
		ExpressionsEnabled: true,
	}
}
