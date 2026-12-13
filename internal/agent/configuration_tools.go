package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Mode and skill authoring: create_mode, update_mode, create_skill and update_skill. All four are
// approval-required catalog tools (tool_approval.go). Creating a mode or skill, and changing what
// one already holds (its name, description, model, a context or instruction edit, detaching a
// skill), is shown to the person on an approval card. A call that only adds (context_append,
// add_skills, content_append) is prepared as pre-approved and runs straight away, so agents can
// keep a mode or skill current as they learn without asking each time; attaching a skill that
// brings connectors is the exception, as it widens what the mode can reach.
//
// Every prepare reads the current record and works out the change; every execute reads it again
// and refuses a gated change whose "before" moved on meanwhile (the person approved that change,
// not one over different text). Adds apply to the fresh record.

// Bounds on what an agent can store in a mode. Skill fields use the skills package's limits.
const (
	maxModeNameRunes        = 100
	maxModeDescriptionRunes = 1000
	maxModeContextBytes     = 64 * 1024
)

const configurationAuditTimeout = 2 * time.Second

// configurationToolStore is the narrow datastore seam for configuration authoring (a test
// hook can replace it). Keep unrelated reads, policy and writes out of this interface.
type configurationToolStore interface {
	GetMood(ctx context.Context, userID, id uuid.UUID) (*models.Mood, error)
	GetMoodsForPersonality(ctx context.Context, userID, personalityID uuid.UUID) ([]*models.Mood, error)
	CreateAgentMood(ctx context.Context, userID, personalityID uuid.UUID, model string, req models.CreateMoodRequest) (*models.Mood, error)
	UpdateAgentMood(ctx context.Context, userID, id uuid.UUID, patch models.AgentModePatch, allowConnectorSkills bool) (*models.Mood, error)
	GetRitual(ctx context.Context, userID, id uuid.UUID) (*models.Ritual, error)
	GetRitualBySlug(ctx context.Context, userID uuid.UUID, slug string) (*models.Ritual, error)
	ListRitualsInChatScope(ctx context.Context, userID, personalityID uuid.UUID) ([]*models.Ritual, error)
	RitualSlugTaken(ctx context.Context, userID uuid.UUID, slug string, excludeID uuid.UUID) (bool, error)
	CreateRitual(ctx context.Context, userID uuid.UUID, ritual models.Ritual) (*models.Ritual, error)
	UpdateAgentSkill(ctx context.Context, userID, id uuid.UUID, patch models.AgentSkillPatch) (*models.Ritual, error)
	CheckUserCanUseModel(ctx context.Context, userID, modelID uuid.UUID) error
	AuditAgentConfiguration(ctx context.Context, userID, chatID, id, promptID uuid.UUID, turnID, tool string, kind models.AgentConfigurationKind, fields []string)
}

func (a *Agent) configurationStore() configurationToolStore {
	if a.testHooks.ConfigurationStore != nil {
		return a.testHooks.ConfigurationStore
	}
	if a.ds == nil {
		return nil
	}
	return a.ds
}

var errConfigurationSandboxed = errors.New("modes and skills can't be created or changed from a sandboxed conversation")

// configurationPreconditions are what every authoring tool needs before anything else.
func (a *Agent) configurationPreconditions(chatCtx *chatContext) error {
	if chatCtx == nil || chatCtx.chat == nil {
		return fmt.Errorf("this tool needs an active conversation")
	}
	if chatCtx.chat.IsSandboxed() {
		return errConfigurationSandboxed
	}
	if a.configurationStore() == nil {
		return fmt.Errorf("modes and skills are not available")
	}
	return nil
}

// auditConfiguration records a committed save. It is best-effort and bounded independently of the
// turn: an audit outage must not turn a committed save into a failed tool call.
func (a *Agent) auditConfiguration(ctx context.Context, chatCtx *chatContext, id uuid.UUID, approval approvalRecord, tool string, kind models.AgentConfigurationKind, fields []string) {
	auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), configurationAuditTimeout)
	defer cancel()
	a.configurationStore().AuditAgentConfiguration(auditCtx, chatCtx.chat.UserID, chatCtx.chat.ID, id, approval.promptID, chatCtx.turnID, tool, kind, fields)
}

// changeAfter is the planned value of a field, or nil when the plan doesn't change it.
func changeAfter(changes []models.AgentPromptChange, field string) *string {
	for _, c := range changes {
		if c.Field == field {
			v := c.After
			return &v
		}
	}
	return nil
}

// ── Nudges ──────────────────────────────────────────────────────────────────────────────────────

// configurationDeveloperNote tells the model, on a turn that offers the authoring tools, when to
// reach for them. Without it agents never think to: modes and skills read as the user's settings,
// not something the agent maintains. The active mode's own block carries the "keep this mode
// current" note (modeUpkeepNote); this one covers proposing new skills and modes.
func configurationDeveloperNote(policy turnToolPolicy, chatCtx *chatContext) string {
	skillsOffered := policy.offersTool(tools.CreateSkillToolSpec.Name)
	modesOffered := policy.offersTool(tools.CreateModeToolSpec.Name) && chatCtx != nil && chatCtx.chat != nil &&
		(chatCtx.chat.IsAutoMood || chatCtx.activeMood != nil)
	if !skillsOffered && !modesOffered {
		return ""
	}
	var b strings.Builder
	b.WriteString("Skills and modes: you help maintain how you work with this user. ")
	if skillsOffered {
		b.WriteString("A skill is a saved how-to for one recurring task. When the user explains or corrects how they want a repeatable task done, or you work out a procedure together that you'll need again, offer to save it with create_skill once the task is done. When a skill you loaded turns out to be missing something, add it with update_skill (content_append). ")
	}
	if modesOffered {
		b.WriteString("A mode is a way of working for one kind of conversation, with its own standing context, skills and model. When this conversation settles into a recurring kind of work that none of this personality's modes covers, propose one with create_mode. ")
	}
	b.WriteString("Creating one, or changing what one holds, shows the user an approval card, so propose it with the tool rather than asking first; adding to one needs no approval. Don't propose for one-off tasks, and don't repeat a proposal the user declined. Load these tools with load_tools when you need them.")
	return b.String()
}
