package memoryutil

import (
	"slices"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// CollapsedExtractedMemory is one unique extracted memory after batch dedupe.
type CollapsedExtractedMemory struct {
	Content             string
	Scope               string
	Confidence          models.MemoryConfidence
	BatchDuplicateCount int
	// Speaker is the display name the memory came from (relay-thread extraction only): kept when
	// every collapsed duplicate names the same speaker, empty otherwise.
	Speaker string
	// Provenance is what the row is created with; empty is user. Extraction leaves it empty and
	// the agent sets it, and Platform (the relay service), for the whole checkpoint when the chat
	// is a relay thread.
	Provenance models.MemoryProvenance
	Platform   string
	// About names the subjects whose entity pages the fact goes on: every collapsed duplicate's,
	// in order.
	About []string
}

// Origin is the provenance, speaker and platform a new row from this extraction is created with.
func (c CollapsedExtractedMemory) Origin() models.MemoryOrigin {
	return models.MemoryOrigin{Provenance: c.Provenance.OrDefault(), Speaker: c.Speaker, Platform: c.Platform}
}

var memoryConfidenceRank = map[models.MemoryConfidence]int{
	models.MemoryConfidenceLow:    0,
	models.MemoryConfidenceMedium: 1,
	models.MemoryConfidenceHigh:   2,
}

func isConfidenceLower(a, b models.MemoryConfidence) bool {
	return memoryConfidenceRank[a] < memoryConfidenceRank[b]
}

func collapseKey(content, scope string) string {
	return NormalizeContentForDedupe(content) + "\x00" + scope
}

// CollapseExtractedMemories folds duplicate rows from one extraction pass.
// Duplicates are matched on normalized content + scope; confidence keeps the lowest rank.
func CollapseExtractedMemories(mems []models.ExtractedMemory) []CollapsedExtractedMemory {
	normalized := NormalizeExtractedMemories(mems, 0)
	if len(normalized) == 0 {
		return nil
	}

	order := make([]string, 0, len(normalized))
	byKey := make(map[string]CollapsedExtractedMemory, len(normalized))

	for _, item := range normalized {
		key := collapseKey(item.Content, item.Scope)
		existing, ok := byKey[key]
		if !ok {
			byKey[key] = CollapsedExtractedMemory{
				Content:             item.Content,
				Scope:               item.Scope,
				Confidence:          item.Confidence,
				BatchDuplicateCount: 1,
				Speaker:             item.Speaker,
				About:               slices.Clone(item.About),
			}
			order = append(order, key)
			continue
		}
		existing.BatchDuplicateCount++
		existing.About = append(existing.About, item.About...)
		if !strings.EqualFold(existing.Speaker, item.Speaker) {
			existing.Speaker = "" // duplicates from different speakers: no one speaker stands for it
		}
		if isConfidenceLower(item.Confidence, existing.Confidence) {
			existing.Confidence = item.Confidence
		}
		byKey[key] = existing
	}

	out := make([]CollapsedExtractedMemory, 0, len(order))
	for _, key := range order {
		out = append(out, byKey[key])
	}
	return out
}
