package mcprig

import "github.com/theimaginaryfoundation/what-iff/internal/agent/provider/modeltest"

// The model behind the scenarios is modeltest's, under the names the scenarios use.
type (
	vendor      = modeltest.Vendor
	round       = modeltest.Round
	offeredTool = modeltest.OfferedTool
	shownResult = modeltest.ShownResult
	answer      = modeltest.Answer
	modelCall   = modeltest.Call
	step        = modeltest.Step
	fakeModel   = modeltest.Model
)

var (
	openAI  = modeltest.OpenAI
	claude  = modeltest.Claude
	gemini  = modeltest.Gemini
	mistral = modeltest.Mistral
	vendors = modeltest.Vendors

	newFakeModel = modeltest.NewModel
	says         = modeltest.Says
	calls        = modeltest.Uses
	callsEach    = modeltest.UsesEach
	newCall      = modeltest.NewCall
)

// object reads v as a JSON object, nil when it is not one.
func object(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}
