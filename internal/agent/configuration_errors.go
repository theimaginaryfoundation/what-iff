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
	// Best-effort debugging position: InputOffset is the decoder boundary, whereas
	// SyntaxError.Offset counts bytes read at the syntax failure. Not an exact index.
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
	if errors.As(err, &storage) {
		switch storage.Phase {
		case "lookup":
			return configurationFailure("lookup", "lookup_failed", "could not retrieve the required configuration; try again or contact support if the problem persists", err)
		case "begin":
			return configurationFailure("save", "transaction_start_failed", "could not start the configuration save; no write was attempted; try again or contact support", err)
		case "write":
			return configurationFailure("save", "write_failed", "the configuration write failed before commit; check the saved list before retrying", err)
		case "readback":
			return configurationFailure("save", "readback_failed", "could not verify the configuration before commit; check the saved list before retrying", err)
		case "commit":
			return configurationFailure("save", "commit_unconfirmed", "could not confirm that configuration was saved; check the saved mode or skill list before retrying", err)
		}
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
			types := configurationCauseTypes(failure.cause)
			fields = append(fields, zap.Strings("cause_types", types))
			if len(types) > 1 {
				fields = append(fields, zap.String("cause_type", types[len(types)-1]))
			}
			var storage *datastore.AgentConfigurationStorageError
			if errors.As(failure.cause, &storage) {
				fields = append(fields, zap.String("storage_phase", storage.Phase))
			}
		}
		if failure.code == "invalid_json" {
			fields = append(fields, zap.Int64("json_offset", failure.offset))
		}
		a.logger.Warn("configuration operation failed", fields...)
	}
	return fmt.Errorf("%s [%s/%s]", failure.message, failure.phase, failure.code)
}

// configurationCauseTypes walks bounded wrapping chains (including joined errors).
// Only Go type names are recorded, never raw error messages or values. The bound
// protects logging from unusually deep or cyclic error graphs.
func configurationCauseTypes(err error) []string {
	const maxCauseTypes = 16
	var types []string
	var visit func(error)
	visit = func(current error) {
		if current == nil || len(types) >= maxCauseTypes {
			return
		}
		types = append(types, fmt.Sprintf("%T", current))
		if joined, ok := current.(interface{ Unwrap() []error }); ok {
			for _, cause := range joined.Unwrap() {
				if len(types) >= maxCauseTypes {
					break
				}
				visit(cause)
			}
			return
		}
		visit(errors.Unwrap(current))
	}
	visit(err)
	return types
}
