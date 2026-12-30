package agent

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// Enforced approvals (ADR 0x042). ask_user lets the agent ask for approval when it judges it
// should; a tool marked RequiresApproval in the catalog gets it whatever the agent judges. The
// dispatcher runs such a tool in two steps:
//
//  1. prepare: check the arguments and work out the exact change, without making it. A bad call
//     fails here and reaches the model as an ordinary tool error; nobody is asked.
//  2. The person is shown the change (the prompt payload is built from the prepared change, never
//     from the model's description of it) and the turn blocks until they answer, as with ask_user.
//     Approve runs execute; decline, dismiss or no answer in time returns a "not approved" result
//     and nothing runs.
//
// It fails closed: a turn nobody can answer (scheduled and webhook runs, relay-driven turns,
// sub-agents) is not offered these tools (buildTurnToolPolicy), and if one is called anyway the
// gate refuses before preparing anything. An approval-required tool runs only through this gate:
// dispatch refuses a plain handler registered under its name.
//
// A build can change which calls ask, for these tools and any other (decideToolApproval).

// pendingApproval is a prepared change waiting for the person.
type pendingApproval struct {
	// title says what will happen, in one line ("Create the personality “Ada”"); message adds
	// context. changes are the fields as they are now and as they will be.
	title   string
	message string
	changes []models.AgentPromptChange
	// execute makes the change once approved and returns the tool result. It gets the approval's
	// prompt id for the audit log, and should refuse when what it was about to change has moved
	// on since prepare (the person approved the change as shown, not a different one).
	execute func(ctx context.Context, approval approvalRecord) (string, error)
	// preApproved: the person has already allowed this exact change in their settings (a
	// connector set to let agents turn it on without asking), the change only adds to something
	// (update_mode / update_skill appends), or there is nothing to change, so execute runs
	// without a prompt. Its approvalRecord has no prompt id. A build may decide otherwise
	// (decideToolApproval).
	preApproved bool
	// nothingToDo: the call would change nothing, so decideToolApproval is not asked about it.
	nothingToDo bool
	// notApproved, when set, is what does not happen when the person declines or does not answer
	// ("the reply will not be posted to #general"), for a tool that acts rather than changes
	// something.
	notApproved string
	// unavailable, when set, is what the model reads instead of errApprovalUnavailable where nobody
	// can approve, so it can say what was refused and how to allow it.
	unavailable error
}

// unavailableErr is the error of a call that needs an approval nobody can give.
func (p *pendingApproval) unavailableErr() error {
	if p.unavailable != nil {
		return p.unavailable
	}
	return errApprovalUnavailable
}

// approvalRecord identifies the person's approval of a change.
type approvalRecord struct {
	promptID uuid.UUID
	// note is what the person wrote with their approval, passed back to the model.
	note string
}

// asked reports whether a person approved the change, rather than it running without a card.
func (r approvalRecord) asked() bool { return r.promptID != uuid.Nil }

// addTo tells the model, in a tool's result, that the person approved and what they wrote. A call
// that ran without a card says neither: "approved" is only there when they were asked, since false
// would read as a refusal (#666).
func (r approvalRecord) addTo(res map[string]any) {
	if r.asked() {
		res["approved"] = true
	}
	if r.note != "" {
		res["note"] = r.note
	}
}

// approvalGatedTool prepares a call of an approval-required tool (step 1 above).
type approvalGatedTool func(ctx context.Context, input []byte) (*pendingApproval, error)

// errApprovalUnavailable: an approval-required tool was called where nobody can approve it.
var errApprovalUnavailable = errors.New("this tool needs the user's approval, and nobody can approve it in this conversation right now; tell the user what you would change instead")

// extraApprovalGatedToolsForChat, when non-nil, lets a build contribute approval-required tools of
// its own (a tool it adds to the catalog through tools.AdditionalFunctionToolCatalog with
// RequiresApproval set). They run through the same gate as the built-in ones; a name the public
// tree already gates keeps its built-in implementation. Chain it like the other agent seams
// (external_tools_seam.go): keep the previous value and merge its result.
var extraApprovalGatedToolsForChat func(a *Agent, chatCtx *chatContext) map[string]approvalGatedTool

// approvalGatedTools are the approval-required tools this build implements, by name.
func (a *Agent) approvalGatedTools(chatCtx *chatContext) map[string]approvalGatedTool {
	gated := a.builtinApprovalGatedTools(chatCtx)
	if extraApprovalGatedToolsForChat != nil {
		// The seam may return nil (TestApprovalSeam_NilFromTheSeamLeavesTheBuiltins). Ranging over a
		// nil map is already a no-op; the explicit check just says so.
		if extra := extraApprovalGatedToolsForChat(a, chatCtx); extra != nil {
			for name, prepare := range extra {
				if _, builtin := gated[name]; !builtin && prepare != nil {
					gated[name] = prepare
				}
			}
		}
	}
	return gated
}

func (a *Agent) builtinApprovalGatedTools(chatCtx *chatContext) map[string]approvalGatedTool {
	gated := map[string]approvalGatedTool{
		agenttools.CreatePersonalityToolSpec.Name: func(ctx context.Context, input []byte) (*pendingApproval, error) {
			return a.prepareCreatePersonality(ctx, chatCtx, input)
		},
		agenttools.UpdatePersonalityToolSpec.Name: func(ctx context.Context, input []byte) (*pendingApproval, error) {
			return a.prepareUpdatePersonality(ctx, chatCtx, input)
		},
		agenttools.EnableConnectorsToolSpec.Name: func(ctx context.Context, input []byte) (*pendingApproval, error) {
			return a.prepareEnableConnectors(ctx, chatCtx, input)
		},
		agenttools.CreateModeToolSpec.Name: func(ctx context.Context, input []byte) (*pendingApproval, error) {
			return a.prepareCreateMode(ctx, chatCtx, input)
		},
		agenttools.UpdateModeToolSpec.Name: func(ctx context.Context, input []byte) (*pendingApproval, error) {
			return a.prepareUpdateMode(ctx, chatCtx, input)
		},
		agenttools.CreateSkillToolSpec.Name: func(ctx context.Context, input []byte) (*pendingApproval, error) {
			return a.prepareCreateSkill(ctx, chatCtx, input)
		},
		agenttools.UpdateSkillToolSpec.Name: func(ctx context.Context, input []byte) (*pendingApproval, error) {
			return a.prepareUpdateSkill(ctx, chatCtx, input)
		},
	}
	for name, tool := range relayPostTools {
		// A relay the operator left off has no tool in the catalog, and none here.
		if agenttools.ToolRequiresApproval(name) {
			gated[name] = func(ctx context.Context, input []byte) (*pendingApproval, error) {
				return a.prepareRelayPost(ctx, chatCtx, tool, input)
			}
		}
	}
	return gated
}

// preApprovableWithoutHuman are the approval-required tools a turn nobody can answer (a job, a
// webhook or relay run) may still call: their prepare is cheap, and a call the person has already
// allowed in their settings (pendingApproval.preApproved) runs; any other call is refused like the
// rest. enable_connectors: connectors set to let agents turn them on without asking. The post_to_*
// tools: only a post to another thread's sandboxed channel needs approval, and a channel can be set
// to let agents post without asking (relayPostNeedsApproval).
var preApprovableWithoutHuman = map[string]bool{
	agenttools.EnableConnectorsToolSpec.Name: true,
	discordPostToolName:                      true,
	slackPostToolName:                        true,
	buzzPostToolName:                         true,
}

// canAskPerson reports whether somebody is there to answer an approval card on this turn.
func (a *Agent) canAskPerson(chatCtx *chatContext) bool {
	return chatCtx.attended() && a.promptStore() != nil
}

// runApprovalGated runs one call of an approval-required tool through the gate.
func (a *Agent) runApprovalGated(ctx context.Context, chatCtx *chatContext, name string, prepare approvalGatedTool, input []byte) (string, error) {
	if chatCtx == nil || chatCtx.chat == nil {
		return "", errApprovalUnavailable
	}
	canAsk := a.canAskPerson(chatCtx)
	if !canAsk && !preApprovableWithoutHuman[name] {
		return "", errApprovalUnavailable
	}
	pending, err := prepare(ctx, input)
	if err != nil {
		return "", err
	}
	if !pending.nothingToDo {
		pending.preApproved = a.runsWithoutAsking(ctx, chatCtx, name, input, pending, canAsk)
	}
	return a.runPrepared(ctx, chatCtx, name, input, pending, canAsk)
}

// runPrepared runs a prepared call, first asking the person unless it is pre-approved.
func (a *Agent) runPrepared(ctx context.Context, chatCtx *chatContext, name string, input []byte, pending *pendingApproval, canAsk bool) (string, error) {
	if !pending.preApproved && !canAsk {
		return "", pending.unavailableErr()
	}
	end := approvalEndStopped
	ended := a.startApprovalWatch(ctx, chatCtx, name, input, pending)
	defer func() { ended(end) }()
	if pending.preApproved {
		end = approvalEndPreApproved
		a.logger.Info("tool approval skipped: pre-approved", zap.String("tool", name))
		return pending.execute(ctx, approvalRecord{})
	}
	payload := models.AgentPromptPayload{
		Kind:     models.AgentPromptKindApproval,
		Title:    pending.title,
		Message:  pending.message,
		ToolName: name,
		Changes:  pending.changes,
	}
	out, err := a.awaitPrompt(ctx, chatCtx, models.AgentPromptSourceToolApproval, toolUseIDFrom(ctx), payload)
	if errors.Is(err, errNoPromptTarget) {
		return "", pending.unavailableErr()
	}
	if err != nil {
		return "", err
	}
	approved := out.answered() && out.response.Action == models.AgentPromptAccept
	a.logger.Info("tool approval answered",
		zap.String("tool", name),
		zap.String("prompt_id", out.promptID.String()),
		zap.String("status", string(out.status)),
		zap.Bool("approved", approved))
	switch {
	case approved:
		end = approvalEndApproved
	case out.answered():
		end = approvalEndDeclined
	default:
		end = approvalEndNoAnswer
	}
	if !approved {
		return marshalToolJSON(notApprovedResult(name, pending.notApproved, out))
	}
	note := ""
	if out.response != nil {
		note = out.response.Note
	}
	return pending.execute(ctx, approvalRecord{promptID: out.promptID, note: note})
}

// notApprovedResult is what the model reads when the person did not approve: nothing ran, and it
// must not try again unasked. consequence is pendingApproval.notApproved.
func notApprovedResult(tool, consequence string, out promptOutcome) map[string]any {
	what, later := "nothing was changed", "what you wanted to change"
	if consequence != "" {
		what, later = consequence, "what you wanted to do"
	}
	res := map[string]any{"approved": false, "changed": false}
	if !out.answered() {
		res["status"] = "no_answer"
		res["instruction"] = fmt.Sprintf("The user did not approve this in time, so %s. "+
			"Do not call %s again for it. End your turn now with a short reply saying %s, so they can say yes later.", what, tool, later)
		return res
	}
	res["status"] = "declined"
	res["instruction"] = fmt.Sprintf("The user did not approve this, so %s. "+
		"Do not call %s again for it unless they ask you to; if their note says what they want instead, you may propose that.", what, tool)
	if out.response.Note != "" {
		res["note"] = out.response.Note
	}
	return res
}
