package datastore

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/agententity"
	"github.com/theimaginaryfoundation/what-iff/ent/agentjob"
	entmodel "github.com/theimaginaryfoundation/what-iff/ent/model"
	"github.com/theimaginaryfoundation/what-iff/ent/mood"
	"github.com/theimaginaryfoundation/what-iff/ent/personality"
	"github.com/theimaginaryfoundation/what-iff/ent/predicate"
	"github.com/theimaginaryfoundation/what-iff/ent/providerconnection"
	entritual "github.com/theimaginaryfoundation/what-iff/ent/ritual"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/agentjobs/params"
	"github.com/theimaginaryfoundation/what-iff/internal/exporter"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/skills"
	"go.uber.org/zap"
)

// This file reads and restores the account export's entity, skill, mode and job sections, and
// creates its personalities.
//
// Every restore is additive and safe to repeat. A row gets an id derived from the account and its
// source id, so the same archive finds it again; a row the account already has is skipped, never
// changed. References to other rows are only ever resolved through AccountImportRefs, which holds
// ids this account owns: an id in the archive is never used as a link by itself.

// AccountImportRefs maps the archive's ids to the rows of the target account they stand for. An id
// that is missing was not imported, or never belonged to the archive.
type AccountImportRefs struct {
	Personalities map[uuid.UUID]uuid.UUID
	Conversations map[uuid.UUID]uuid.UUID
	Skills        map[uuid.UUID]uuid.UUID
	Modes         map[uuid.UUID]uuid.UUID
	// Models maps model names to the chat models the account may use.
	Models map[string]uuid.UUID
}

// importedRowID is the id a row from an archive has in userID's account, and whether the account
// already has it. A row the account itself exported keeps its id, so importing back into the origin
// finds it.
func (d *Datastore) importedRowID(ctx context.Context, entity accountBackupEntity, sourceID, userID uuid.UUID) (id uuid.UUID, exists bool, err error) {
	native, err := d.entityBelongsToUser(ctx, entity, sourceID, userID)
	if err != nil || native {
		return sourceID, native, err
	}
	id = uuid.NewSHA1(userID, sourceID[:])
	exists, err = d.entityBelongsToUser(ctx, entity, id, userID)
	return id, exists, err
}

// mappedIDs translates archive ids, dropping those with no row in the account and repeats.
func mappedIDs(ids []uuid.UUID, refs map[uuid.UUID]uuid.UUID) []uuid.UUID {
	seen := make(map[uuid.UUID]struct{}, len(ids))
	var out []uuid.UUID
	for _, id := range ids {
		dest, ok := refs[id]
		if !ok {
			continue
		}
		if _, dup := seen[dest]; dup {
			continue
		}
		seen[dest] = struct{}{}
		out = append(out, dest)
	}
	return out
}

// importedTime is an archive timestamp, or now when it is missing or can't be served back.
func importedTime(t time.Time) time.Time {
	if t.IsZero() || !importedTimeInRange(t) {
		return time.Now().UTC()
	}
	return t.UTC()
}

// importRows restores rows one at a time. create reports whether the row was created; a row that
// fails is logged and counted as skipped, so one bad row doesn't cost the rest. Only the import
// being cancelled stops it.
func importRows[T any](ctx context.Context, d *Datastore, section string, rows []T, create func(T) (bool, error)) (models.SectionImportCounts, error) {
	var counts models.SectionImportCounts
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return counts, err
		}
		created, err := create(row)
		if err != nil {
			d.logger.Warn("account import: row not restored", zap.String("section", section), zap.Error(err))
		}
		if created && err == nil {
			counts.Created++
		} else {
			counts.Skipped++
		}
	}
	return counts, ctx.Err()
}

// ExportEntities returns the user's entity pages, archived ones included.
func (d *Datastore) ExportEntities(ctx context.Context, userID uuid.UUID) ([]exporter.Entity, error) {
	rows, err := d.dbClient.AgentEntity.Query().
		Where(agententity.HasOwnerWith(user.ID(userID))).
		Order(ent.Asc(agententity.FieldCreatedAt), ent.Asc(agententity.FieldID)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]exporter.Entity, len(rows))
	for i, e := range rows {
		out[i] = exporter.Entity{
			ID: e.ID, Title: e.Title, Body: e.Body, PersonalityID: e.PinnedPersonalityID,
			ArchivedAt: e.ArchivedAt, CreatedAt: e.CreatedAt.UTC(), UpdatedAt: e.UpdatedAt.UTC(),
		}
	}
	return out, nil
}

// ImportEntities restores entity pages. A live page is skipped when the account has a live page of
// that name in the same scope (all personalities, or the one it is pinned to). A page pinned to a
// personality that wasn't imported is skipped rather than shown to every personality.
func (d *Datastore) ImportEntities(ctx context.Context, userID uuid.UUID, rows []exporter.Entity, refs AccountImportRefs) (models.SectionImportCounts, error) {
	return importRows(ctx, d, exporter.EntitiesFile, rows, func(e exporter.Entity) (bool, error) {
		key, err := models.NormalizeEntityKey(e.Title)
		if err != nil {
			return false, err
		}
		if err := models.CheckEntityBody(e.Body); err != nil {
			return false, err
		}
		id, exists, err := d.importedRowID(ctx, accountBackupEntityAgentEntity, e.ID, userID)
		if err != nil || exists {
			return false, err
		}
		create := d.dbClient.AgentEntity.Create().
			SetID(id).
			SetOwnerID(userID).
			SetKey(key).
			SetTitle(models.EntityTitle(e.Title)).
			SetBody(e.Body).
			SetCreatedAt(importedTime(e.CreatedAt)).
			SetUpdatedAt(importedTime(e.UpdatedAt))
		scope := agententity.PinnedPersonalityIDIsNil()
		if e.PersonalityID != nil {
			pin, ok := refs.Personalities[*e.PersonalityID]
			if !ok {
				return false, nil
			}
			create.SetPinnedPersonalityID(pin)
			scope = agententity.PinnedPersonalityIDEQ(pin)
		}
		if e.ArchivedAt != nil {
			create.SetArchivedAt(importedTime(*e.ArchivedAt))
		} else {
			taken, err := d.dbClient.AgentEntity.Query().
				Where(liveAgentEntities(userID), agententity.KeyEQ(key), scope).
				Exist(ctx)
			if err != nil || taken {
				return false, err
			}
		}
		return createdUnlessTaken(create.Exec(ctx))
	})
}

// createdUnlessTaken reads the result of an insert: a constraint error means another writer added
// the row in the meantime.
func createdUnlessTaken(err error) (bool, error) {
	if ent.IsConstraintError(err) {
		return false, nil
	}
	return err == nil, err
}

// ExportSkills returns the user's skills.
func (d *Datastore) ExportSkills(ctx context.Context, userID uuid.UUID) ([]exporter.Skill, error) {
	rows, err := d.dbClient.Ritual.Query().
		Where(entritual.HasOwnerWith(user.ID(userID))).
		WithPersonality(func(q *ent.PersonalityQuery) { q.Select(personality.FieldID) }).
		Order(ent.Asc(entritual.FieldCreatedAt), ent.Asc(entritual.FieldID)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]exporter.Skill, len(rows))
	for i, r := range rows {
		out[i] = exporter.Skill{
			ID: r.ID, Name: r.Name, Slug: r.Slug, Description: r.Description, Content: r.Content,
			Hotkeys: r.Hotkeys, License: r.License, Compatibility: r.Compatibility,
			Metadata: r.Metadata, AllowedTools: r.AllowedTools,
			DisableModelInvocation: r.DisableModelInvocation, UserInvocable: r.UserInvocable,
			CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(),
		}
		if p := r.Edges.Personality; p != nil {
			out[i].PersonalityID = &p.ID
		}
	}
	return out, nil
}

// ImportSkills restores skills and returns the account's skill for each archive id, whether it was
// created or already there. A slug is unique in an account, so a skill whose slug is taken is the
// one the account has, unless that one belongs to another personality: then the archive's is skipped
// and links to nothing. So is a skill scoped to a personality that wasn't imported, rather than
// offered to every personality or taken for an unrelated one with its slug. The same goes for a
// skill that an earlier import restored.
func (d *Datastore) ImportSkills(ctx context.Context, userID uuid.UUID, rows []exporter.Skill, refs AccountImportRefs) (models.SectionImportCounts, map[uuid.UUID]uuid.UUID, error) {
	ids := make(map[uuid.UUID]uuid.UUID, len(rows))
	counts, err := importRows(ctx, d, exporter.SkillsFile, rows, func(s exporter.Skill) (bool, error) {
		id, exists, err := d.importedRowID(ctx, accountBackupEntityRitual, s.ID, userID)
		if err != nil {
			return false, err
		}
		var scope *uuid.UUID
		if s.PersonalityID != nil {
			dest, ok := refs.Personalities[*s.PersonalityID]
			if !ok {
				return false, nil
			}
			scope = &dest
		}
		// linkIfOffered links to a skill the account has, if that one is offered to everyone or to
		// the personality the archive's belongs to.
		linkIfOffered := func(skill *ent.Ritual) {
			if p := skill.Edges.Personality; p == nil || (scope != nil && p.ID == *scope) {
				ids[s.ID] = skill.ID
			}
		}
		owned := d.dbClient.Ritual.Query().
			Where(entritual.HasOwnerWith(user.ID(userID))).
			WithPersonality(func(q *ent.PersonalityQuery) { q.Select(personality.FieldID) })
		if exists {
			have, err := owned.Where(entritual.ID(id)).Only(ctx)
			if err != nil {
				return false, err
			}
			linkIfOffered(have)
			return false, nil
		}
		r := models.Ritual{
			Name: s.Name, Slug: s.Slug, Description: s.Description, Content: s.Content, Hotkeys: s.Hotkeys,
			License: &s.License, Compatibility: &s.Compatibility, Metadata: &s.Metadata, AllowedTools: &s.AllowedTools,
		}
		if err := skills.Normalize(&r, true); err != nil {
			return false, err
		}
		existing, err := owned.Where(entritual.Slug(r.Slug)).First(ctx)
		if err == nil {
			linkIfOffered(existing)
			return false, nil
		}
		if !ent.IsNotFound(err) {
			return false, err
		}
		create := d.dbClient.Ritual.Create().
			SetID(id).
			SetOwnerID(userID).
			SetName(r.Name).
			SetSlug(r.Slug).
			SetDescription(r.Description).
			SetContent(r.Content).
			SetHotkeys(r.Hotkeys).
			SetLicense(r.LicenseText()).
			SetCompatibility(r.CompatibilityText()).
			SetMetadata(r.MetadataMap()).
			SetAllowedTools(r.AllowedToolList()).
			SetDisableModelInvocation(s.DisableModelInvocation).
			SetUserInvocable(s.UserInvocable).
			SetNillablePersonalityID(scope).
			SetCreatedAt(importedTime(s.CreatedAt)).
			SetUpdatedAt(importedTime(s.UpdatedAt))
		created, err := createdUnlessTaken(create.Exec(ctx))
		if created {
			ids[s.ID] = id
		}
		return created, err
	})
	return counts, ids, err
}

// ExportModes returns the user's modes. Their images are in the files export.
func (d *Datastore) ExportModes(ctx context.Context, userID uuid.UUID) ([]exporter.Mode, error) {
	rows, err := d.dbClient.Mood.Query().
		Where(mood.HasOwnerWith(user.ID(userID))).
		WithPersonalities(func(q *ent.PersonalityQuery) {
			q.Select(personality.FieldID).Order(ent.Asc(personality.FieldID))
		}).
		WithRituals(func(q *ent.RitualQuery) { q.Select(entritual.FieldID).Order(ent.Asc(entritual.FieldID)) }).
		Order(ent.Asc(mood.FieldCreatedAt), ent.Asc(mood.FieldID)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	recommended, err := d.recommendedModelNames(ctx, userID, rows)
	if err != nil {
		return nil, err
	}
	out := make([]exporter.Mode, len(rows))
	for i, m := range rows {
		effort, loop := turnSettingsFromEnt(m.ReasoningEffort, m.AgentLoop).Strings()
		out[i] = exporter.Mode{
			ID: m.ID, Name: m.Name, Description: m.Description, PromptSnippet: m.PromptSnippet,
			RecommendedModel: recommended[m.RecommendedModel], ReasoningEffort: effort, AgentLoop: loop,
			CreatedAt: m.CreatedAt.UTC(), UpdatedAt: m.UpdatedAt.UTC(),
		}
		for _, p := range m.Edges.Personalities {
			out[i].PersonalityIDs = append(out[i].PersonalityIDs, p.ID)
		}
		for _, r := range m.Edges.Rituals {
			out[i].SkillIDs = append(out[i].SkillIDs, r.ID)
		}
	}
	return out, nil
}

// recommendedModelNames maps what the modes store as their recommended model to a model name. Modes
// store an id; older ones hold a name or display name. An id of no model the user can see has no
// name, and is left out.
func (d *Datastore) recommendedModelNames(ctx context.Context, userID uuid.UUID, modes []*ent.Mood) (map[string]string, error) {
	names := make(map[string]string)
	for _, m := range modes {
		if ref := strings.TrimSpace(m.RecommendedModel); ref != "" {
			names[m.RecommendedModel] = ref
		}
	}
	if len(names) == 0 {
		return names, nil
	}
	visible, err := d.dbClient.Model.Query().
		Where(entmodel.KindEQ(entmodel.KindChat), entmodel.Or(entmodel.ConnectionIDIsNil(), entmodel.HasConnectionWith(providerconnection.UserID(userID)))).
		Select(entmodel.FieldID, entmodel.FieldName, entmodel.FieldDisplayName).
		All(ctx)
	if err != nil {
		return nil, err
	}
	for stored, ref := range names {
		byDisplayName := ""
		found := false
		for _, m := range visible {
			if m.ID.String() == strings.ToLower(ref) || strings.EqualFold(m.Name, ref) {
				names[stored], found = m.Name, true
				break
			}
			if strings.EqualFold(m.DisplayName, ref) {
				byDisplayName = m.Name
			}
		}
		if found {
			continue
		}
		if byDisplayName != "" {
			names[stored] = byDisplayName
		} else if _, err := uuid.Parse(ref); err == nil {
			delete(names, stored)
		}
	}
	return names, nil
}

// modeKey is what two modes must share to be the same one. Names and prompts repeat between
// personalities, so the links count too (hasModeLinks).
type modeKey struct{ name, snippet string }

func newModeKey(name, snippet string) modeKey {
	return modeKey{strings.ToLower(strings.TrimSpace(name)), strings.TrimSpace(snippet)}
}

// hasModeLinks reports whether m is attached to all of these personalities and skills. m must have
// both edges loaded.
func hasModeLinks(m *ent.Mood, personalities, rituals []uuid.UUID) bool {
	for _, id := range personalities {
		if !slices.ContainsFunc(m.Edges.Personalities, func(p *ent.Personality) bool { return p.ID == id }) {
			return false
		}
	}
	for _, id := range rituals {
		if !slices.ContainsFunc(m.Edges.Rituals, func(r *ent.Ritual) bool { return r.ID == id }) {
			return false
		}
	}
	return true
}

// addImportedModeLinks attaches a mode an earlier import created to the personalities and skills
// it lacks. An import that left a mode's personality behind creates the mode without it; this
// attaches it once a later import brings the personality, so its threads keep the mode active.
// It only adds links, so none the person removed since come back unless they are imported again.
func (d *Datastore) addImportedModeLinks(ctx context.Context, moodID uuid.UUID, personalities, rituals []uuid.UUID) error {
	if len(personalities) == 0 && len(rituals) == 0 {
		return nil
	}
	m, err := d.dbClient.Mood.Query().
		Where(mood.ID(moodID)).
		WithPersonalities(func(q *ent.PersonalityQuery) { q.Select(personality.FieldID) }).
		WithRituals(func(q *ent.RitualQuery) { q.Select(entritual.FieldID) }).
		Only(ctx)
	if err != nil {
		return err
	}
	missingPersonalities := slices.DeleteFunc(slices.Clone(personalities), func(id uuid.UUID) bool {
		return slices.ContainsFunc(m.Edges.Personalities, func(p *ent.Personality) bool { return p.ID == id })
	})
	missingRituals := slices.DeleteFunc(slices.Clone(rituals), func(id uuid.UUID) bool {
		return slices.ContainsFunc(m.Edges.Rituals, func(r *ent.Ritual) bool { return r.ID == id })
	})
	if len(missingPersonalities) == 0 && len(missingRituals) == 0 {
		return nil
	}
	return d.dbClient.Mood.UpdateOneID(moodID).AddPersonalityIDs(missingPersonalities...).AddRitualIDs(missingRituals...).Exec(ctx)
}

// ImportModes restores modes, attached to the personalities and skills that were imported, and
// returns the account's mode for each archive id. A mode with the name and prompt of one the
// account had before the import is that one, if that one also has every link it would get. If not,
// it is created beside it: the account's own is never changed, and using it would lose the links.
// One an earlier import created gains the links it lacks (addImportedModeLinks).
func (d *Datastore) ImportModes(ctx context.Context, userID uuid.UUID, rows []exporter.Mode, refs AccountImportRefs) (models.SectionImportCounts, map[uuid.UUID]uuid.UUID, error) {
	existing, err := d.dbClient.Mood.Query().
		Where(mood.HasOwnerWith(user.ID(userID))).
		Select(mood.FieldID, mood.FieldName, mood.FieldPromptSnippet).
		WithPersonalities(func(q *ent.PersonalityQuery) { q.Select(personality.FieldID) }).
		WithRituals(func(q *ent.RitualQuery) { q.Select(entritual.FieldID) }).
		Order(ent.Asc(mood.FieldCreatedAt), ent.Asc(mood.FieldID)).
		All(ctx)
	if err != nil {
		return models.SectionImportCounts{}, nil, err
	}
	had := make(map[modeKey][]*ent.Mood, len(existing))
	for _, m := range existing {
		key := newModeKey(m.Name, m.PromptSnippet)
		had[key] = append(had[key], m)
	}
	ids := make(map[uuid.UUID]uuid.UUID, len(rows))
	counts, err := importRows(ctx, d, exporter.ModesFile, rows, func(m exporter.Mode) (bool, error) {
		id, exists, err := d.importedRowID(ctx, accountBackupEntityMood, m.ID, userID)
		if err != nil {
			return false, err
		}
		personalities, rituals := mappedIDs(m.PersonalityIDs, refs.Personalities), mappedIDs(m.SkillIDs, refs.Skills)
		if exists {
			ids[m.ID] = id
			if id == m.ID { // the account's own mode, never changed
				return false, nil
			}
			return false, d.addImportedModeLinks(ctx, id, personalities, rituals)
		}
		for _, same := range had[newModeKey(m.Name, m.PromptSnippet)] {
			if hasModeLinks(same, personalities, rituals) {
				ids[m.ID] = same.ID
				return false, nil
			}
		}
		name := strings.TrimSpace(m.Name)
		if name == "" {
			return false, errors.New("mode has no name")
		}
		model, err := d.ImportableModelID(ctx, userID, m.RecommendedModel)
		if err != nil {
			return false, err
		}
		recommended := "" // the thread's own model
		if model != nil {
			recommended = model.String()
		}
		settings := models.TurnSettingValuesFromStrings(m.ReasoningEffort, m.AgentLoop)
		created, err := createdUnlessTaken(d.dbClient.Mood.Create().
			SetID(id).
			SetOwnerID(userID).
			SetName(name).
			SetDescription(m.Description).
			SetPromptSnippet(m.PromptSnippet).
			SetRecommendedModel(recommended).
			SetNillableReasoningEffort(entEffort[mood.ReasoningEffort](settings.ReasoningEffort)).
			SetNillableAgentLoop(entLoop[mood.AgentLoop](settings.AgentLoop)).
			AddPersonalityIDs(personalities...).
			AddRitualIDs(rituals...).
			SetCreatedAt(importedTime(m.CreatedAt)).
			SetUpdatedAt(importedTime(m.UpdatedAt)).
			Exec(ctx))
		if created {
			ids[m.ID] = id
		}
		return created, err
	})
	return counts, ids, err
}

// ExportJobs returns the definitions of the user's scheduled jobs.
func (d *Datastore) ExportJobs(ctx context.Context, userID uuid.UUID) ([]exporter.Job, error) {
	rows, err := d.dbClient.AgentJob.Query().
		Where(agentjob.HasOwnerWith(user.ID(userID))).
		WithChat().
		WithRituals(func(q *ent.RitualQuery) { q.Select(entritual.FieldID).Order(ent.Asc(entritual.FieldID)) }).
		Order(ent.Asc(agentjob.FieldCreatedAt), ent.Asc(agentjob.FieldID)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	var modelIDs []uuid.UUID
	for _, j := range rows {
		if j.ModelID != nil {
			modelIDs = append(modelIDs, *j.ModelID)
		}
	}
	names, err := d.modelNames(ctx, modelIDs)
	if err != nil {
		return nil, err
	}
	out := make([]exporter.Job, len(rows))
	for i, j := range rows {
		effort, loop := turnSettingsFromEnt(j.ReasoningEffort, j.AgentLoop).Strings()
		out[i] = exporter.Job{
			ID: j.ID, Title: ptrString(j.Title), Prompt: j.Prompt,
			ScheduleInput: j.ScheduleInput, ScheduleType: string(j.ScheduleType), Schedule: ptrString(j.Schedule),
			RunAt: j.RunAt, Timezone: j.Timezone, FollowUserTimezone: j.FollowUserTimezone,
			RepeatIntervalMinutes: j.RepeatIntervalMinutes, RepeatMaxRuns: j.RepeatMaxRuns, RepeatRunCount: j.RepeatRunCount,
			Status: string(j.Status), ReasoningEffort: effort, AgentLoop: loop,
			Parameters: j.Parameters, ParameterValues: j.ParameterValues, PersonalityID: j.PersonalityID,
			CreatedAt: j.CreatedAt.UTC(), UpdatedAt: j.UpdatedAt.UTC(),
		}
		if j.ModelID != nil {
			out[i].Model = names[*j.ModelID]
		}
		if j.Edges.Chat != nil {
			out[i].ConversationID = &j.Edges.Chat.ID
		}
		for _, r := range j.Edges.Rituals {
			out[i].SkillIDs = append(out[i].SkillIDs, r.ID)
		}
	}
	return out, nil
}

// ImportJobs restores scheduled jobs. A job that could still run comes in paused, whatever its
// status was, so an import never starts anything by itself: the person resumes the ones they want.
// The caller has checked the schedules. A job whose personality wasn't imported is skipped, since
// it would run as another one; one whose thread wasn't imported loses only the link.
func (d *Datastore) ImportJobs(ctx context.Context, userID uuid.UUID, rows []exporter.Job, refs AccountImportRefs) (models.SectionImportCounts, error) {
	return importRows(ctx, d, exporter.JobsFile, rows, func(j exporter.Job) (bool, error) {
		id, exists, err := d.importedRowID(ctx, accountBackupEntityAgentJob, j.ID, userID)
		if err != nil || exists {
			return false, err
		}
		defs, values, err := params.Prepare(j.Prompt, j.Parameters, j.ParameterValues)
		if err != nil {
			return false, err
		}
		status := agentjob.StatusPaused
		if s := agentjob.Status(j.Status); s == agentjob.StatusComplete || s == agentjob.StatusFailed {
			status = s
		}
		settings := models.TurnSettingValuesFromStrings(j.ReasoningEffort, j.AgentLoop)
		create := d.dbClient.AgentJob.Create().
			SetID(id).
			SetOwnerID(userID).
			SetPrompt(j.Prompt).
			SetParameters(defs).
			SetParameterValues(values).
			SetScheduleInput(j.ScheduleInput).
			SetScheduleType(agentjob.ScheduleType(j.ScheduleType)).
			SetNillableRunAt(j.RunAt).
			SetTimezone(j.Timezone).
			SetFollowUserTimezone(j.FollowUserTimezone).
			SetStatus(status).
			SetNillableRepeatIntervalMinutes(j.RepeatIntervalMinutes).
			SetNillableRepeatMaxRuns(j.RepeatMaxRuns).
			SetRepeatRunCount(max(j.RepeatRunCount, 0)).
			SetNillableReasoningEffort(entEffort[agentjob.ReasoningEffort](settings.ReasoningEffort)).
			SetNillableAgentLoop(entLoop[agentjob.AgentLoop](settings.AgentLoop)).
			AddRitualIDs(mappedIDs(j.SkillIDs, refs.Skills)...).
			SetCreatedAt(importedTime(j.CreatedAt)).
			SetUpdatedAt(importedTime(j.UpdatedAt))
		if title := strings.TrimSpace(j.Title); title != "" {
			create.SetTitle(title)
		}
		if j.Schedule != "" {
			create.SetSchedule(j.Schedule)
		}
		if j.PersonalityID != nil {
			dest, ok := refs.Personalities[*j.PersonalityID]
			if !ok {
				return false, nil
			}
			create.SetPersonalityID(dest)
		}
		if j.ConversationID != nil {
			if dest, ok := refs.Conversations[*j.ConversationID]; ok {
				create.SetChatID(dest)
			}
		}
		modelID, err := d.ImportableModelID(ctx, userID, j.Model)
		if err != nil {
			return false, err
		}
		create.SetNillableModelID(modelID)
		return createdUnlessTaken(create.Exec(ctx))
	})
}

// modelNames returns the names of models by id, deleted ones included.
func (d *Datastore) modelNames(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	out := make(map[uuid.UUID]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := d.dbClient.Model.Query().Where(entmodel.IDIn(ids...)).Select(entmodel.FieldID, entmodel.FieldName).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, m := range rows {
		out[m.ID] = m.Name
	}
	return out, nil
}

// ImportableModelID is the chat model an archive names, when userID may use one of that name; nil
// otherwise, which leaves the row on the account's default.
func (d *Datastore) ImportableModelID(ctx context.Context, userID uuid.UUID, name string) (*uuid.UUID, error) {
	if strings.TrimSpace(name) == "" {
		return nil, nil
	}
	m, err := d.backupModelByName(ctx, userID, name)
	if err != nil || m == nil {
		return nil, err
	}
	err = d.CheckUserCanUseModel(ctx, userID, m.ID)
	if errors.Is(err, ErrModelNotFound) || errors.Is(err, ErrExperimentalModelNotAllowed) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &m.ID, nil
}

// CreateImportedPersonality creates a personality from an archive, with the voice it had when the
// account can use a speech model of that name that offers it, and with its background model when the
// account can use a chat model of that name. Everything is written at once: a later
// import takes a personality of that name for one the account already had and leaves it alone, so
// one created without its settings would stay that way. The caller has validated p.
func (d *Datastore) CreateImportedPersonality(ctx context.Context, userID uuid.UUID, p models.Personality, voice *exporter.PersonalityVoice, backgroundModel string) (*models.Personality, error) {
	var usable *models.PersonalityVoice
	if voice != nil {
		var err error
		if usable, err = d.importableVoice(ctx, userID, *voice); err != nil {
			return nil, err
		}
		if usable == nil {
			d.logger.Info("account import: personality voice not available here", zap.String("model", voice.Model))
		}
	}
	backgroundModelID, err := d.ImportableModelID(ctx, userID, backgroundModel)
	if err != nil {
		return nil, err
	}
	return d.createPersonality(ctx, userID, p, usable, backgroundModelID)
}

// importableVoice is an archive's voice on a model of this deployment, or nil when the account can
// use none of that name that offers it.
func (d *Datastore) importableVoice(ctx context.Context, userID uuid.UUID, v exporter.PersonalityVoice) (*models.PersonalityVoice, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	usable := []predicate.Model{
		entmodel.ConnectionIDIsNil(),
		entmodel.HasConnectionWith(providerconnection.UserID(userID)),
	}
	ids, err := tx.Model.Query().
		Where(entmodel.Name(v.Model), entmodel.Deleted(false), entmodel.KindEQ(entmodel.KindSpeech), entmodel.Or(usable...)).
		Order(ent.Asc(entmodel.FieldID)).
		IDs(ctx)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		voice, err := checkedPersonalityVoiceTx(ctx, tx, userID, models.PersonalityVoice{
			ModelID: id, Voice: v.Voice, Style: v.Style, Autoplay: v.Autoplay,
		})
		if err == nil {
			return &voice, nil
		}
		if !errors.Is(err, models.ErrInvalidPersonalityVoice) && !errors.Is(err, ErrExperimentalModelNotAllowed) {
			return nil, err
		}
	}
	return nil, nil
}

func ptrString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
