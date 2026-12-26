package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/agentjobs/schedule"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// sandboxedAgentJobNote is the refusal a sandboxed conversation gets for create_agent_job.
const sandboxedAgentJobNote = "scheduling jobs is not available in this sandboxed conversation"

type createAgentJobToolArgs struct {
	Title            *string  `json:"title,omitempty"`
	ScheduleInput    string   `json:"schedule_input"`
	Prompt           string   `json:"prompt"`
	SkillIDs         []string `json:"skill_ids,omitempty"`
	ModelOverride    string   `json:"model_override,omitempty"`
	UseCurrentThread *bool    `json:"use_current_thread,omitempty"`
	ThreadID         string   `json:"thread_id,omitempty"`
	// FollowUserTimezone is set only when the user asks for the job to follow them when they travel.
	FollowUserTimezone bool `json:"follow_user_timezone,omitempty"`
	// Parameters define the prompt's {{name}} placeholders; ParameterValues fill them (ADR 0x044).
	Parameters      []modeltypes.JobParameter `json:"parameters,omitempty"`
	ParameterValues []jobParamValueArg        `json:"parameter_values,omitempty"`
}

type createAgentJobToolResult struct {
	Success      bool                        `json:"success"`
	AgentJobID   string                      `json:"agent_job_id,omitempty"`
	ScheduleType models.AgentJobScheduleType `json:"schedule_type,omitempty"`
	Schedule     *string                     `json:"schedule,omitempty"`
	RunAt        *time.Time                  `json:"run_at,omitempty"`
	Timezone     string                      `json:"timezone,omitempty"`
	// RepeatIntervalMinutes and RepeatMaxRuns describe a repeat schedule (ADR 0x060).
	RepeatIntervalMinutes *int `json:"repeat_interval_minutes,omitempty"`
	RepeatMaxRuns         *int `json:"repeat_max_runs,omitempty"`
	// FollowsUserTimezone is true when the job follows the user's current timezone.
	FollowsUserTimezone bool                  `json:"follows_user_timezone,omitempty"`
	HumanSummary        string                `json:"human_summary,omitempty"`
	NextRunAt           *time.Time            `json:"next_run_at,omitempty"`
	ThreadID            string                `json:"thread_id,omitempty"`
	Status              models.AgentJobStatus `json:"status,omitempty"`
	// MissingParameters are the parameters still without a value (ADR 0x044).
	MissingParameters []string `json:"missing_parameters,omitempty"`
	// SkillsNotAttached are the skills the new job should have but could not be given.
	SkillsNotAttached []string `json:"skills_not_attached,omitempty"`
	Note              string   `json:"note,omitempty"`
	Error             string   `json:"error,omitempty"`
}

func (a *Agent) createAgentJobTool(ctx context.Context, chat *models.Chat, args []byte) (string, error) {
	var toolArgs createAgentJobToolArgs
	if err := json.Unmarshal(args, &toolArgs); err != nil {
		return marshalAgentJobToolResult(createAgentJobToolResult{
			Success: false,
			Error:   fmt.Sprintf("invalid arguments: %v", err),
		})
	}
	// A job runs in a chat of its own (not sandboxed, no persona) and may attach the owner's skills
	// and their MCP servers, so a sandboxed chat must not schedule one. The tool is not offered
	// there; this refuses a call the model makes anyway.
	if chat.IsSandboxed() {
		return marshalAgentJobToolResult(createAgentJobToolResult{
			Success: false,
			Error:   sandboxedAgentJobNote,
		})
	}
	scheduleInput := strings.TrimSpace(toolArgs.ScheduleInput)
	if scheduleInput == "" {
		return marshalAgentJobToolResult(createAgentJobToolResult{
			Success: false,
			Error:   "schedule_input is required",
		})
	}

	prompt := strings.TrimSpace(toolArgs.Prompt)
	if prompt == "" {
		return marshalAgentJobToolResult(createAgentJobToolResult{
			Success: false,
			Error:   "prompt is required",
		})
	}

	paramValues, err := mergeJobParamValues(nil, toolArgs.ParameterValues)
	if err != nil {
		return marshalAgentJobToolResult(createAgentJobToolResult{Success: false, Error: err.Error()})
	}

	// Where the job runs: thread_id names a conversation ("current", an id, or "new");
	// use_current_thread is the older way to say "current" and still works on its own.
	threadArg := strings.TrimSpace(toolArgs.ThreadID)
	useCurrent := toolArgs.UseCurrentThread != nil && *toolArgs.UseCurrentThread
	if threadArg == "" && useCurrent {
		threadArg = jobThreadCurrent
	}
	thread, err := resolveJobThread(ctx, a.ds, chat, threadArg)
	if err != nil {
		if errors.Is(err, errJobThreadLookup) {
			err = errors.New("could not check that conversation; try again")
		}
		return marshalAgentJobToolResult(createAgentJobToolResult{
			Success: false,
			Error:   err.Error(),
		})
	}
	if useCurrent && (thread == nil || *thread != chat.ID) {
		return marshalAgentJobToolResult(createAgentJobToolResult{
			Success: false,
			Error:   "use_current_thread and thread_id disagree; pass only thread_id",
		})
	}

	jobSkills, err := a.jobSkillsByRef(ctx, chat.UserID, toolArgs.SkillIDs)
	if err != nil {
		return marshalAgentJobToolResult(createAgentJobToolResult{Success: false, Error: err.Error()})
	}

	tz := "UTC"
	if clientTZ, ok := middleware.GetClientTimezoneFromContext(ctx); ok {
		if s := strings.TrimSpace(clientTZ); s != "" {
			tz = s
		}
	}

	now := time.Now()
	preview, err := schedule.Parse(ctx, a, chat.UserID, scheduleInput, tz, now)
	if err != nil {
		return marshalAgentJobToolResult(createAgentJobToolResult{
			Success: false,
			Error:   err.Error(),
		})
	}

	var nextRunAt *time.Time
	if len(preview.NextRuns) > 0 {
		n := preview.NextRuns[0]
		nextRunAt = &n
	}

	newJob := models.AgentJob{
		Title:              toolArgs.Title,
		Prompt:             prompt,
		ScheduleInput:      scheduleInput,
		ScheduleType:       preview.ScheduleType,
		Schedule:           preview.Schedule,
		RunAt:              preview.RunAt,
		Timezone:           preview.Timezone,
		FollowUserTimezone: toolArgs.FollowUserTimezone,
		Status:             models.AgentJobStatusActive,
		NextRunAt:          nextRunAt,
		RunCount:           0,

		RepeatIntervalMinutes: preview.RepeatIntervalMinutes,
		RepeatMaxRuns:         preview.RepeatMaxRuns,

		Parameters:      toolArgs.Parameters,
		ParameterValues: paramValues,
	}

	newJob.ChatID = thread

	chosenModel := strings.TrimSpace(toolArgs.ModelOverride)
	if chosenModel != "" {
		m, err := a.resolveModelByReference(ctx, chosenModel, modelResolverOptions{
			AllowDisplayName: true,
			AllowPrefixMatch: true,
			UserID:           chat.UserID,
		})
		if err != nil {
			return marshalAgentJobToolResult(createAgentJobToolResult{
				Success: false,
				Error:   "model_override: " + modelReferenceMessage(a.logger, err),
			})
		}
		modelID := m.ID
		newJob.ModelID = &modelID
	}

	created, err := a.ds.CreateAgentJob(ctx, chat.UserID, newJob)
	if msg := jobParamsToolError(err); msg != "" {
		return marshalAgentJobToolResult(createAgentJobToolResult{Success: false, Error: msg})
	}
	if err != nil {
		a.logger.Error("failed to create agent job via tool",
			zap.String("user_id", chat.UserID.String()),
			zap.Error(err),
		)
		return marshalAgentJobToolResult(createAgentJobToolResult{
			Success: false,
			Error:   fmt.Sprintf("failed to create agent job: %v", err),
		})
	}

	// Attach the skills to the new job so they are loaded at run time. The job exists by now, so a
	// failure is reported in the result's note rather than as a failed call.
	var notes, notAttached, retry, deleted []string
	for _, skill := range jobSkills {
		if attachErr := a.ds.AddAgentJobRitual(ctx, chat.UserID, created.ID, skill.ID); attachErr != nil {
			a.logger.Warn("failed to attach skill to agent job",
				zap.String("job_id", created.ID.String()),
				zap.String("skill_id", skill.ID.String()),
				zap.Error(attachErr),
			)
			notAttached = append(notAttached, skill.ID.String())
			name := fmt.Sprintf("%s (%s)", skillSlug(skill), skill.ID)
			if errors.Is(attachErr, datastore.ErrRitualNotFound) {
				deleted = append(deleted, name)
			} else {
				retry = append(retry, name)
			}
		}
	}
	if len(retry) > 0 {
		notes = append(notes, "The job was created, but some skills could not be attached to it: "+strings.Join(retry, ", ")+". Set them with update_agent_job (skill_ids).")
	}
	if len(deleted) > 0 {
		notes = append(notes, "The job was created without these skills, which were deleted in the meantime: "+strings.Join(deleted, ", ")+". Don't try to attach them again.")
	}
	if note := missingParamsNote(created.MissingParameters); note != "" {
		notes = append(notes, note)
	}

	result := createAgentJobToolResult{
		Success:             true,
		AgentJobID:          created.ID.String(),
		ScheduleType:        created.ScheduleType,
		Schedule:            created.Schedule,
		RunAt:               created.RunAt,
		Timezone:            created.Timezone,
		FollowsUserTimezone: created.FollowUserTimezone,
		HumanSummary:        preview.HumanSummary,
		NextRunAt:           created.NextRunAt,
		Status:              created.Status,

		RepeatIntervalMinutes: created.RepeatIntervalMinutes,
		RepeatMaxRuns:         created.RepeatMaxRuns,

		MissingParameters: created.MissingParameters,
		SkillsNotAttached: notAttached,
		Note:              strings.Join(notes, " "),
	}
	if created.ChatID != nil {
		result.ThreadID = created.ChatID.String()
	}

	return marshalAgentJobToolResult(result)
}

// jobSkillsByRef is skillsByRef for a job tool, which gets the turn's skills from ctx, so a skill can
// be named by its slug.
func (a *Agent) jobSkillsByRef(ctx context.Context, userID uuid.UUID, refs []string) ([]*models.Ritual, error) {
	var scope *turnSkills
	if c := turnChatContextFrom(ctx); c != nil {
		scope = c.skills
	}
	return a.skillsByRef(ctx, userID, scope, refs)
}

func marshalAgentJobToolResult(result createAgentJobToolResult) (string, error) {
	b, err := json.Marshal(result)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
