package agent

import (
	"bytes"
	"context"
	"slices"

	"github.com/google/uuid"
	"github.com/openai/openai-go/v3/responses"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"
)

// Watching approvals (ADR 0x042). A build can look at each call that reaches the approval gate,
// next to what the person decides, for instance to try out an automatic review before it is allowed
// to affect anything. Nothing in this repository sets the seam.

// approvalWatch is one prepared call, as the gate is about to ask about it or run it, with what a
// watcher or decideToolApproval may need from its turn. It is a copy: nothing in it reaches the running turn.
type approvalWatch struct {
	tool  string
	input []byte
	// title is the gate's own line about the change, not the model's description of it.
	title string
	// preApproved: it runs without asking. For decideToolApproval this is the tool's own rule; a
	// watcher sees what was decided.
	preApproved bool

	userID uuid.UUID
	chatID uuid.UUID
	// messageID and request are the message the turn answers; followUps are what the person sent
	// while it ran.
	messageID uuid.UUID
	request   string
	followUps []string
	// canAsk: a person is there to answer.
	canAsk bool
	// ownConnection: the turn's model is reached through a provider connection, not the
	// deployment's own key.
	ownConnection bool
	// toolReads are the turn's latest tool results, oldest first.
	toolReads []toolRead
}

// approvalWatchTools is what a watcher or decideToolApproval may use to look into a call. It gets these instead of the
// Agent, through which it could reach what the gate itself runs on.
type approvalWatchTools struct {
	logger *zap.Logger
	// askOpenAI sends one request on the deployment's key. Nil when the deployment has no OpenAI
	// (or runs on a mock or local model).
	askOpenAI func(ctx context.Context, params responses.ResponseNewParams) (*responses.Response, error)
	// recentMessages returns up to n messages of the call's chat, newest first. Nil without a store.
	recentMessages func(ctx context.Context, n int) ([]*models.ChatMessage, error)
}

// approvalEnd is how a watched call ended.
type approvalEnd string

const (
	approvalEndPreApproved approvalEnd = "pre_approved"
	approvalEndApproved    approvalEnd = "approved"
	approvalEndDeclined    approvalEnd = "declined"
	approvalEndNoAnswer    approvalEnd = "no_answer"
	// approvalEndStopped: the turn ended, or the question could not be shown.
	approvalEndStopped approvalEnd = "stopped"
)

// watchToolApproval, when non-nil, is told of each call before the person is asked, and the function
// it returns (which may be nil) is called once with how the call ended. It can only watch: it gets a
// copy of the call and its turn, its answer is not read, and a panic in it is logged and ignored.
//
// ctx is not the turn's, which leads to the running turn (turnChatContextFrom): it carries only the
// trace, and it doesn't end with the turn, so a watcher sets its own time limit.
//
// Both run on the turn's goroutine, so they must return at once. Set it from an init(), before any
// turn runs, and leave it: turns read it without a lock.
var watchToolApproval func(ctx context.Context, use approvalWatchTools, call approvalWatch) func(approvalEnd)

// startApprovalWatch tells the seam about a call and returns the function that reports its end.
func (a *Agent) startApprovalWatch(ctx context.Context, chatCtx *chatContext, tool string, input []byte, pending *pendingApproval) func(approvalEnd) {
	if watchToolApproval == nil {
		return func(approvalEnd) {}
	}
	call := approvalCall(chatCtx, tool, input, pending)
	use := a.approvalWatchTools(call.userID, call.chatID)
	watchCtx := trace.ContextWithSpanContext(context.Background(), trace.SpanContextFromContext(ctx))
	var ended func(approvalEnd)
	a.guardApprovalSeam(tool, func() { ended = watchToolApproval(watchCtx, use, call) })
	return func(end approvalEnd) {
		if ended != nil {
			a.guardApprovalSeam(tool, func() { ended(end) })
		}
	}
}

// approvalCall copies a prepared call and its turn for the seams.
func approvalCall(chatCtx *chatContext, tool string, input []byte, pending *pendingApproval) approvalWatch {
	return approvalWatch{
		tool:          tool,
		input:         bytes.Clone(input),
		title:         pending.title,
		preApproved:   pending.preApproved,
		userID:        chatCtx.userID,
		chatID:        chatCtx.chat.ID,
		messageID:     chatCtx.triggerMessageID,
		request:       chatCtx.triggerText,
		followUps:     slices.Clone(chatCtx.steerNotes),
		canAsk:        chatCtx.promptJob != nil,
		ownConnection: chatCtx.connection != nil,
		toolReads:     slices.Clone(chatCtx.toolReads),
	}
}

func (a *Agent) approvalWatchTools(userID, chatID uuid.UUID) approvalWatchTools {
	use := approvalWatchTools{logger: a.logger}
	if a.OpenAIProvider != nil && !a.nonVendorLLM() {
		use.askOpenAI = a.OpenAIProvider.CallWithRetry
	}
	if ds := a.ds; ds != nil {
		use.recentMessages = func(ctx context.Context, n int) ([]*models.ChatMessage, error) {
			page, err := ds.ListChatMessages(ctx, userID, chatID, 1, n, models.ChatMessageFilters{SkipTotal: true})
			if err != nil {
				return nil, err
			}
			var msgs []*models.ChatMessage
			for _, row := range page.Results {
				if m, ok := row.(*models.ChatMessage); ok {
					msgs = append(msgs, m)
				}
			}
			return msgs, nil
		}
	}
	return use
}

// guardApprovalSeam runs a build's seam function, logging a panic instead of passing it on.
func (a *Agent) guardApprovalSeam(tool string, f func()) {
	defer func() {
		if r := recover(); r != nil {
			a.logger.Error("approval seam panicked", zap.String("tool", tool), zap.Any("panic", r))
		}
	}()
	f()
}

// toolRead is what one tool call of this turn gave the model.
type toolRead struct {
	tool string
	text string
}

const (
	maxToolReads     = 8
	maxToolReadRunes = 4000
)

// rememberToolRead keeps the turn's latest tool results, shortened, for watchToolApproval and
// decideToolApproval. With neither set it keeps nothing.
func (c *chatContext) rememberToolRead(tool, text string) {
	if c == nil || (watchToolApproval == nil && decideToolApproval == nil) || text == "" {
		return
	}
	if r := []rune(text); len(r) > maxToolReadRunes {
		text = string(r[:maxToolReadRunes])
	}
	c.toolReads = append(c.toolReads, toolRead{tool: tool, text: text})
	if n := len(c.toolReads); n > maxToolReads {
		c.toolReads = c.toolReads[n-maxToolReads:]
	}
}
