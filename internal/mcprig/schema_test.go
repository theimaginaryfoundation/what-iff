package mcprig

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient/mcptest"
)

// The arguments a server's schema asks for, and the ones that are easy to lose on the way.
func TestArgumentsArriveAsTheModelWroteThem(t *testing.T) {
	t.Parallel()
	for _, v := range vendors {
		t.Run(v.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, v)
			srv := r.server(mcptest.Options{}, mcptest.Tool{Name: "create", InputSchema: args(map[string]any{
				"title":    text("Title"),
				"body":     text("Body, may be empty"),
				"priority": map[string]any{"type": "integer"},
				"draft":    map[string]any{"type": "boolean"},
				"labels":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"fields":   map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
			}, "title", "body")})
			tracker := r.connect(srv, nil)
			sent := map[string]any{"title": "Größe <b>", "body": "", "priority": 0.0, "draft": false,
				"labels": []any{"a", "b"}, "fields": map[string]any{"team": "web"}}

			tn := r.say("file it", tracker.loads("create"), calls(tracker.tool("create"), sent), says("Filed."))

			require.Len(t, srv.Calls("create"), 1, "shown: %s", tn.shown(1).Text)
			assert.Equal(t, sent, srv.Calls("create")[0].Arguments)
			fields, _ := tn.rounds[1].tool(tracker.tool("create"))
			assert.NotEqual(t, false, object(object(fields.Schema["properties"])["fields"])["additionalProperties"],
				"a free-form map stays open for the model")
			assert.ElementsMatch(t, []string{"title", "body"}, fields.Schema["required"], "the model is told which arguments are required")
		})
	}
}

func TestRefusedArgumentsLetTheModelTryAgain(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	srv := r.server(mcptest.Options{}, searchTool())
	tracker := r.connect(srv, nil)
	search := tracker.tool("search")

	tn := r.say("look it up", tracker.loads("search"),
		calls(search, map[string]any{"q": "bugs"}),
		calls(search, map[string]any{"query": "bugs"}),
		says("Found."))

	assert.Contains(t, tn.shown(1).Text, "arguments.query is required")
	assert.True(t, tn.shown(1).IsError)
	assert.Equal(t, "found bugs", tn.shown(2).Text)
}

// Servers generated from typed code share definitions through $ref. A vendor refuses the whole
// request when a tool's schema points at a definition that was left behind.
func TestSchemaWithSharedDefinitions(t *testing.T) {
	t.Parallel()
	for _, v := range vendors {
		t.Run(v.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, v)
			srv := r.server(mcptest.Options{}, mcptest.Tool{Name: "assign", InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"owner": map[string]any{"$ref": "#/$defs/Person"}},
				"required":   []string{"owner"},
				"$defs": map[string]any{
					"Person": map[string]any{"type": "object", "required": []string{"name"}, "properties": map[string]any{
						"name":    text("Name"),
						"manager": map[string]any{"$ref": "#/$defs/Person"},
					}},
				},
			}})
			tracker := r.connect(srv, nil)

			tn := r.say("assign it", tracker.loads("assign"),
				calls(tracker.tool("assign"), map[string]any{"owner": map[string]any{"name": "Ada"}}),
				says("Assigned."))

			offered, ok := tn.rounds[1].tool(tracker.tool("assign"))
			require.True(t, ok)
			owner := object(object(offered.Schema["properties"])["owner"])
			assert.Contains(t, object(owner["properties"]), "name", "the model sees what an owner is made of")
			assert.Len(t, srv.Calls("assign"), 1)
		})
	}
}

// JSON Schema lets a list leave out what it holds; some model APIs refuse the whole request over it.
func TestListsThatDoNotSayWhatTheyHold(t *testing.T) {
	t.Parallel()
	for _, v := range vendors {
		t.Run(v.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, v)
			srv := r.server(mcptest.Options{}, mcptest.Tool{Name: "label", InputSchema: args(map[string]any{
				"labels": map[string]any{"type": "array"},
				"rows":   map[string]any{"type": "array", "items": map[string]any{"type": "array"}},
			}, "labels")})
			tracker := r.connect(srv, nil)
			sent := map[string]any{"labels": []any{"a", 1.0}, "rows": []any{[]any{"b"}}}

			r.say("label it", tracker.loads("label"), calls(tracker.tool("label"), sent), says("Labelled."))

			require.Len(t, srv.Calls("label"), 1)
			assert.Equal(t, sent, srv.Calls("label")[0].Arguments)
		})
	}
}

// A parameter may be called what a schema keyword is called.
func TestParametersNamedLikeSchemaKeywords(t *testing.T) {
	t.Parallel()
	for _, v := range vendors {
		t.Run(v.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, v)
			srv := r.server(mcptest.Options{}, mcptest.Tool{Name: "set_alert", InputSchema: args(map[string]any{
				"maximum": map[string]any{"type": "integer", "maximum": 100}, "default": text("Fallback"),
			}, "maximum")})
			tracker := r.connect(srv, nil)

			tn := r.say("alert me", tracker.loads("set_alert"),
				calls(tracker.tool("set_alert"), map[string]any{"maximum": 5, "default": "none"}), says("Set."))

			offered, _ := tn.rounds[1].tool(tracker.tool("set_alert"))
			properties := object(offered.Schema["properties"])
			assert.Contains(t, properties, "maximum")
			assert.Contains(t, properties, "default")
			assert.Len(t, srv.Calls("set_alert"), 1)
		})
	}
}

// MCP allows longer tool names than some model APIs, and names that differ only in letters the
// model APIs do not take. One such tool must not fail every message in the chat.
func TestToolNamesTheModelAPIsDoNotTake(t *testing.T) {
	t.Parallel()
	long := "repository_" + strings.Repeat("a", 60)
	named := func(name string) mcptest.Tool {
		return mcptest.Tool{Name: name, Description: "This is " + name, Run: func(*mcptest.Call) mcptest.Result { return mcptest.Text("ran " + name) }}
	}
	for _, v := range vendors {
		t.Run(v.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, v)
			srv := r.server(mcptest.Options{}, named(long+"_read"), named(long+"_write"), named("issue.get"), named("issue_get"))
			tracker := r.connect(srv, nil)
			// The model picks a tool by its description, as the name is not the server's own.
			pick := func(name string) step {
				return func(rd round) answer {
					for _, tool := range rd.Tools {
						if strings.Contains(tool.Description, "This is "+name+" ") {
							return calls(tool.Name, nil)(rd)
						}
					}
					t.Errorf("%s is not offered", name)
					return says("Not there.")(rd)
				}
			}

			tn := r.say("use each", tracker.loads("*"),
				pick(long+"_read"), pick(long+"_write"), pick("issue.get"), pick("issue_get"), says("Done."))

			assert.Equal(t, "ran "+long+"_read", tn.shown(1).Text)
			assert.Equal(t, "ran "+long+"_write", tn.shown(2).Text)
			assert.Equal(t, "ran issue.get", tn.shown(3).Text)
			assert.Equal(t, "ran issue_get", tn.shown(4).Text)
		})
	}
}
