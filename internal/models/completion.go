package models

import (
	"errors"

	"github.com/google/uuid"
)

// A completion is one stateless model call made on an account's behalf: messages in, text out,
// with no chat, memory, tools or stored reply. It runs on a model the account may use, through
// the same provider paths a chat turn on that model takes, and is metered as the account's.
// internal/plugins hands it to plugins (plugins.Completer).

// Completion message roles.
const (
	CompletionRoleSystem    = "system"
	CompletionRoleUser      = "user"
	CompletionRoleAssistant = "assistant"
)

// Completion finish reasons, as OpenAI's Chat Completions API names them.
const (
	CompletionFinishStop          = "stop"
	CompletionFinishLength        = "length"
	CompletionFinishContentFilter = "content_filter"
)

// MaxCompletionStops is the most stop sequences a completion takes (OpenAI's limit).
const MaxCompletionStops = 4

// BackgroundCall is one call a plugin makes on an account's simple background model
// (UtilityRoleSimple): the cheap model the account chose for small decisions. The model is the
// account's choice, never the caller's (plugins.BackgroundCaller).
type BackgroundCall struct {
	// UserID is the account the call runs, and is metered, as.
	UserID uuid.UUID
	// Instructions and Input are the call's system instructions and its one user message.
	Instructions string
	Input        string
	// MaxOutputTokens caps the reply; zero leaves the API's default.
	MaxOutputTokens int64
	// Source names the caller for the meter, as plugins.UserTurn.Source does; empty means
	// "plugin".
	Source string
}

// CompletionMessage is one message of a completion's input.
type CompletionMessage struct {
	// Role is CompletionRoleSystem, CompletionRoleUser or CompletionRoleAssistant.
	Role string
	Text string
}

// CompletionRequest is one completion.
type CompletionRequest struct {
	// UserID is the account the call runs, and is metered, as.
	UserID uuid.UUID
	// ModelID is the model to call: one the account may use (the catalog, or a model on one of
	// the account's own provider connections). A model it may not use fails with the agent's
	// ErrTurnModelUnavailable.
	ModelID uuid.UUID
	// Messages are the input, in order. System messages are joined into the API's system
	// instructions, in order; the others form the conversation, which must end with a user
	// message.
	Messages []CompletionMessage
	// MaxOutputTokens caps the reply; zero leaves the API's default.
	MaxOutputTokens int64
	// JSONObject asks for the reply to be a single JSON object. Where the API has no such mode
	// (Anthropic's Messages API), the model is told so in the instructions instead.
	JSONObject bool
	// Stop sequences end the reply where it would first produce one (not included). At most
	// MaxCompletionStops. Where the API takes none (OpenAI's Responses API), the reply is cut
	// at the first one after it arrives.
	Stop []string
	// Source names the caller for the meter, as plugins.UserTurn.Source does; empty means
	// "plugin".
	Source string
}

// ErrInvalidCompletionRequest is a completion request that breaks CompletionRequest's rules.
var ErrInvalidCompletionRequest = errors.New("invalid completion request")

// Validate reports a request that cannot be sent as it is.
func (r CompletionRequest) Validate() error {
	invalid := func(msg string) error { return errors.Join(ErrInvalidCompletionRequest, errors.New(msg)) }
	switch {
	case r.UserID == uuid.Nil:
		return invalid("user id is required")
	case r.ModelID == uuid.Nil:
		return invalid("model id is required")
	case r.MaxOutputTokens < 0:
		return invalid("max output tokens must not be negative")
	case len(r.Stop) > MaxCompletionStops:
		return invalid("too many stop sequences")
	}
	for _, s := range r.Stop {
		if s == "" {
			return invalid("a stop sequence is empty")
		}
	}
	last := ""
	for _, m := range r.Messages {
		switch m.Role {
		case CompletionRoleSystem:
			continue
		case CompletionRoleUser, CompletionRoleAssistant:
			last = m.Role
		default:
			return invalid("unknown message role " + m.Role)
		}
	}
	if last != CompletionRoleUser {
		return invalid("the last non-system message must be the user's")
	}
	return nil
}

// Completion is a completion's reply.
type Completion struct {
	Text string
	// Model is the model's name, as the account sees it.
	Model string
	// FinishReason is CompletionFinishStop, CompletionFinishLength or
	// CompletionFinishContentFilter.
	FinishReason string
	// Token usage as the provider reported it. InputTokens includes CachedInputTokens;
	// OutputTokens includes ReasoningTokens where the provider reports them apart.
	InputTokens       int64
	CachedInputTokens int64
	CacheWriteTokens  int64
	OutputTokens      int64
	ReasoningTokens   int64
}
