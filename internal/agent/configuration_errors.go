package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/skills"
	"go.uber.org/zap"
)

// configurationError holds a safe explanation separately from the internal cause.
// Do not expose the cause through Error or Unwrap: driver and decoder errors can
// contain untrusted or private input. Cancellation is returned unchanged instead.
type configurationError struct {
	phase   string
	code    string
	message string
	cause   error
	offset  int64
}

func (e *configurationError) Error() string { return e.message }

func configurationFailure(phase, code, message string, cause error) *configurationError {
	return &configurationError{phase: phase, code: code, message: message, cause: cause}
}

func configurationJSONError(message string, dec *json.Decoder, cause error) *configurationError {
	e := configurationFailure("validation", "invalid_json", message, cause)
	e.offset = dec.InputOffset()
	var syntax *json.SyntaxError
	if errors.As(cause, &syntax) {
		e.offset = syntax.Offset
	}
	return e
}

// Only these deliberately selected messages may cross the datastore boundary.
// An ordered list and errors.Is also recognize wrapped sentinels.
var configurationSaveFailures = []struct {
	target  error
	phase   string
	code    string
	message string
}{
	{datastore.ErrMoodNotFound, "lookup", "mode_not_found", "mode not found or not accessible; refresh the mode list and select a mode you own"},
	{datastore.ErrRitualNotFound, "lookup", "skill_not_found", "skill not found or not accessible; refresh the skill list and select skills you own"},
	{datastore.ErrPersonalityNotFound, "lookup", "personality_not_found", "personality not found or not accessible; select an available personality"},
	{datastore.ErrRitualSlugTaken, "validation", "skill_name_conflict", "another skill already uses that slug; choose a different name or edit the existing skill"},
	{datastore.ErrAgentModeSkillNeedsManualAttachment, "policy", "manual_connector_attachment", "this skill has MCP connectors; attach it manually in mode settings"},
	{datastore.ErrAgentModeSkillLimit, "validation", "skill_limit", fmt.Sprintf("a mode can contain at most %d agent-selected skills", models.MaxAgentModeSkillIDs)},
	{datastore.ErrInvalidRequestBody, "validation", "invalid_request", "invalid configuration request; check the required fields and current model"},
	{skills.ErrInvalid, "validation", "invalid_skill", "skill instructions or metadata failed validation; check the skill's required text and metadata in settings"},
	{datastore.ErrUnauthorized, "policy", "not_authorized", "the account is not authorized to save this configuration"},
}

func (a *Agent) configurationLookupError(tool string, err error, message string) error {
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	if errors.Is(err, datastore.ErrModelNotFound) || errors.Is(err, datastore.ErrExperimentalModelNotAllowed) || errors.Is(err, datastore.ErrPersonalityNotFound) {
		return configurationFailure("lookup", "selection_unavailable", message, err)
	}
	return configurationFailure("lookup", "lookup_failed", "could not retrieve the required configuration; try again or contact support if the problem persists", err)
}

// Cancellation and deadline errors must remain recognizable to the turn loop.
func (a *Agent) configurationSaveError(tool string, err error) error {
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	for _, failure := range configurationSaveFailures {
		if errors.Is(err, failure.target) {
			return configurationFailure(failure.phase, failure.code, failure.message, err)
		}
	}
	var storage *datastore.AgentConfigurationStorageError
	if errors.As(err, &storage) && storage.Phase == "lookup" {
		return configurationFailure("lookup", "lookup_failed", "could not retrieve the saved configuration; try again or contact support if the problem persists", err)
	}
	// A lost commit response is ambiguous; do not tell the model to create duplicates.
	return configurationFailure("save", "save_unconfirmed", "could not confirm that configuration was saved; check the saved mode or skill list before retrying", err)
}

// All ordinary failure paths reach the existing tool-error output, including the
// live chat tool timeline. Logs contain phase, stable code, operation, error types
// and JSON byte offset only, never argument text, SQL messages or instructions.
func (a *Agent) reportConfigurationFailure(c *chatContext, tool string, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var failure *configurationError
	if !errors.As(err, &failure) {
		// Fail closed if a future caller forgets to map an internal error.
		failure = configurationFailure("operation", "unexpected_failure", "could not confirm that configuration was saved; check the saved list before retrying", err)
	}
	if a.logger != nil {
		fields := []zap.Field{
			zap.String("tool", tool),
			zap.String("phase", failure.phase),
			zap.String("code", failure.code),
		}
		if c != nil && c.chat != nil {
			fields = append(fields, zap.String("chat_id", c.chat.ID.String()), zap.String("turn_id", c.turnID))
		}
		if failure.cause != nil {
			fields = append(fields, zap.String("error_type", fmt.Sprintf("%T", failure.cause)))
			if cause := errors.Unwrap(failure.cause); cause != nil {
				fields = append(fields, zap.String("cause_type", fmt.Sprintf("%T", cause)))
			}
		}
		if failure.code == "invalid_json" {
			fields = append(fields, zap.Int64("json_offset", failure.offset))
		}
		a.logger.Warn("configuration operation failed", fields...)
	}
	return fmt.Errorf("%s [%s/%s]", failure.message, failure.phase, failure.code)
}
