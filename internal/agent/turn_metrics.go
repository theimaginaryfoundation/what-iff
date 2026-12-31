package agent

import (
	"context"
	"encoding/json"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
	"go.opentelemetry.io/otel/attribute"
)

func (a *Agent) recordToolCalls(ctx context.Context, toolCalls []*models.ToolCall) {
	a.metrics().Record(ctx, telemetry.ToolCallsPerTurn, float64(len(toolCalls)), a.callPathAttr(ctx))
}

// metrics returns the agent's metrics recorder. It may be nil (no telemetry, or a Telemetry
// without Metrics); every *telemetry.Metrics method is a no-op on a nil receiver, so callers
// don't check.
func (a *Agent) metrics() *telemetry.Metrics {
	if a.telemetry == nil {
		return nil
	}
	return a.telemetry.Metrics
}

func (a *Agent) callPathAttr(ctx context.Context) attribute.KeyValue {
	return telemetry.AttrCallPath.String(string(telemetry.CallPathFromContext(ctx)))
}

// Chat turn stages for telemetry.ChatTurnStageDuration: a fixed set, in turn order. Stages
// can nest: prepare_context includes memory_enrichment, and post_process includes chat_name
// and the checkpoint_* stages.
const (
	turnStageRehydrationWait      = "rehydration_wait"
	turnStagePrepareContext       = "prepare_context"
	turnStageMemoryEnrichment     = "memory_enrichment"
	turnStageMood                 = "mood"
	turnStageBuildContext         = "build_context"
	turnStageInference            = "inference"
	turnStageExpression           = "expression"
	turnStagePostProcess          = "post_process"
	turnStageChatName             = "chat_name"
	turnStageCheckpointScratchpad = "checkpoint_scratchpad"
	turnStageCheckpointMemory     = "checkpoint_memory"
	turnStageCheckpointSummary    = "checkpoint_summary"
	turnStageCheckpointPersist    = "checkpoint_persist"
)

func (a *Agent) recordTurnStage(ctx context.Context, stage string, d time.Duration) {
	a.metrics().RecordDuration(ctx, telemetry.ChatTurnStageDuration, d, telemetry.AttrStage.String(stage), a.callPathAttr(ctx))
}

func (a *Agent) recordModelContextSegmentEstimates(ctx context.Context, modelContext *provider.ModelContext) {
	if a.metrics() == nil || modelContext == nil {
		return
	}
	counter := a.tokenCounter
	if counter == nil {
		counter = provider.NewTokenCounter()
	}
	estimates := modelContext.EstimatedTokensBySegment(counter)
	if len(estimates) == 0 {
		return
	}
	callPath := a.callPathAttr(ctx)
	for segment, n := range estimates {
		if n > 0 {
			a.metrics().Record(ctx, telemetry.GenAIContextTokens, float64(n), telemetry.AttrSegment.String(string(segment)), callPath)
		}
	}
}

// recordToolDefinitionEstimate records the cl100k estimate for schemas passed out-of-band
// from ModelContext. Vendor usage remains authoritative; the X-ray's remainder absorbs
// provider framing, image input, and any tokenization differences.
func (a *Agent) recordToolDefinitionEstimate(modelContext *provider.ModelContext, definitions any) {
	if modelContext == nil || definitions == nil {
		return
	}
	encoded, err := json.Marshal(definitions)
	encodedText := string(encoded)
	if err != nil || len(encoded) == 0 || encodedText == "null" || encodedText == "[]" {
		return
	}
	counter := a.tokenCounter
	if counter == nil {
		counter = provider.NewTokenCounter()
	}
	if tokens, err := counter.CountTokens(encodedText); err == nil {
		modelContext.SetAdditionalTokenEstimate(provider.SegmentKindToolDefinitions, tokens)
	}
}
