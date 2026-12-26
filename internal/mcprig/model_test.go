package mcprig

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
)

// vendor is one of the APIs a chat model is reached through. A connector has to work the same
// through each.
type vendor struct {
	name     string // the test's name for it
	provider string // the model row's provider
	model    string
	host     string // where the real API is
	// maxToolName is the longest tool name the API takes.
	maxToolName int
	// needsItems is whether the API refuses a list parameter that does not say what it holds.
	needsItems bool
}

var (
	openAI = vendor{"OpenAI Responses", "openai", "gpt-5.1", "api.openai.com", 64, true}
	claude = vendor{"Claude", "anthropic", "claude-sonnet-4-5", "api.anthropic.com", 128, false}
	gemini = vendor{"Gemini", "google", "gemini-2.5-pro", "generativelanguage.googleapis.com", 64, true}
	// Mistral stands for every provider reached through plain Chat Completions.
	mistral = vendor{"Chat Completions", "mistral", "mistral-large-latest", "api.mistral.ai", 64, false}

	vendors = []vendor{openAI, claude, gemini, mistral}
)

// round is one request the model received, in the same shape whichever API carried it.
type round struct {
	// Vendor is the name of the API that carried it.
	Vendor string
	// Tools are the tools the request offered.
	Tools []offeredTool
	// Results are the results of the calls the model made in the round before.
	Results []shownResult
	// Body is the raw request.
	Body string
}

type offeredTool struct {
	Name, Description string
	Schema            map[string]any
}

type shownResult struct {
	CallID, Text string
	IsError      bool
}

func (r round) offers(name string) bool {
	_, ok := r.tool(name)
	return ok
}

func (r round) tool(name string) (offeredTool, bool) {
	for _, t := range r.Tools {
		if t.Name == name {
			return t, true
		}
	}
	return offeredTool{}, false
}

// answer is what the model says in one round: calls, or text that ends the turn.
type answer struct {
	text  string
	calls []modelCall
}

type modelCall struct {
	id, name string
	args     string
}

// step is one scripted round. It sees the request, so it can assert on it.
type step func(round) answer

// fakeModel plays every vendor's API from one script. It refuses requests the real API would refuse
// (a tool call left without a result, a schema that points nowhere, a tool name too long), since
// one such tool fails the person's whole turn.
type fakeModel struct {
	t   *testing.T
	url string

	mu       sync.Mutex
	script   []step
	rounds   []round
	refusals []string
	// openCalls are the calls each Responses API response made, which the next request must answer.
	openCalls map[string][]string
}

func newFakeModel(t *testing.T) *fakeModel {
	t.Helper()
	m := &fakeModel{t: t, openCalls: map[string][]string{}}
	srv := httptest.NewServer(http.HandlerFunc(m.serve))
	t.Cleanup(srv.Close)
	m.url = srv.URL
	return m
}

// client sends every provider request to the fake, keeping the host it was meant for.
func (m *fakeModel) client() *http.Client {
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

func (m *fakeModel) play(script []step) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.script, m.rounds = script, nil
}

// received returns the rounds of the current script so far, and how many steps are left.
func (m *fakeModel) received() (rounds []round, left int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]round(nil), m.rounds...), len(m.script)
}

func (m *fakeModel) refused() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.refusals...)
}

func (m *fakeModel) serve(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	host := r.Header.Get(meantForHeader)
	if strings.HasSuffix(r.URL.Path, "/embeddings") {
		embeddings(w, raw)
		return
	}
	for _, v := range vendors {
		if v.host == host {
			m.chat(w, v, raw)
			return
		}
	}
	m.t.Errorf("unexpected provider request to %s%s", host, r.URL.Path)
	http.Error(w, "not served by the rig", http.StatusNotFound)
}

func (m *fakeModel) chat(w http.ResponseWriter, v vendor, raw []byte) {
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	api := apis[v.name]
	rd, problem := api.read(m, body)
	if problem == "" {
		problem = checkTools(v, rd.Tools)
	}
	rd.Vendor, rd.Body = v.name, string(raw)
	m.mu.Lock()
	if problem != "" {
		m.refusals = append(m.refusals, v.name+": "+problem)
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"type": "error", "error": map[string]any{"type": "invalid_request_error", "message": problem}})
		return
	}
	m.rounds = append(m.rounds, rd)
	if len(m.script) == 0 {
		m.mu.Unlock()
		m.t.Errorf("the model was called again after its script ended")
		http.Error(w, "script ended", http.StatusBadRequest)
		return
	}
	next := m.script[0]
	m.script = m.script[1:]
	m.mu.Unlock()

	ans := next(rd)
	for i := range ans.calls {
		ans.calls[i].id = "call_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	}
	stream, _ := body["stream"].(bool)
	api.write(m, w, ans, stream)
}

// checkTools refuses a tool list the vendor would refuse.
func checkTools(v vendor, tools []offeredTool) string {
	names := map[string]bool{}
	for _, t := range tools {
		if !toolName.MatchString(t.Name) || len(t.Name) > v.maxToolName {
			return fmt.Sprintf("tool name %q must match ^[a-zA-Z0-9_-]{1,%d}$", t.Name, v.maxToolName)
		}
		if names[t.Name] {
			return fmt.Sprintf("tool names must be unique: %q", t.Name)
		}
		names[t.Name] = true
		if ref := danglingRef(t.Schema, t.Schema); ref != "" {
			return fmt.Sprintf("invalid schema for %q: reference %s not found", t.Name, ref)
		}
		if v.needsItems && hasListWithoutItems(t.Schema) {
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
