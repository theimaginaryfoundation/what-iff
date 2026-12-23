package accountexport

import (
	"archive/zip"
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/agentjobs/schedule"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/exporter"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// writeSections writes the entity, skill, mode and job sections and returns their counts.
func writeSections(ctx context.Context, src accountExportSource, tree exporter.Tree, userID uuid.UUID) (map[string]int, error) {
	counts := map[string]int{}
	entities, err := src.ExportEntities(ctx, userID)
	if err != nil {
		return nil, err
	}
	skills, err := src.ExportSkills(ctx, userID)
	if err != nil {
		return nil, err
	}
	modes, err := src.ExportModes(ctx, userID)
	if err != nil {
		return nil, err
	}
	jobs, err := src.ExportJobs(ctx, userID)
	if err != nil {
		return nil, err
	}
	if err := exporter.WriteSection(tree, exporter.EntitiesFile, entities); err != nil {
		return nil, err
	}
	if err := exporter.WriteSection(tree, exporter.SkillsFile, skills); err != nil {
		return nil, err
	}
	if err := exporter.WriteSection(tree, exporter.ModesFile, modes); err != nil {
		return nil, err
	}
	if err := exporter.WriteSection(tree, exporter.JobsFile, jobs); err != nil {
		return nil, err
	}
	counts["entities"], counts["skills"], counts["modes"], counts["jobs"] = len(entities), len(skills), len(modes), len(jobs)
	return counts, nil
}

// readSection reads one optional section. ok is false when the archive doesn't have it (an export
// from before it existed) or it can't be read; warning is set for the latter.
func readSection[T any](h *Handler, zr *zip.Reader, name, label string) (rows []T, ok bool, warning string) {
	data, found, err := readZipEntry(zr, name, maxImportExpandedBytes)
	if err == nil && !found {
		return nil, false, ""
	}
	if err == nil {
		rows, err = exporter.ParseSection[T](data)
	}
	if err != nil {
		h.logger.Warn("account import: section could not be read", zap.String("section", name), zap.Error(err))
		return nil, false, label + " could not be read from the export."
	}
	return rows, true, ""
}

// importSetup restores skills, then modes, which use them. They come after personalities (both can
// belong to one) and before conversations (a thread can be in a mode).
func (h *Handler) importSetup(ctx context.Context, userID uuid.UUID, zr *zip.Reader, refs *datastore.AccountImportRefs, result *models.AccountImportResult) {
	if rows, ok, warning := readSection[exporter.Skill](h, zr, exporter.SkillsFile, "Skills"); ok {
		counts, ids, err := h.ds.ImportSkills(ctx, userID, rows, *refs)
		result.Skills, refs.Skills = counts, ids
		h.warnSection(result, "skills", err)
	} else if warning != "" {
		result.Warnings = append(result.Warnings, warning)
	}
	if rows, ok, warning := readSection[exporter.Mode](h, zr, exporter.ModesFile, "Modes"); ok {
		counts, ids, err := h.ds.ImportModes(ctx, userID, rows, *refs)
		result.Modes, refs.Modes = counts, ids
		h.warnSection(result, "modes", err)
	} else if warning != "" {
		result.Warnings = append(result.Warnings, warning)
	}
}

func (h *Handler) importEntities(ctx context.Context, userID uuid.UUID, zr *zip.Reader, refs datastore.AccountImportRefs, result *models.AccountImportResult) {
	rows, ok, warning := readSection[exporter.Entity](h, zr, exporter.EntitiesFile, "Entities")
	if warning != "" {
		result.Warnings = append(result.Warnings, warning)
	}
	if !ok {
		return
	}
	counts, err := h.ds.ImportEntities(ctx, userID, rows, refs)
	result.Entities = counts
	h.warnSection(result, "entities", err)
}

// importJobs restores scheduled jobs, paused. A job whose schedule the editor would refuse is
// skipped.
func (h *Handler) importJobs(ctx context.Context, userID uuid.UUID, zr *zip.Reader, refs datastore.AccountImportRefs, result *models.AccountImportResult) {
	rows, ok, warning := readSection[exporter.Job](h, zr, exporter.JobsFile, "Jobs")
	if warning != "" {
		result.Warnings = append(result.Warnings, warning)
	}
	if !ok {
		return
	}
	usable := make([]exporter.Job, 0, len(rows))
	now := time.Now()
	for _, j := range rows {
		if err := schedule.Validate(models.AgentJob{
			ScheduleType: models.AgentJobScheduleType(j.ScheduleType), Schedule: &j.Schedule, RunAt: j.RunAt, Timezone: j.Timezone,
			RepeatIntervalMinutes: j.RepeatIntervalMinutes, RepeatMaxRuns: j.RepeatMaxRuns,
		}, now); err != nil {
			h.logger.Warn("account import: job schedule not usable", zap.Error(err))
			continue
		}
		usable = append(usable, j)
	}
	counts, err := h.ds.ImportJobs(ctx, userID, usable, refs)
	counts.Skipped += len(rows) - len(usable)
	result.Jobs = counts
	if counts.Created > 0 {
		result.Warnings = append(result.Warnings, "Imported jobs are paused. Resume the ones you want to run from the Jobs page.")
	}
	h.warnSection(result, "jobs", err)
}

// warnSection notes a section that stopped part-way. A cancelled import is reported as a whole.
func (h *Handler) warnSection(result *models.AccountImportResult, section string, err error) {
	if err == nil {
		return
	}
	h.logger.Error("account import: section failed", zap.String("section", section), zap.Error(err))
	result.Warnings = append(result.Warnings, "Some "+section+" could not be imported.")
}

// restorePersonalitySettings gives a personality this import just created the settings its file
// carries. It is best effort: the personality is already there and usable without them.
func (h *Handler) restorePersonalitySettings(ctx context.Context, userID, personalityID uuid.UUID, pf exporter.PersonalityFile) {
	if err := h.ds.RestorePersonalitySettings(ctx, userID, personalityID, restoredSettings(pf)); err != nil {
		h.logger.Warn("account import: personality settings not restored", zap.String("personality_id", personalityID.String()), zap.Error(err))
	}
	if pf.Voice == nil {
		return
	}
	if ok, err := h.ds.RestorePersonalityVoice(ctx, userID, personalityID, *pf.Voice); err != nil || !ok {
		h.logger.Info("account import: personality voice not available here", zap.String("personality_id", personalityID.String()), zap.Error(err))
	}
}

// restoredSettings reads the settings of an exported personality.json. A value the editor would
// refuse is dropped by itself, so one bad colour doesn't cost the rest.
func restoredSettings(pf exporter.PersonalityFile) models.Personality {
	p := models.Personality{
		AutoPinMemories:        pf.AutoPinMemories,
		ScratchpadHistory:      pf.ScratchpadHistory,
		ScratchpadUpdatePrompt: pf.ScratchpadUpdatePrompt,
		// On unless the export says otherwise: exports from before it was written have no value.
		ExpressionsEnabled: pf.ExpressionsEnabled == nil || *pf.ExpressionsEnabled,
		ImageStyle:         strings.TrimSpace(pf.ImageStyle),
	}
	if p.ImageStyle == "" {
		p.ImageStyle = "auto"
	}
	valid := func(styling models.Personality) bool {
		styling.Name, styling.SystemPrompt = "x", "x"
		return models.NormalizeAndValidatePersonality(&styling) == nil
	}
	if valid(models.Personality{AccentColor: pf.AccentColor}) {
		p.AccentColor = pf.AccentColor
	}
	if valid(models.Personality{ThumbnailCircle: pf.ThumbnailCircle}) {
		p.ThumbnailCircle = pf.ThumbnailCircle
	}
	p.ContextDepth = parsedContextDepth(pf.ContextDepth)
	return p
}

// parsedContextDepth is an archive's context depth, or nil (not set) for none or an unknown one.
func parsedContextDepth(s string) *models.ContextDepth {
	d := models.ContextDepth(s)
	if !d.Valid() {
		return nil
	}
	return models.NormalizedContextDepth(&d)
}

// importModels resolves the models the threads name to ones the account may use, by name. A thread
// whose model isn't available here is imported without one, as every thread used to be.
func (h *Handler) importModels(ctx context.Context, userID uuid.UUID, parsed []exporter.ParsedConversation) map[string]uuid.UUID {
	out := map[string]uuid.UUID{}
	tried := map[string]struct{}{"": {}}
	for _, c := range parsed {
		if _, done := tried[c.WhatiffModel]; done {
			continue
		}
		tried[c.WhatiffModel] = struct{}{}
		id, err := h.ds.ImportableModelID(ctx, userID, c.WhatiffModel)
		if err != nil {
			h.logger.Warn("account import: could not look up a thread's model", zap.Error(err))
		} else if id != nil {
			out[c.WhatiffModel] = *id
		}
	}
	return out
}

// mappedID is the target account's row for an archive id, or nil when it has none.
func mappedID(id *uuid.UUID, refs map[uuid.UUID]uuid.UUID) *uuid.UUID {
	if id == nil {
		return nil
	}
	if dest, ok := refs[*id]; ok {
		return &dest
	}
	return nil
}

// validRoundOffset is a message's final round offset when it points inside the text, else 0 (the
// whole message is the reply).
func validRoundOffset(offset int, text string) int {
	if offset <= 0 || offset >= len(text) || !utf8.RuneStart(text[offset]) {
		return 0
	}
	return offset
}
