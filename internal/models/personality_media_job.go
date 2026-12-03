package models

import "time"

// PersonalityMediaJobResponse is returned when a personality generation/media job is enqueued (HTTP 202).
type PersonalityMediaJobResponse struct {
	JobID   string `json:"job_id"`
	JobType string `json:"job_type"`
}

// ActivePersonalityMediaJob describes an in-flight personality-related background job, if any.
type ActivePersonalityMediaJob struct {
	JobID           string  `json:"job_id"`
	JobType         string  `json:"job_type"`
	Reference       string  `json:"reference"`
	Status          string  `json:"status"`
	PersonalityID   *string `json:"personality_id,omitempty"`
	PersonalityName *string `json:"personality_name,omitempty"`
	FlowID          *string `json:"flow_id,omitempty"`
	Error           string  `json:"error,omitempty"`

	// ExpressionMode distinguishes expression_grid runs: "default" (assigns the default grid) or
	// "candidates" (unassigned candidates for the Generate modal). Empty for other job types.
	ExpressionMode string `json:"expression_mode,omitempty"`
	// ExpressionOrigin is "agent" for a candidates run an agent started in a chat
	// (generate_expressions): its candidates are on a chat card, not the Generate modal.
	ExpressionOrigin string `json:"expression_origin,omitempty"`
	// ExpressionChatID is the thread an agent's candidates run was started from.
	ExpressionChatID *string `json:"expression_chat_id,omitempty"`
}

// PersonalityMediaJobConflict is returned on HTTP 409 when a media job is already running.
type PersonalityMediaJobConflict struct {
	Message string                    `json:"message"`
	Active  ActivePersonalityMediaJob `json:"active"`
}

// ChatExpressionRun is an agent's generate_expressions run in a chat, listed so the chat can show
// its candidates card even when the turn that started it was stopped before its tool call was
// saved (GET /chat/{chatId}/expression-runs).
type ChatExpressionRun struct {
	JobID string `json:"job_id"`
	// Status is the run's job status: pending, processing or complete.
	Status          string `json:"status"`
	PersonalityID   string `json:"personality_id"`
	PersonalityName string `json:"personality_name,omitempty"`
	// Candidates are the run's portraits once it is complete.
	Candidates []ChatExpressionRunCandidate `json:"candidates"`
	CreatedAt  time.Time                    `json:"created_at"`
}

// ChatExpressionRunCandidate is one portrait of a ChatExpressionRun.
type ChatExpressionRunCandidate struct {
	CandidateID string `json:"candidate_id"`
	Expression  string `json:"expression"`
}
