package agent

import (
	"context"
	"errors"
	"fmt"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// Datastore errors from the mode and skill authoring tools reach the model, so only these
// deliberately chosen messages cross the boundary: driver and SQL errors can carry private or
// untrusted text. Anything else becomes a generic message and is logged by type and safe phase only.
var configurationSaveFailures = []struct {
	target  error
	message string
}{
	{datastore.ErrAgentConfigurationConflict, "the mode or skill changed during the save; nothing was written. Re-read it before retrying; request fresh approval for any approved edit"},
	{datastore.ErrMoodNotFound, "mode not found or not yours"},
	{datastore.ErrRitualNotFound, "skill not found or not yours"},
	{datastore.ErrPersonalityNotFound, "this conversation's personality no longer exists"},
	{datastore.ErrRitualSlugTaken, "another skill already uses that slug; pick a different name or change the existing skill with update_skill"},
	{datastore.ErrAgentModeSkillNeedsManualAttachment, "that skill brings connectors, so attaching it needs the user's approval"},
	{datastore.ErrAgentModeSkillLimit, fmt.Sprintf("a mode can have at most %d skills", models.MaxAgentModeSkillIDs)},
	{datastore.ErrInvalidRequestBody, "invalid request; check the fields you sent"},
	{datastore.ErrUnauthorized, "this account can't save that"},
}

// configurationSaveError maps a failed write to a message for the model. Cancellation stays
// recognisable to the turn loop. A write whose outcome is unknown says to check before retrying,
// so a lost commit response doesn't turn into a duplicate.
func (a *Agent) configurationSaveError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	for _, f := range configurationSaveFailures {
		if errors.Is(err, f.target) {
			return errors.New(f.message)
		}
	}
	a.logConfigurationFailure(err)
	var storage *datastore.AgentConfigurationStorageError
	if errors.As(err, &storage) && (storage.Phase == "begin" || storage.Phase == "lookup" || storage.Phase == "write" || storage.Phase == "readback") {
		return errors.New("could not save it (nothing was written); try again once")
	}
	return errors.New("could not confirm it was saved; check the mode or skill before trying again")
}

// configurationLookupError maps a failed read to message, or to a generic error for anything but
// not-found.
func (a *Agent) configurationLookupError(err error, message string) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if errors.Is(err, datastore.ErrMoodNotFound) || errors.Is(err, datastore.ErrRitualNotFound) {
		return errors.New(message)
	}
	a.logConfigurationFailure(err)
	return errors.New("could not read your modes and skills just now; try again once")
}

func (a *Agent) logConfigurationFailure(err error) {
	if a.logger == nil {
		return
	}
	fields := []zap.Field{zap.String("error_type", fmt.Sprintf("%T", err))}
	var storage *datastore.AgentConfigurationStorageError
	if errors.As(err, &storage) && storage != nil {
		// Only known constant labels may cross the logging boundary. Never log Cause.
		phase := "unknown"
		switch storage.Phase {
		case "begin", "lookup", "write", "readback", "commit":
			phase = storage.Phase
		}
		fields = append(fields, zap.String("storage_phase", phase))
	}
	a.logger.Warn("mode/skill authoring: storage failure", fields...)
}
