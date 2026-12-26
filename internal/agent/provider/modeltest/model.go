// Package modeltest plays the model vendors' APIs for tests: OpenAI's Responses API, Anthropic's
// Messages API, and Chat Completions as Google and the others serve it. A test scripts what the
// model says, one step per request, and reads the requests it was sent.
//
// It is as strict as the documentation says the vendors are: a request one of them would refuse is
// refused, and listed in Model.Refused.
package modeltest

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
)

// Vendor is one of the APIs a chat model is reached through. A connector has to work the same
// through each.
type Vendor struct {
	Name     string // the tests' name for it
	Provider string // the model row's provider
	Model    string
	Host     string // where the real API is
	// MaxToolName is the longest tool name the API takes.
	MaxToolName int
	// NeedsItems is whether the API refuses a list parameter that does not say what it holds.
	NeedsItems bool
}

// The APIs a chat turn can go through.
var (
	OpenAI = Vendor{"OpenAI Responses", "openai", "gpt-5.1", "api.openai.com", 64, true}
	Claude = Vendor{"Claude", "anthropic", "claude-sonnet-4-5", "api.anthropic.com", 128, false}
	Gemini = Vendor{"Gemini", "google", "gemini-2.5-pro", "generativelanguage.googleapis.com", 64, true}
	// Mistral stands for every provider reached through plain Chat Completions.
	Mistral = Vendor{"Chat Completions", "mistral", "mistral-large-latest", "api.mistral.ai", 64, false}

	// Vendors is one of each.
	Vendors = []Vendor{OpenAI, Claude, Gemini, Mistral}
)

// Round is one request the model received, in the same shape whichever API carried it.
type Round struct {
	// Vendor is the name of the API that carried it.
	Vendor string
	// Tools are the tools the request offered.
	Tools []OfferedTool
	// Results are the results of the calls the model made in the round before.
	Results []ShownResult
	// Body is the raw request.
	Body string
}

// OfferedTool is a tool a request offered.
type OfferedTool struct {
	Name, Description string
	Schema            map[string]any
}

// ShownResult is a tool result a request carried.
type ShownResult struct {
	CallID, Text string
	IsError      bool
}

// Offers reports whether the request offered the tool.
func (r Round) Offers(name string) bool {
	_, ok := r.Tool(name)
	return ok
}

// Tool returns the tool the request offered under name.
func (r Round) Tool(name string) (OfferedTool, bool) {
	for _, t := range r.Tools {
		if t.Name == name {
			return t, true
		}
	}
	return OfferedTool{}, false
}

// Answer is what the model says in one round: calls, or text that ends the turn.
type Answer struct {
	Text  string
	Calls []Call
	// InputTokens is the context size the API reports for the round; zero reports a small one.
	InputTokens int
	// Status, when set, refuses the round with this HTTP status, and Problem is the error's message.
	Status  int
	Problem string
}

// Call is one tool call the model makes. Model fills in its ID.
type Call struct {
	ID, Name string
	Args     string
}

// Step is one scripted round. It sees the request, so it can assert on it.
type Step func(Round) Answer

// Model plays every vendor's API from one script. It refuses requests the real API would refuse
// (a tool call left without a result, a schema that points nowhere, a tool name too long), since
// one such tool fails the person's whole turn.
type Model struct {
	t   testing.TB
	url string
	// Background, when set, answers the requests made to BackgroundModel, which is what the app's
	// own calls (memory, scratchpad, titles) run on when a test configures it. They are kept apart
	// from the script: they come in any order beside a turn.
	Background func(Round) Answer

	mu       sync.Mutex
	script   []Step
	rounds   []Round
	refusals []string
	// openCalls are the calls each Responses API response made, which the next request must answer.
	openCalls map[string][]string
	// made counts the ids given out so far, so a script gives the same ones on every run.
	made map[string]int
	// background are the requests made to BackgroundModel.
	background []Round
}

// BackgroundModel is the model Model.Background answers for, on the OpenAI Responses API.
const BackgroundModel = "background-model"

// NewModel starts the fake. It is closed with the test.
func NewModel(t testing.TB) *Model {
	t.Helper()
	m := &Model{t: t, openCalls: map[string][]string{}, made: map[string]int{}}
	srv := httptest.NewServer(http.HandlerFunc(m.serve))
	t.Cleanup(srv.Close)
	m.url = srv.URL
	return m
}

// Client sends every provider request to the fake, keeping the host it was meant for.
func (m *Model) Client() *http.Client {
	return &http.Client{Transport: toFake{addr: strings.TrimPrefix(m.url, "http://")}}
}

type toFake struct{ addr string }

const meantForHeader = "X-Meant-For"

func (f toFake) RoundTrip(req *http.Request) (*http.Response, error) {
	out := req.Clone(req.Context())
	out.Header.Set(meantForHeader, req.URL.Hostname())
	out.URL.Scheme, out.URL.Host, out.Host = "http", f.addr, f.addr
	return http.DefaultTransport.RoundTrip(out)
}

// Play sets the script for the rounds to come, and forgets the earlier rounds.
func (m *Model) Play(script []Step) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.script, m.rounds = script, nil
}

// Received returns the rounds of the current script so far, and how many steps are left.
func (m *Model) Received() (rounds []Round, left int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Round(nil), m.rounds...), len(m.script)
}

// ReceivedInBackground returns the requests made to BackgroundModel so far.
func (m *Model) ReceivedInBackground() []Round {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Round(nil), m.background...)
}

// Refused returns why the fake refused requests, which a real API would have refused too. Refusals
// a script asked for (Answer.Status) are not among them.
func (m *Model) Refused() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.refusals...)
}

func (m *Model) serve(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	host := r.Header.Get(meantForHeader)
	if strings.HasSuffix(r.URL.Path, "/embeddings") {
		embeddings(w, raw)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/images/generations") {
		writeJSON(w, map[string]any{"created": 1, "data": []map[string]any{{"b64_json": base64.StdEncoding.EncodeToString(picture())}}})
		return
	}
	for _, v := range Vendors {
		if v.Host == host {
			m.chat(w, v, raw)
			return
		}
	}
	m.t.Errorf("unexpected provider request to %s%s", host, r.URL.Path)
	refuse(w, http.StatusNotFound, "not served by the rig")
}

// refuse answers with an error of the shape the vendors use.
func refuse(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"type": "error", "error": map[string]any{"type": "invalid_request_error", "message": message}})
}

func (m *Model) chat(w http.ResponseWriter, v Vendor, raw []byte) {
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		refuse(w, http.StatusBadRequest, "bad json")
		return
	}
	api := apis[v.Name]
	rd, problem := api.read(m, body)
	if problem == "" {
		problem = checkTools(v, rd.Tools)
	}
	rd.Vendor, rd.Body = v.Name, string(raw)
	stream, _ := body["stream"].(bool)
	if m.Background != nil && body["model"] == BackgroundModel && problem == "" {
		m.mu.Lock()
		m.background = append(m.background, rd)
		m.mu.Unlock()
		m.write(w, v, m.Background(rd), stream)
		return
	}
	m.mu.Lock()
	if problem != "" {
		m.refusals = append(m.refusals, v.Name+": "+problem)
		m.mu.Unlock()
		refuse(w, http.StatusBadRequest, problem)
		return
	}
	m.rounds = append(m.rounds, rd)
	if len(m.script) == 0 {
		m.mu.Unlock()
		m.t.Errorf("the model was called again after its script ended")
		refuse(w, http.StatusBadRequest, "script ended")
		return
	}
	next := m.script[0]
	m.script = m.script[1:]
	m.mu.Unlock()

	m.write(w, v, next(rd), stream)
}

// write sends the answer in v's format, giving its calls their ids.
func (m *Model) write(w http.ResponseWriter, v Vendor, ans Answer, stream bool) {
	if ans.Status != 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(ans.Status)
		_ = json.NewEncoder(w).Encode(map[string]any{"type": "error", "error": map[string]any{"type": "api_error", "message": ans.Problem}})
		return
	}
	for i := range ans.Calls {
		ans.Calls[i].ID = m.newID("call")
	}
	apis[v.Name].write(m, w, ans, stream)
}

func (m *Model) newID(kind string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.made[kind]++
	return fmt.Sprintf("%s_%032d", kind, m.made[kind])
}

// inputTokens is what the APIs report for the round.
func (a Answer) inputTokens() int {
	if a.InputTokens == 0 {
		return 5
	}
	return a.InputTokens
}

// Says ends the turn with text.
func Says(text string) Step {
	return func(Round) Answer { return Answer{Text: text} }
}

// Uses makes one tool call.
func Uses(name string, args map[string]any) Step { return UsesEach(NewCall(name, args)) }

// UsesEach makes several tool calls in one answer.
func UsesEach(made ...Call) Step {
	return func(Round) Answer { return Answer{Calls: slices.Clone(made)} }
}

// Fails refuses the round with an HTTP status, as the API would.
func Fails(status int, problem string) Step {
	return func(Round) Answer { return Answer{Status: status, Problem: problem} }
}

// NewCall is a call of the named tool.
func NewCall(name string, args map[string]any) Call {
	if args == nil {
		args = map[string]any{}
	}
	raw, _ := json.Marshal(args)
	return Call{Name: name, Args: string(raw)}
}

// checkTools refuses a tool list the vendor would refuse.
func checkTools(v Vendor, tools []OfferedTool) string {
	names := map[string]bool{}
	for _, t := range tools {
		if !toolName.MatchString(t.Name) || len(t.Name) > v.MaxToolName {
			return fmt.Sprintf("tool name %q must match ^[a-zA-Z0-9_-]{1,%d}$", t.Name, v.MaxToolName)
		}
		if names[t.Name] {
			return fmt.Sprintf("tool names must be unique: %q", t.Name)
		}
		names[t.Name] = true
		if ref := danglingRef(t.Schema, t.Schema); ref != "" {
			return fmt.Sprintf("invalid schema for %q: reference %s not found", t.Name, ref)
		}
		if v.NeedsItems && hasListWithoutItems(t.Schema) {
			return fmt.Sprintf("invalid schema for %q: array schema missing items", t.Name)
		}
	}
	return ""
}

var toolName = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// danglingRef returns a $ref in v that root does not define, or "".
func danglingRef(root map[string]any, v any) string {
	switch val := v.(type) {
	case map[string]any:
		if ref, ok := val["$ref"].(string); ok {
			var cur any = root
			for _, part := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
				next, _ := cur.(map[string]any)
				cur = next[part]
			}
			if cur == nil {
				return ref
			}
		}
		for _, inner := range val {
			if ref := danglingRef(root, inner); ref != "" {
				return ref
			}
		}
	case []any:
		for _, inner := range val {
			if ref := danglingRef(root, inner); ref != "" {
				return ref
			}
		}
	}
	return ""
}

// hasListWithoutItems reports whether v, or a schema inside it, is a list with no "items".
func hasListWithoutItems(v any) bool {
	switch val := v.(type) {
	case map[string]any:
		types, _ := val["type"].([]any)
		if (val["type"] == "array" || slices.Contains(types, any("array"))) && val["items"] == nil {
			return true
		}
		for _, inner := range val {
			if hasListWithoutItems(inner) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(val, hasListWithoutItems)
	}
	return false
}

// picture is a small PNG.
func picture() []byte {
	var b bytes.Buffer
	_ = png.Encode(&b, image.NewGray(image.Rect(0, 0, 8, 8)))
	return b.Bytes()
}

func embeddings(w http.ResponseWriter, raw []byte) {
	var body struct {
		Input any `json:"input"`
	}
	_ = json.Unmarshal(raw, &body)
	n := 1
	if many, ok := body.Input.([]any); ok {
		n = len(many)
	}
	data := make([]map[string]any, n)
	for i := range data {
		data[i] = map[string]any{"object": "embedding", "index": i, "embedding": make([]float64, 1536)}
	}
	writeJSON(w, map[string]any{"object": "list", "data": data, "model": "text-embedding-3-small", "usage": map[string]any{"prompt_tokens": 1, "total_tokens": 1}})
}

func writeJSON(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}

// events writes server-sent events. A name is only written where the API names its events.
func events(w http.ResponseWriter, named bool, bodies ...map[string]any) {
	w.Header().Set("Content-Type", "text/event-stream")
	var out bytes.Buffer
	for _, b := range bodies {
		raw, _ := json.Marshal(b)
		if named {
			fmt.Fprintf(&out, "event: %s\n", b["type"])
		}
		fmt.Fprintf(&out, "data: %s\n\n", raw)
	}
	_, _ = w.Write(out.Bytes())
}
