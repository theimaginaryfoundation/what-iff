package datastore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/ent"
	entmood "github.com/theimaginaryfoundation/what-iff/ent/mood"
	entritual "github.com/theimaginaryfoundation/what-iff/ent/ritual"
	entuser "github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/skills"
	"go.uber.org/zap"
)

// ErrAgentModeSkillNeedsManualAttachment distinguishes valid connector-bearing skills
// from nonexistent or inaccessible skills. An agent attaches a new one to a mode only with
// the person's approval (allowConnectorSkills); UpdateAgentMood returns this error otherwise.
var ErrAgentModeSkillNeedsManualAttachment = errors.New("attach connector-bearing skill manually in mode settings")

// ErrAgentModeSkillLimit rejects oversized attachment lists before querying storage.
var ErrAgentModeSkillLimit = errors.New("too many skills for agent mode authoring")

// ErrAgentConfigurationConflict means the expected text changed before a conditional write.
var ErrAgentConfigurationConflict = errors.New("configuration changed before save")

// AgentConfigurationStoragePhase classifies transaction failures without exposing driver text.
type AgentConfigurationStoragePhase string

const (
	AgentConfigurationPhaseBegin    AgentConfigurationStoragePhase = "begin"
	AgentConfigurationPhaseLookup   AgentConfigurationStoragePhase = "lookup"
	AgentConfigurationPhaseWrite    AgentConfigurationStoragePhase = "write"
	AgentConfigurationPhaseReadback AgentConfigurationStoragePhase = "readback"
	AgentConfigurationPhaseCommit   AgentConfigurationStoragePhase = "commit"
)

// SafeLabel returns a known constant for diagnostics, never arbitrary input.
func (p AgentConfigurationStoragePhase) SafeLabel() string {
	switch p {
	case AgentConfigurationPhaseBegin, AgentConfigurationPhaseLookup, AgentConfigurationPhaseWrite, AgentConfigurationPhaseReadback, AgentConfigurationPhaseCommit:
		return string(p)
	default:
		return "unknown"
	}
}

// BeforeCommit reports whether a failure occurred before a commit was attempted.
// Unknown phases are conservative: the caller must verify the result before retrying.
func (p AgentConfigurationStoragePhase) BeforeCommit() bool {
	return p.SafeLabel() != "unknown" && p != AgentConfigurationPhaseCommit
}

// AgentConfigurationStorageError identifies an unexpected storage phase while
// keeping the raw driver error out of the public Error string.
// Phase must be a fixed internal storage-stage label. Cause is for raw driver or Ent errors
// and error classification only; never construct it from user-provided text or include it in
// user messages or logs. Even raw driver errors may contain private configuration or SQL values.
type AgentConfigurationStorageError struct {
	Phase AgentConfigurationStoragePhase
	Cause error
}

func (e *AgentConfigurationStorageError) Error() string {
	return "configuration storage " + e.Phase.SafeLabel() + " failed (see logs)"
}

func (e *AgentConfigurationStorageError) Unwrap() error { return e.Cause }

func agentConfigurationStorageError(phase AgentConfigurationStoragePhase, err error) error {
	return &AgentConfigurationStorageError{Phase: phase, Cause: err}
}

// A single shared limit serves both the early tool check and this datastore check.
// Keep the preflight at public datastore entry points to avoid opening an oversized query.
func checkAgentModeSkillLimit(ids []uuid.UUID) error {
	if len(ids) > models.MaxAgentModeSkillIDs {
		return ErrAgentModeSkillLimit
	}
	return nil
}

// rollbackAgentConfiguration ignores a nil transaction and the expected post-commit rollback result.
func (d *Datastore) rollbackAgentConfiguration(tx *ent.Tx) {
	if tx == nil {
		return
	}
	if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) && d.logger != nil {
		d.logger.Warn("configuration rollback failed", zap.String("error_type", fmt.Sprintf("%T", err)))
	}
}

// checkAgentModeSkills checks that every skill is the owner's, and, unless allowConnectorSkills
// (the person approved the change), that the call brings no new connector-bearing skill into
// scope indirectly. Existing attached skills may be retained or removed.
// SECURITY: existing must be the complete, authoritative set of attached skill IDs read
// from the owned mode in this same transaction, never from caller input, a cache, or a
// filtered listing. Pass nil only when creating a mode that has no existing attachments.
func checkAgentModeSkills(ctx context.Context, tx *ent.Tx, userID uuid.UUID, ids, existing []uuid.UUID, allowConnectorSkills bool) error {
	if err := checkAgentModeSkillLimit(ids); err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := tx.Ritual.Query().Where(entritual.IDIn(ids...), entritual.HasOwnerWith(entuser.ID(userID))).WithMcpServers().All(ctx)
	if err != nil {
		return agentConfigurationStorageError(AgentConfigurationPhaseLookup, err)
	}
	if len(rows) != len(ids) {
		return ErrRitualNotFound
	}
	if allowConnectorSkills {
		return nil
	}
	already := make(map[uuid.UUID]bool, len(existing))
	for _, id := range existing {
		already[id] = true
	}
	for _, row := range rows {
		if !already[row.ID] && len(row.Edges.McpServers) != 0 {
			return ErrAgentModeSkillNeedsManualAttachment
		}
	}
	return nil
}

// UpdateAgentMood is a field-specific update: it writes only the patch's fields (never the
// reasoning effort or loop), so a concurrent manual update to any other field is kept.
// Attachment authorization derives existing IDs only from the complete owner-scoped
// relationship read in this transaction, never from caller input or cached state.
// It can return ErrAgentModeSkillLimit, ErrRitualNotFound or
// ErrAgentModeSkillNeedsManualAttachment before writing any requested changes.
func (d *Datastore) UpdateAgentMood(ctx context.Context, userID, id uuid.UUID, patch models.AgentModePatch, allowConnectorSkills bool) (*models.Mood, error) {
	if patch.RitualIDs != nil {
		if err := checkAgentModeSkillLimit(*patch.RitualIDs); err != nil {
			return nil, err
		}
	}
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		return nil, agentConfigurationStorageError(AgentConfigurationPhaseBegin, err)
	}
	defer d.rollbackAgentConfiguration(tx)
	// Lock the mode row before reading its skills: under READ COMMITTED a skill attached by another
	// transaction after the read below could otherwise commit before ClearRituals and be dropped
	// with no conflict. Every write that replaces a mode's skills (UpdateMood too) updates this row,
	// so it waits for the lock, and this read sees its result.
	row, err := tx.Mood.Query().Where(entmood.ID(id), entmood.HasOwnerWith(entuser.ID(userID))).WithRituals().Modify(lockRowForUpdate).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrMoodNotFound
	}
	if err != nil {
		return nil, agentConfigurationStorageError(AgentConfigurationPhaseLookup, err)
	}
	update := tx.Mood.UpdateOneID(id)
	if patch.ExpectedName != nil {
		update.Where(entmood.NameEQ(*patch.ExpectedName))
	}
	if patch.ExpectedDescription != nil {
		update.Where(entmood.DescriptionEQ(*patch.ExpectedDescription))
	}
	if patch.ExpectedPromptSnippet != nil {
		update.Where(entmood.PromptSnippetEQ(*patch.ExpectedPromptSnippet))
	}
	if patch.ExpectedRecommendedModel != nil {
		if *patch.ExpectedRecommendedModel == "" {
			// Rows from before the column existed hold NULL, which reads as "" (Auto).
			update.Where(entmood.Or(entmood.RecommendedModelEQ(""), entmood.RecommendedModelIsNil()))
		} else {
			update.Where(entmood.RecommendedModelEQ(*patch.ExpectedRecommendedModel))
		}
	}
	if patch.Name != nil {
		update.SetName(*patch.Name)
	}
	if patch.Description != nil {
		update.SetDescription(*patch.Description)
	}
	if patch.PromptSnippet != nil {
		update.SetPromptSnippet(*patch.PromptSnippet)
	}
	if patch.RecommendedModel != nil {
		update.SetRecommendedModel(*patch.RecommendedModel)
	}
	if patch.RitualIDs != nil {
		// Use the complete relationship from the authoritative owner-scoped query above.
		old := make([]uuid.UUID, 0, len(row.Edges.Rituals))
		for _, skill := range row.Edges.Rituals {
			old = append(old, skill.ID)
		}
		// The new list was planned from an earlier read: a skill attached or removed elsewhere
		// since would be lost by replacing the relationship.
		if patch.ExpectedRitualIDs != nil && !sameIDSet(old, *patch.ExpectedRitualIDs) {
			return nil, ErrAgentConfigurationConflict
		}
		if err := checkAgentModeSkills(ctx, tx, userID, *patch.RitualIDs, old, allowConnectorSkills); err != nil {
			return nil, err
		}
		update.ClearRituals().AddRitualIDs((*patch.RitualIDs)...)
	}
	if _, err := update.Save(ctx); err != nil {
		// The row was read above in this transaction, so not found means a guard did not match.
		if ent.IsNotFound(err) {
			return nil, ErrAgentConfigurationConflict
		}
		return nil, agentConfigurationStorageError(AgentConfigurationPhaseWrite, err)
	}
	result, err := tx.Mood.Query().Where(entmood.ID(id)).WithImages().WithRituals().WithPersonalities().Only(ctx)
	if err != nil {
		return nil, agentConfigurationStorageError(AgentConfigurationPhaseReadback, err)
	}
	if err := tx.Commit(); err != nil {
		return nil, agentConfigurationStorageError(AgentConfigurationPhaseCommit, err)
	}
	return toMoodModel(result), nil
}

// sameIDSet reports whether a and b hold the same IDs, in any order.
func sameIDSet(a, b []uuid.UUID) bool {
	if len(a) != len(b) {
		return false
	}
	seen := make(map[uuid.UUID]int, len(a))
	for _, id := range a {
		seen[id]++
	}
	for _, id := range b {
		if seen[id] == 0 {
			return false
		}
		seen[id]--
	}
	return true
}

// UpdateAgentSkill validates a merged snapshot with the existing skill rules but writes only
// the requested instruction fields. Connector edges, scope, executable files and
// allowed-tools metadata are untouched; the caller maps storage errors to safe tool errors.
func (d *Datastore) UpdateAgentSkill(ctx context.Context, userID, id uuid.UUID, patch models.AgentSkillPatch) (*models.Ritual, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		return nil, agentConfigurationStorageError(AgentConfigurationPhaseBegin, err)
	}
	defer d.rollbackAgentConfiguration(tx)
	row, err := tx.Ritual.Query().Where(entritual.ID(id), entritual.HasOwnerWith(entuser.ID(userID))).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrRitualNotFound
	}
	if err != nil {
		return nil, agentConfigurationStorageError(AgentConfigurationPhaseLookup, err)
	}
	// toRitualModel returns the canonical *models.Ritual normalization input.
	// Validate the merged instruction fields without writing its slug, scope or connector fields.
	// Normalization must not expand the patch's explicit write allowlist; permissions and
	// relationships remain exclusively managed by their existing APIs.
	req := toRitualModel(row)
	if patch.Name != nil {
		req.Name = *patch.Name
	}
	if patch.Description != nil {
		req.Description = *patch.Description
	}
	if patch.Content != nil {
		req.Content = *patch.Content
	}
	if patch.License != nil {
		req.License = patch.License
	}
	if patch.Compatibility != nil {
		req.Compatibility = patch.Compatibility
	}
	if err := skills.Normalize(req, false); err != nil {
		return nil, err
	}
	update := tx.Ritual.UpdateOneID(id)
	if patch.ExpectedName != nil {
		update.Where(entritual.NameEQ(*patch.ExpectedName))
	}
	if patch.ExpectedDescription != nil {
		update.Where(entritual.DescriptionEQ(*patch.ExpectedDescription))
	}
	if patch.ExpectedContent != nil {
		update.Where(entritual.ContentEQ(*patch.ExpectedContent))
	}
	if patch.Name != nil {
		update.SetName(req.Name)
	}
	if patch.Description != nil {
		update.SetDescription(req.Description)
	}
	if patch.Content != nil {
		update.SetContent(req.Content)
	}
	if patch.License != nil {
		update.SetLicense(req.LicenseText())
	}
	if patch.Compatibility != nil {
		update.SetCompatibility(req.CompatibilityText())
	}
	if _, err := update.Save(ctx); err != nil {
		// The row was read above in this transaction, so not found means a guard did not match.
		if ent.IsNotFound(err) {
			return nil, ErrAgentConfigurationConflict
		}
		return nil, agentConfigurationStorageError(AgentConfigurationPhaseWrite, err)
	}
	result, err := tx.Ritual.Query().Where(entritual.ID(id)).WithPersonality().WithMcpServers().Only(ctx)
	if err != nil {
		return nil, agentConfigurationStorageError(AgentConfigurationPhaseReadback, err)
	}
	if err := tx.Commit(); err != nil {
		return nil, agentConfigurationStorageError(AgentConfigurationPhaseCommit, err)
	}
	return toRitualModel(result), nil
}

// AuditAgentConfiguration records successful configuration writes without copying instructions.
// promptID is the person's approval, or uuid.Nil for an add that needed none.
// Like the other agent audit helpers, this is best-effort after commit: writeAuditLog
// logs storage failures, but they must not turn an already committed save into a retry.
// The agent supplies a bounded post-commit context; writeAuditLog uses it for the database call.
func (d *Datastore) AuditAgentConfiguration(ctx context.Context, userID, chatID, id, promptID uuid.UUID, turnID, tool string, kind models.AgentConfigurationKind, fields []string) {
	metadata := map[string]any{"kind": kind, "chat_id": chatID.String(), "turn_id": turnID, "id": id.String(), "fields": fields, "approved": promptID != uuid.Nil}
	if promptID != uuid.Nil {
		metadata["prompt_id"] = promptID.String()
	}
	d.writeAuditLog(ctx, auditEntry{
		Category:      "configuration",
		Action:        tool,
		Message:       "agent saved configuration",
		SubjectUserID: &userID,
		Metadata:      metadata,
	})
}
