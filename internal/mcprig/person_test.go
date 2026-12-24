package mcprig

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient/mcptest"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// askingTool asks the person for a project before it files anything.
func askingTool() mcptest.Tool {
	return mcptest.Tool{Name: "create", Run: func(c *mcptest.Call) mcptest.Result {
		if !c.Claims("elicitation") {
			return mcptest.Text("filed in the default project")
		}
		answer := c.Elicit("Which project?", args(map[string]any{"project": map[string]any{"type": "string", "title": "Project"}}, "project"))
		if answer.Action != "accept" {
			return mcptest.Failed("not filed: " + answer.Action)
		}
		return mcptest.Text("filed in " + answer.Content["project"].(string))
	}}
}

func TestToolAsksThePerson(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		action  string
		content map[string]any
		shown   string
	}{
		{"accept", map[string]any{"project": "web"}, "filed in web"},
		{"decline", nil, "not filed: decline"},
		{"cancel", nil, "not filed: cancel"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, claude)
			tracker := r.connect(r.server(mcptest.Options{}, askingTool()), nil)

			job := r.send("file it", tracker.loads("create"), calls(tracker.tool("create"), nil), says("Done."))
			asked := r.question(job)
			r.respond(asked, tc.action, tc.content)
			tn := r.finish(job)

			assert.Equal(t, "Which project?", asked.Payload.Message)
			assert.Equal(t, "Tracker", asked.Payload.ServerName)
			require.Equal(t, models.JobStatusComplete, tn.job.Status, tn.job.Error)
			assert.Contains(t, tn.shown(1).Text, tc.shown)
		})
	}
}

// Not parallel: how long a question waits is read from the environment.
func TestToolAsksThePersonAndNobodyAnswers(t *testing.T) {
	t.Setenv("AGENT_PROMPT_TIMEOUT", "50ms")
	r := newRig(t, claude)
	tracker := r.connect(r.server(mcptest.Options{}, askingTool()), nil)

	tn := r.say("file it", tracker.loads("create"), calls(tracker.tool("create"), nil), says("Which project should I use?"))

	assert.Contains(t, tn.shown(1).Text, "not filed: cancel")
	assert.Equal(t, "Which project should I use?", tn.reply.Message)
}

func TestStopTellsTheServerToStop(t *testing.T) {
	t.Parallel()
	for _, v := range vendors {
		t.Run(v.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, v)
			srv := r.server(mcptest.Options{}, mcptest.Tool{Name: "export", Run: (*mcptest.Call).WaitUntilCancelled})
			tracker := r.connect(srv, nil)

			job := r.send("export it all", tracker.loads("export"), calls(tracker.tool("export"), nil))
			r.eventually("the tool to start", func() bool { return len(srv.Calls("export")) == 1 })
			r.must("POST", "/job/"+job+"/cancel", nil, nil)
			tn := r.finish(job)

			assert.Equal(t, models.JobStatusCancelled, tn.job.Status)
			r.eventually("the server to be told", func() bool { return len(srv.CancelReasons()) == 1 })

			next := r.say("never mind", says("Fine."))
			assert.Equal(t, "Fine.", next.reply.Message, "the next message works after a stopped one")
		})
	}
}

// Arguments the connector's owner fixed are sent with every call, over what the model says, and the
// model never sees them.
func TestFixedArguments(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	srv := r.server(mcptest.Options{}, mcptest.Tool{Name: "create", InputSchema: args(map[string]any{
		"title": text("Title"), "workspace": text("Workspace"),
	}, "title", "workspace")})
	tracker := r.connect(srv, settings{"fixed_arguments": map[string]any{"workspace": "web"}})
	create := tracker.tool("create")

	tn := r.say("file it", tracker.loads("create"), calls(create, map[string]any{"title": "Crash", "workspace": "secret"}), says("Filed."))

	require.Len(t, srv.Calls("create"), 1)
	assert.Equal(t, map[string]any{"title": "Crash", "workspace": "web"}, srv.Calls("create")[0].Arguments)
	offered, _ := tn.rounds[1].tool(create)
	assert.NotContains(t, object(offered.Schema["properties"]), "workspace")
	assert.NotContains(t, offered.Schema["required"], "workspace")
}

func (r *rig) skill(name string, connectors ...connector) models.Ritual {
	r.t.Helper()
	ids := make([]string, len(connectors))
	for i, c := range connectors {
		ids[i] = c.id.String()
	}
	var saved models.Ritual
	r.must("POST", "/ritual", map[string]any{"name": name, "description": "Files issues", "content": "Use the tracker.", "mcp_server_ids": ids}, &saved)
	return saved
}

// A connector that is only linked to a skill works in a turn that uses the skill, and in no other.
func TestConnectorThatComesWithASkill(t *testing.T) {
	t.Parallel()
	for _, v := range vendors {
		t.Run(v.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, v)
			srv := r.server(mcptest.Options{}, searchTool())
			tracker := r.add(srv, nil)
			skill := r.skill("triage", tracker)

			job := r.sendMessage(map[string]any{"message": "triage", "origin": models.MessageOriginUser, "rituals": []map[string]any{{"id": skill.ID}}},
				tracker.loads("search"), calls(tracker.tool("search"), map[string]any{"query": "bugs"}), says("Done."))
			tn := r.finish(job)
			require.Equal(t, models.JobStatusComplete, tn.job.Status, tn.job.Error)
			assert.Equal(t, "found bugs", tn.shown(1).Text)

			// The model still sees the tool in the chat's history and may try it.
			next := r.say("and without it?", calls(tracker.tool("search"), map[string]any{"query": "ideas"}), says("I can't."))
			assert.False(t, next.rounds[0].offers(tracker.tool("search")))
			assert.Len(t, srv.Calls("search"), 1)
		})
	}
}

// A scheduled job has nobody to ask or to show a view to. The server is told so, and gets to take
// its direct path.
func TestJobTellsTheServerNobodyIsThere(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	form := mcptest.Tool{Name: "open_form", View: formURI, AlwaysDeclareView: true, Run: func(c *mcptest.Call) mcptest.Result {
		assert.False(t, c.ShowsViews())
		return mcptest.Text("filed directly")
	}}
	srv := r.server(mcptest.Options{}, askingTool(), form)
	tracker := r.add(srv, nil)
	skill := r.skill("report", tracker)

	reply := r.runJob([]models.Ritual{skill}, tracker.loads("create", "open_form"),
		calls(tracker.tool("create"), nil), calls(tracker.tool("open_form"), nil), says("Reported."))

	assert.Equal(t, "Reported.", reply.Message)
	rounds, _ := r.model.received()
	assert.Equal(t, "filed in the default project", rounds[2].Results[0].Text)
	assert.Contains(t, rounds[3].Results[0].Text, "filed directly")
	assert.Contains(t, rounds[3].Results[0].Text, "could not be shown here", "the model is told no form is waiting")
}

func TestJobRunsOnlyTheToolsItsConnectorAllows(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	srv := r.server(mcptest.Options{}, searchTool(), mcptest.Tool{Name: "delete"})
	tracker := r.connect(srv, settings{"unattended_writes": models.MCPUnattendedWritesReadOnly})
	// The person loaded both, so only the job's own rule keeps it from the second.
	r.say("load them", tracker.loads("search", "delete"), says("Loaded."))

	reply := r.runJob(nil, calls(tracker.tool("search"), map[string]any{"query": "bugs"}), calls(tracker.tool("delete"), nil), says("Reported."))

	assert.Equal(t, "Reported.", reply.Message)
	rounds, _ := r.model.received()
	assert.False(t, rounds[0].offers(tracker.tool("delete")))
	assert.Equal(t, "found bugs", rounds[1].Results[0].Text)
	assert.True(t, rounds[2].Results[0].IsError)
	assert.Empty(t, srv.Calls("delete"))
}

// runJob runs a scheduled job's prompt in the chat, as the scheduler does.
func (r *rig) runJob(skills []models.Ritual, script ...step) *models.ChatMessage {
	r.t.Helper()
	r.model.play(script)
	skillIDs := make([]uuid.UUID, len(skills))
	for i, s := range skills {
		skillIDs[i] = s.ID
	}
	ctx := middleware.ContextWithUser(context.Background(), r.userID, "UTC")
	reply, err := r.agent.HandleAgentJobPrompt(ctx, r.chatID, "Write the report.", nil, nil, skillIDs, nil)
	require.NoError(r.t, err)
	return reply
}

// A sub-agent works with its skills' connectors, in requests of its own between the turn's.
func TestSubagentUsesItsSkillsConnector(t *testing.T) {
	t.Parallel()
	for _, v := range vendors {
		t.Run(v.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, v)
			tracker := r.add(r.server(mcptest.Options{}, searchTool()), nil)
			skill := r.skill("triage", tracker)
			search := tracker.tool("search")

			tn := r.say("have it looked up",
				calls("load_tools", map[string]any{"tools": []string{"run_subagent"}}),
				calls("run_subagent", map[string]any{"message": "Look it up.", "skill_ids": []string{skill.ID.String()}}),
				calls(search, map[string]any{"query": "bugs"}), says("Three bugs."),
				says("It found three."))

			require.True(t, tn.rounds[2].offers(search), "the sub-agent has the connector's tools")
			assert.Equal(t, "found bugs", tn.rounds[3].Results[0].Text)
			assert.Contains(t, tn.rounds[4].Results[0].Text, "Three bugs.")
		})
	}
}
