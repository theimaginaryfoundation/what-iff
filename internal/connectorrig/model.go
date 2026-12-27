package connectorrig

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// Model is the language model behind the persona: an OpenAI-compatible Chat Completions server the
// scenario scripts. A turn is matched by words of the message it answers (On); of several that
// match, the script added last speaks, since a message may quote what was said before it. One nothing
// matches is answered with DefaultReply.
type Model struct {
	t      testing.TB
	srv    *httptest.Server
	closed chan struct{}

	mu    sync.Mutex
	rules []*Turn
	asked []ModelRequest
}

// DefaultReply is what the model answers when the scenario scripted nothing.
const DefaultReply = "Hello from the persona."

// Turn is the model's script for the turns whose message contains some words: one step per call,
// the last one repeated.
type Turn struct {
	model *Model
	words string
	steps []step
	next  int
}

type step struct {
	text   string
	tool   string
	args   string
	status int
	hold   *Hold
}

// Hold keeps the model thinking until Release. Reached is closed once a turn waits there.
type Hold struct {
	Reached  chan struct{}
	released chan struct{}
	reach    sync.Once
	release  sync.Once
}

// Release lets the turn go on.
func (h *Hold) Release() { h.release.Do(func() { close(h.released) }) }

// ModelRequest is a call the server made to the model.
type ModelRequest struct {
	Model    string         `json:"model"`
	Messages []ModelMessage `json:"messages"`
	Tools    []struct {
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	} `json:"tools"`
}

// ModelMessage is one message of a call. Content is a string or a list of parts, as the API allows.
type ModelMessage struct {
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content"`
	ToolCallID string          `json:"tool_call_id"`
	ToolCalls  []struct {
		ID string `json:"id"`
	} `json:"tool_calls"`
}

// Text is the message's text, whichever way it was sent.
func (m ModelMessage) Text() string {
	var s string
	if json.Unmarshal(m.Content, &s) == nil {
		return s
	}
	var parts []struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(m.Content, &parts)
	var out []string
	for _, p := range parts {
		out = append(out, p.Text)
	}
	return strings.Join(out, "\n")
}

// Prompt is the message the turn answers: the last one from the user.
func (r ModelRequest) Prompt() string {
	for i := len(r.Messages) - 1; i >= 0; i-- {
		if r.Messages[i].Role == "user" {
			return r.Messages[i].Text()
		}
	}
	return ""
}

// Text is everything the call says to the model.
func (r ModelRequest) Text() string {
	var out []string
	for _, m := range r.Messages {
		out = append(out, m.Text())
	}
	return strings.Join(out, "\n")
}

// ToolNames are the tools the call offers.
func (r ModelRequest) ToolNames() []string {
	var out []string
	for _, t := range r.Tools {
		out = append(out, t.Function.Name)
	}
	return out
}

func newModel(t testing.TB) *Model {
	m := &Model{t: t, closed: make(chan struct{})}
	m.srv = httptest.NewServer(http.HandlerFunc(m.serve))
	t.Cleanup(func() {
		close(m.closed)
		m.srv.Close()
	})
	return m
}

func (m *Model) url() string { return m.srv.URL + "/v1" }

// On scripts the turns whose message contains words.
func (m *Model) On(words string) *Turn {
	m.mu.Lock()
	defer m.mu.Unlock()
	turn := &Turn{model: m, words: words}
	m.rules = append(m.rules, turn)
	return turn
}

// then adds a step. The server may be asking the model meanwhile.
func (t *Turn) then(s step) *Turn {
	t.model.mu.Lock()
	defer t.model.mu.Unlock()
	t.steps = append(t.steps, s)
	return t
}

// Say answers with text.
func (t *Turn) Say(text string) *Turn { return t.then(step{text: text}) }

// Use calls a tool with JSON arguments.
func (t *Turn) Use(tool, args string) *Turn { return t.then(step{tool: tool, args: args}) }

// Fail refuses the call, as a provider refuses a bad request: it is not worth a retry, so the turn
// fails.
func (t *Turn) Fail() *Turn { return t.then(step{status: http.StatusBadRequest}) }

// Wait answers with text once the returned Hold is released.
func (t *Turn) Wait(text string) *Hold {
	h := &Hold{Reached: make(chan struct{}), released: make(chan struct{})}
	t.then(step{text: text, hold: h})
	return h
}

// Asked are the calls the server made so far.
func (m *Model) Asked() []ModelRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]ModelRequest(nil), m.asked...)
}

// Prompts are the messages the turns so far answered, one per turn (a tool-using turn asks more
// than once).
func (m *Model) Prompts() []string {
	var out []string
	for _, r := range m.Asked() {
		if last := r.Messages[len(r.Messages)-1]; last.Role != "tool" {
			out = append(out, r.Prompt())
		}
	}
	return out
}

func (m *Model) serve(w http.ResponseWriter, r *http.Request) {
	var req ModelRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || r.URL.Path != "/v1/chat/completions" {
		m.refuse(w, fmt.Sprintf("unexpected request %s %s: %v", r.Method, r.URL.Path, err))
		return
	}
	if why := invalidConversation(req); why != "" {
		m.t.Errorf("the model was sent a conversation a provider refuses: %s", why)
		m.refuse(w, why)
		return
	}
	s := m.step(req)
	if s.hold != nil {
		s.hold.reach.Do(func() { close(s.hold.Reached) })
		select {
		case <-s.hold.released:
		case <-m.closed:
			return
		case <-r.Context().Done():
			return
		}
	}
	if s.status != 0 {
		m.refuse(w, "the rig refused this turn")
		return
	}
	if s.tool != "" && !slices.Contains(req.ToolNames(), s.tool) {
		m.t.Errorf("the scenario has the model call %s, which this turn does not offer (it offers %v)", s.tool, req.ToolNames())
	}
	message := map[string]any{"role": "assistant", "content": s.text}
	finish := "stop"
	if s.tool != "" {
		finish = "tool_calls"
		message["content"] = nil
		message["tool_calls"] = []any{map[string]any{
			"id": fmt.Sprintf("call_%d", len(req.Messages)), "type": "function",
			"function": map[string]any{"name": s.tool, "arguments": s.args},
		}}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"id": "chatcmpl-rig", "object": "chat.completion", "created": time.Now().Unix(), "model": req.Model,
		"choices": []any{map[string]any{"index": 0, "finish_reason": finish, "message": message}},
		"usage":   map[string]any{"prompt_tokens": 10, "completion_tokens": 10, "total_tokens": 20},
	})
}

func (m *Model) refuse(w http.ResponseWriter, why string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": why, "type": "invalid_request_error"}})
}

// step records the call and picks the script's next step for it.
func (m *Model) step(req ModelRequest) step {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.asked = append(m.asked, req)
	prompt := req.Prompt()
	for _, turn := range slices.Backward(m.rules) {
		if len(turn.steps) == 0 || !strings.Contains(prompt, turn.words) {
			continue
		}
		s := turn.steps[min(turn.next, len(turn.steps)-1)]
		turn.next++
		return s
	}
	return step{text: DefaultReply}
}

// invalidConversation says why a provider would refuse req ("" when it would not): every tool
// result must answer a call of the assistant message before it, and every call must be answered.
func invalidConversation(req ModelRequest) string {
	if req.Model == "" || len(req.Messages) == 0 {
		return "a model and messages are required"
	}
	open := map[string]bool{}
	for i, msg := range req.Messages {
		if msg.Role == "tool" {
			if !open[msg.ToolCallID] {
				return fmt.Sprintf("messages[%d]: tool result for %q, which nothing called", i, msg.ToolCallID)
			}
			delete(open, msg.ToolCallID)
			continue
		}
		if len(open) > 0 {
			return fmt.Sprintf("messages[%d]: a tool call before it has no result", i)
		}
		for _, c := range msg.ToolCalls {
			open[c.ID] = true
		}
	}
	if len(open) > 0 {
		return "the last tool call has no result"
	}
	return ""
}
