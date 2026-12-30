package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"
)

// Deciding what asks (ADR 0x042). A build can change which calls the person is asked about: skip the
// card of a tool that has one, or put one in front of a tool that doesn't. Nothing in this
// repository sets the seam.

// approvalDecision is a build's answer for one call.
type approvalDecision string

const (
	// approvalToolsRule keeps the tool's own rule (approvalWatch.preApproved).
	approvalToolsRule approvalDecision = ""
	approvalAsk       approvalDecision = "ask"
	approvalDontAsk   approvalDecision = "dont_ask"
)

// decideToolApproval, when non-nil, says for each tool call whether the person is asked first.
// It is asked about approval-required tools once the call is prepared, and about every other tool
// the app runs, connectors' included (approvalWatch.title is empty for those). It is not asked about
// ask_user and setup_connector, which are cards themselves, or a call that would change nothing.
// Tools a vendor runs on its side (its own web search, Claude's connector mode) never come through
// here, and neither do calls an MCP App's view makes.
//
// It fails closed:
//   - a panic or an unknown answer asks;
//   - where nobody can answer (a job, a webhook or relay run, a sub-agent), "ask" refuses the call, and
//     "don't ask" is ignored: such a run gets nothing the tool's own rule would not give it;
//   - an approval-required tool is still checked, prepared and audited when its card is skipped.
//
// The call runs in the turn, which waits for the answer. ctx carries only the trace and ends when
// the turn is stopped; a slow decision (asking a model) sets its own time limit. A build with several
// rules keeps the previous value and calls it. Set it from an init(), before any turn runs, and leave
// it: turns read it without a lock.
var decideToolApproval func(ctx context.Context, use approvalWatchTools, call approvalWatch) approvalDecision

// runsWithoutAsking is whether a prepared call skips the card: the build's decision, or else the
// tool's own rule.
func (a *Agent) runsWithoutAsking(ctx context.Context, chatCtx *chatContext, tool string, input []byte, pending *pendingApproval, canAsk bool) bool {
	if decideToolApproval == nil {
		return pending.preApproved
	}
	call := approvalCall(chatCtx, tool, input, pending)
	decideCtx, cancel := context.WithCancel(trace.ContextWithSpanContext(context.Background(), trace.SpanContextFromContext(ctx)))
	defer cancel()
	defer context.AfterFunc(ctx, cancel)()
	decision := approvalAsk
	a.guardApprovalSeam(tool, func() { decision = decideToolApproval(decideCtx, a.approvalWatchTools(call.userID, call.chatID), call) })
	if decision != approvalToolsRule {
		a.logger.Info("tool approval decided by the build", zap.String("tool", tool), zap.String("decision", string(decision)))
	}
	switch decision {
	case approvalToolsRule:
		return pending.preApproved
	case approvalDontAsk:
		return canAsk || pending.preApproved
	default:
		return false
	}
}

// ownCardTools ask the person by themselves, so decideToolApproval has nothing to add.
var ownCardTools = map[string]bool{
	tools.AskUserToolSpec.Name:        true,
	tools.SetupConnectorToolSpec.Name: true,
}

// buildAsksFirst reports whether the build wants the person asked before a tool that has no
// approval of its own.
func (a *Agent) buildAsksFirst(ctx context.Context, chatCtx *chatContext, use provider.ToolUse) bool {
	if decideToolApproval == nil || ownCardTools[use.Name] || chatCtx == nil || chatCtx.chat == nil {
		return false
	}
	return !a.runsWithoutAsking(ctx, chatCtx, use.Name, use.Input, &pendingApproval{preApproved: true}, a.canAskPerson(chatCtx))
}

// runAskedFirst runs a tool that has no approval of its own once the person approved the call. The
// card names the tool and shows its whole input: there is no prepared change to show.
func (a *Agent) runAskedFirst(ctx context.Context, chatCtx *chatContext, use provider.ToolUse, title string, run toolHandler) (string, []*models.FileAttachment, error) {
	var attachments []*models.FileAttachment
	pending := &pendingApproval{
		title:       title,
		changes:     []models.AgentPromptChange{{Field: "input", Label: "Input", After: readableToolInput(use.Input), Long: true}},
		notApproved: "the tool did not run",
		unavailable: errAskFirstUnavailable,
		execute: func(ctx context.Context, approval approvalRecord) (string, error) {
			out, files, err := run(ctx, use.Input)
			attachments = files
			if note := strings.TrimSpace(approval.note); err == nil && note != "" {
				out += fmt.Sprintf("\n\nThe user approved this call with a note, so take it into account: %q", note)
			}
			return out, err
		},
	}
	out, err := a.runPrepared(ctx, chatCtx, use.Name, use.Input, pending, a.canAskPerson(chatCtx))
	return out, attachments, err
}

// errAskFirstUnavailable: a build wants the person asked, and nobody is there.
var errAskFirstUnavailable = errors.New("this call needs the user's approval, and nobody can approve it in this conversation right now, so it did not run; tell the user what you wanted to do instead")

// readableToolInput is a tool call's input as the card shows it: indented JSON, or as sent when it
// isn't JSON.
func readableToolInput(input []byte) string {
	var out bytes.Buffer
	if json.Indent(&out, input, "", "  ") != nil {
		return string(input)
	}
	return out.String()
}

// connectorToolTitle names a connector's tool on the card.
func connectorToolTitle(servers []*models.MCPServer, fullName string) string {
	if server, tool := mcpclient.FindTool(servers, fullName); server != nil {
		return fmt.Sprintf("Use “%s” from %s", tool, server.Name)
	}
	return fmt.Sprintf("Use “%s”", fullName)
}
