package agent

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/memorysave"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// Checkpoint memories on entity pages (ADR 0x058 Tier 2). Extraction names the subjects of each
// fact; once the merge step has stored a fact as a new memory, it is filed under those subjects'
// pages through the unified save (ADR 0x059), so the same guards apply as to create_memory. A fact
// folded into a memory that was already stored is not filed: that memory's own save had its chance,
// and a reworded copy of a line already on the page would not be recognised as the same line.

// storedFact is one memory a checkpoint stored as a new row.
type storedFact struct {
	content string
	scope   string
	about   []string
	// merged is how many new facts naming subjects were merged into content (0 for an unmerged one).
	merged int
	origin models.MemoryOrigin
	// memoryID is uuid.Nil for a link-group member, whose row id the datastore does not return.
	memoryID uuid.UUID
}

// fileFactsUnderPages files each stored fact under its subjects' entity pages and returns one log
// entry per page. It cannot fail a memory: they are all stored by now, and a page that could not be
// written comes back as a skipped entry. Subjects naming the user or the assistant are left out of
// the log, since nothing about them is worth a line at every checkpoint.
func (a *Agent) fileFactsUnderPages(ctx context.Context, userID, chatID, personalityID uuid.UUID, sandboxed bool, facts []storedFact) []models.ExtractionLogEntry {
	if a.ds == nil || len(facts) == 0 {
		return nil
	}
	svc := memorysave.New(a.ds, nil, a.logger)
	names := a.saveNames(ctx, userID, personalityID)
	var entries []models.ExtractionLogEntry
	for _, fact := range facts {
		outcomes, _, err := svc.FileUnderEntities(ctx, memorysave.Request{
			UserID:        userID,
			ChatID:        chatID,
			PersonalityID: personalityID,
			Sandboxed:     sandboxed,
			Content:       fact.content,
			Scope:         fact.scope,
			About:         fact.about,
			Facts:         fact.merged,
			Origin:        fact.origin,
			Source:        memorysave.SourceExtraction,
			UserName:      names.User,
			AssistantName: names.Assistant,
		})
		if err != nil {
			a.logger.Warn("could not file a checkpoint memory under entity pages", zap.String("chat_id", chatID.String()), zap.Error(err))
			continue
		}
		for _, o := range outcomes {
			if o.Reason == memorysave.ReasonSelf {
				continue
			}
			entry := models.ExtractionLogEntry{Kind: models.ExtractionEntryPage, Page: o.Name, PageAction: string(o.Action), Summary: fact.content}
			if o.Reason != "" {
				entry.Summary = o.Reason
			}
			if fact.memoryID != uuid.Nil {
				entry.MemoryIDs = []uuid.UUID{fact.memoryID}
			}
			entries = append(entries, entry)
		}
	}
	return entries
}

// recordOneShotPages puts the page entries of a one-shot extraction on the checkpoint's audit
// record. The one-shot path keeps no log of its own, so without a page entry there is none; when
// the extraction loop fell back to it, the entries join the log saying so. Best-effort, like
// saveExtractionLog.
func (a *Agent) recordOneShotPages(ctx context.Context, userID uuid.UUID, compactionEventID *uuid.UUID, pages []models.ExtractionLogEntry) {
	if len(pages) == 0 || compactionEventID == nil || a.ds == nil {
		return
	}
	ev, err := a.ds.GetCompactionEvent(ctx, userID, *compactionEventID)
	if err != nil {
		a.logger.Warn("failed to read the compaction event for its page entries", zap.String("compaction_event_id", compactionEventID.String()), zap.Error(err))
		return
	}
	log := ev.ExtractionLog
	if log == nil {
		now := time.Now().UTC()
		log = &models.ExtractionLog{Mode: models.ExtractionModeSingle, Status: models.ExtractionStatusDone, StartedAt: now, FinishedAt: &now}
	}
	log.Entries = append(log.Entries, pages...)
	a.saveExtractionLog(ctx, userID, compactionEventID, log)
}
