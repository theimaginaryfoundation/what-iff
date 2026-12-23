package agent

import (
	"errors"
	"fmt"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/internal/agentjobs/params"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

// jobParamValueArg is one parameter value in create_agent_job / update_agent_job (ADR 0x044).
// The tools take values as a list rather than a name-keyed object, since strict tool schemas
// can't describe an object with free-form keys.
type jobParamValueArg struct {
	Name  string    `json:"name"`
	Value *string   `json:"value,omitempty"`
	Items *[]string `json:"items,omitempty"`
}

// mergeJobParamValues applies the tool's values over base (nil for a new job). A value with
// neither value nor items, or with an empty one, clears that parameter. The result is checked
// against the definitions by the datastore (params.Prepare).
func mergeJobParamValues(base modeltypes.JobParameterValues, args []jobParamValueArg) (modeltypes.JobParameterValues, error) {
	out := modeltypes.JobParameterValues{}
	for name, v := range base {
		out[name] = v
	}
	for _, a := range args {
		name := strings.TrimSpace(a.Name)
		if name == "" {
			return nil, errors.New("each parameter value needs a name")
		}
		switch {
		case a.Value != nil && a.Items != nil:
			return nil, fmt.Errorf("parameter value %s: pass value or items, not both", name)
		case a.Items != nil && len(*a.Items) > 0:
			out[name] = modeltypes.ListValue(*a.Items...)
		case a.Value != nil && strings.TrimSpace(*a.Value) != "":
			out[name] = modeltypes.TextValue(*a.Value)
		default:
			delete(out, name)
		}
	}
	return out, nil
}

// jobParamsToolError turns a job-parameter error into the message the model gets, or "" when
// err is not one.
func jobParamsToolError(err error) string {
	var verr *params.ValidationError
	if errors.As(err, &verr) {
		return "invalid job parameters: " + verr.Error()
	}
	var missing *params.MissingError
	if errors.As(err, &missing) || errors.Is(err, datastore.ErrAgentJobNeedsValues) {
		names := ""
		if missing != nil {
			names = strings.Join(missing.Names, ", ")
		}
		return "the job can't be active until every parameter has a value; missing: " + names
	}
	return ""
}

// jobWriteRefusal turns a refused job write into the message the model gets, saying what to do
// instead, or "" when err is a failure rather than a refusal.
func jobWriteRefusal(err error) string {
	switch {
	case errors.Is(err, datastore.ErrAgentJobActiveLimit):
		return "this account already has as many active jobs as you may add to, so change an existing one with update_agent_job instead, or ask the user which jobs to pause or delete"
	case errors.Is(err, datastore.ErrAgentJobRunStartedJob):
		return "a scheduled run can start only one job and this run already has, so put the rest in that job with update_agent_job, or tell the user what else you would schedule"
	case errors.Is(err, datastore.ErrAgentJobTooSoon):
		return fmt.Sprintf("minimum recurring interval is %d minutes, which also applies to a job started by a scheduled run, so schedule its first run at least %d minutes from now", models.MinRepeatIntervalMinutes, models.MinRepeatIntervalMinutes)
	case errors.Is(err, datastore.ErrAgentJobRepeatRunsDone):
		return err.Error()
	default:
		return jobParamsToolError(err)
	}
}

// missingParamsNote is the note a tool result carries when the job waits for values.
func missingParamsNote(missing []string) string {
	if len(missing) == 0 {
		return ""
	}
	return "The job can't run until these parameters have values: " + strings.Join(missing, ", ") +
		". Ask the user for them, then set them with update_agent_job (parameter_values)."
}
