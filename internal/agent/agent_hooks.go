package agent

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/softwall"
)

// agentTestHooks groups test-only dependency injection for *Agent. Every field
// must be nil in production binaries; tests set only what they need.
type agentTestHooks struct {
	GetMemoriesOverride func(ctx context.Context, userID uuid.UUID, chatID uuid.UUID, personalityID uuid.UUID, userMessage string) ([]string, error)
	LoadHistoryOverride func(ctx context.Context, userID, chatID, excludeMessageID uuid.UUID, pageSize int, minDate *time.Time, logContext string) []*models.ChatMessage

	// ChatTurnStore replaces the datastore behind the per-chat turn gate.
	ChatTurnStore chatTurnStore
	// ImageGenerationPreference replaces the read of the user's image vendor preference.
	ImageGenerationPreference func(ctx context.Context, userID uuid.UUID) (models.ModelProvider, error)
	// PromptStore replaces the datastore behind agent prompts (ADR 0x042); PromptTimeout replaces
	// their wait.
	PromptStore   agentPromptStore
	PromptTimeout time.Duration
	// SteerStore replaces the datastore behind steering (ADR 0x042).
	SteerStore steerStore
	// GenerateExpressionCandidates replaces the image work of a candidate run (the grid render and
	// uploads), so the job and billing around it can be tested without a provider.
	GenerateExpressionCandidates func(ctx context.Context, userID, personalityID uuid.UUID, keys []string, referenceImageID *uuid.UUID) ([]ExpressionCandidate, error)
	// ExpressionStore replaces the datastore behind generate_expressions.
	ExpressionStore expressionToolStore
	// PersonalityStore replaces the datastore behind create_personality / update_personality.
	PersonalityStore personalityToolStore
	// ConnectorStore replaces the datastore behind enable_connectors.
	ConnectorStore connectorToolStore
	// SandboxDoorStore replaces the datastore behind look_outside and the sandbox door's preview;
	// SandboxDoorCall replaces the model that judges what may come in, and SandboxDoorUntested names it
	// when it stands for one the thresholds were not measured on. SandboxDoorSecond gives the second
	// opinion; without it there is none.
	SandboxDoorStore    sandboxDoorStore
	SandboxDoorCall     softwall.Caller
	SandboxDoorSecond   softwall.Caller
	SandboxDoorUntested string
	// ConfigurationStore replaces the datastore behind create_mode / update_mode / create_skill /
	// update_skill.
	ConfigurationStore configurationToolStore
	// GeneratePersonality replaces the personality generator's model call (input is the user
	// message it would send).
	GeneratePersonality func(ctx context.Context, input string) (*GeneratePersonalityResult, error)
	// RetrievalStore replaces the datastore behind pre-turn retrieval (ADR 0x056); RetrievalPlan
	// and RetrievalEmbed replace its planning call and query embedding.
	RetrievalStore turnRetrievalStore
	RetrievalPlan  func(ctx context.Context, userMessage string) (models.RetrievalPlan, error)
	RetrievalEmbed func(ctx context.Context, text string) ([]float32, error)
}

func (h agentTestHooks) anySet() bool {
	return h.GetMemoriesOverride != nil ||
		h.LoadHistoryOverride != nil ||
		h.ChatTurnStore != nil ||
		h.ImageGenerationPreference != nil ||
		h.PromptStore != nil ||
		h.PromptTimeout != 0 ||
		h.SteerStore != nil ||
		h.GenerateExpressionCandidates != nil ||
		h.ExpressionStore != nil ||
		h.PersonalityStore != nil ||
		h.ConnectorStore != nil ||
		h.SandboxDoorStore != nil ||
		h.SandboxDoorCall != nil ||
		h.ConfigurationStore != nil ||
		h.GeneratePersonality != nil ||
		h.RetrievalStore != nil ||
		h.RetrievalPlan != nil ||
		h.RetrievalEmbed != nil
}

// assertNoTestHooksInProduction panics if any test hook is set outside of `go test`.
// Call from constructors and before any code path that could observe hooks (e.g. prepareChatContext).
func assertNoTestHooksInProduction(a *Agent) {
	if testing.Testing() {
		return
	}
	if a != nil && a.testHooks.anySet() {
		panic("agent: test hooks must only be set when running tests")
	}
}
