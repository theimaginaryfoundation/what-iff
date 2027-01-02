package main

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"regexp"
	"strings"
	"sync/atomic"

	"github.com/theimaginaryfoundation/what-iff/internal/evalkit"
)

// mockWorseMarker makes the mock model worse at any request that contains it. It is how the
// harness's own tests worsen one prompt and expect that prompt, and no other, to be flagged.
const mockWorseMarker = "MOCK-WORSE"

// mockModel stands in for the API: it answers with sentences of the request itself, in the form the
// request asks for, differently from run to run. It exercises the harness and says nothing about a
// prompt. As the judge it prefers the output that covers more of the material.
type mockModel struct{ calls atomic.Int64 }

type mockSeedKey struct{}

// withMockSeed tells the mock which output it is writing, so that runs differ and a repeated run
// does not.
func withMockSeed(ctx context.Context, seed string) context.Context {
	return context.WithValue(ctx, mockSeedKey{}, seed)
}

func (m *mockModel) Send(ctx context.Context, body json.RawMessage) (evalkit.Reply, error) {
	m.calls.Add(1)
	seed, _ := ctx.Value(mockSeedKey{}).(string)
	h := fnv.New64a()
	_, _ = h.Write([]byte(seed))
	_, _ = h.Write(body)
	rng := rand.New(rand.NewPCG(h.Sum64(), 7))

	var req struct {
		Input json.RawMessage `json:"input"`
		Tools []any           `json:"tools"`
	}
	_ = json.Unmarshal(body, &req)
	if len(req.Input) == 0 {
		req.Input = body
	}
	reply := evalkit.Reply{ResponseID: "mock", InputTokens: estimateTokens(body)}
	schema := bodySchema(body)
	text := strings.Join(bodyLines(req.Input), "\n")
	props, _ := schema["properties"].(map[string]any)
	switch {
	case props["winner"] != nil:
		reply.Text = mockJudge(rng, text)
	case strings.Contains(string(body), mockWorseMarker) && rng.Float64() < 0.6:
		reply.Text, reply.Truncated = "", true
	default:
		w := &mockWriter{rng: rng, sentences: mockSentences(text), memories: len(mockListed.FindAllString(text, -1))}
		switch {
		case schema != nil:
			b, _ := json.Marshal(w.value(schema, ""))
			reply.Text = string(b)
		case len(req.Tools) > 0 && !strings.Contains(string(req.Input), "function_call_output"):
			for i, s := range w.some() {
				args, _ := json.Marshal(map[string]string{"content": s, "scope": "User", "confidence": "high"})
				reply.ToolCalls = append(reply.ToolCalls, evalkit.ToolCall{ID: fmt.Sprintf("call_%d", i), Name: "create_memory", Arguments: string(args)})
			}
		default:
			reply.Text = strings.Join(w.some(), " ")
		}
	}
	reply.OutputTokens = int64(len(reply.Text)/charsPerToken + 1)
	return reply, nil
}

// mockListed finds the numbered memories of a merge request.
var mockListed = regexp.MustCompile(`(?m)^\s*\d+\. `)

var mockSentenceEnd = regexp.MustCompile(`[.!?]\s+|\n+`)

func mockSentences(text string) []string {
	var out []string
	for _, s := range mockSentenceEnd.Split(text, -1) {
		if s = strings.TrimSpace(s); len(s) > 20 {
			out = append(out, s)
		}
	}
	return out
}

type mockWriter struct {
	rng       *rand.Rand
	sentences []string
	next      int
	// memories is how many a merge request lists, and grouped how many of them have a group.
	memories, grouped int
}

// some is most of the sentences.
func (w *mockWriter) some() []string {
	var out []string
	for _, s := range w.sentences {
		if w.rng.Float64() < 0.85 {
			out = append(out, s)
		}
	}
	return out
}

// value makes something that fits a schema.
func (w *mockWriter) value(schema map[string]any, name string) any {
	if enum, ok := schema["enum"].([]any); ok {
		return enum[w.rng.IntN(len(enum))]
	}
	switch schema["type"] {
	case "object":
		props, _ := schema["properties"].(map[string]any)
		out := map[string]any{}
		for _, k := range sortedKeys(props) {
			prop, _ := props[k].(map[string]any)
			out[k] = w.value(prop, k)
		}
		return out
	case "array":
		items, _ := schema["items"].(map[string]any)
		out := []any{}
		switch {
		case name == "member_indices":
			// One memory a group, now and then two.
			for n := 1 + w.rng.IntN(5)/4; n > 0 && w.grouped < w.memories; n-- {
				out = append(out, w.grouped)
				w.grouped++
			}
		case name == "groups":
			for w.grouped < w.memories {
				out = append(out, w.value(items, ""))
			}
		case items["type"] == "object":
			w.sentences = w.some()
			for range w.sentences {
				out = append(out, w.value(items, ""))
			}
		}
		return out
	case "boolean":
		return true
	case "integer", "number":
		return 1
	}
	if len(w.sentences) == 0 {
		return ""
	}
	s := w.sentences[w.next%len(w.sentences)]
	w.next++
	return s
}

func mockJudge(rng *rand.Rand, text string) string {
	source, rest, _ := strings.Cut(text, "# Output A")
	a, b, _ := strings.Cut(rest, "# Output B")
	covered := func(out string) float64 {
		words, hit := strings.Fields(source), 0
		for _, w := range words {
			if strings.Contains(out, w) {
				hit++
			}
		}
		return float64(hit) / float64(max(1, len(words)))
	}
	lead := covered(a) - covered(b)
	winner := "tie"
	switch {
	case rng.Float64() < 0.1: // a judge that likes the first output now and then
		winner = "A"
	case lead > 0.05:
		winner = "A"
	case lead < -0.05:
		winner = "B"
	}
	out, _ := json.Marshal(map[string]string{"reason": "Mock: it covers more of the material.", "winner": winner})
	return string(out)
}
