package memorysave

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func agentPage(body string) PageState { return PageState{Exists: true, Body: body} }

func TestPlan_Routing(t *testing.T) {
	t.Parallel()
	full := strings.Repeat("x", models.MaxEntityBodyRunes-5)
	cases := []struct {
		name      string
		in        PlanInput
		wantNote  string
		want      []SubjectPlan // Name, Action, Reason, Body are compared
		wantEmpty bool
	}{
		{
			name:      "no subjects: memory only, nothing to report",
			in:        PlanInput{Content: "Prefers tea to coffee", Scope: ScopeUser},
			wantEmpty: true,
		},
		{
			name: "new subject: page created with the fact as a bullet",
			in:   PlanInput{Content: "Dana Lee prefers tea", Scope: ScopeUser, About: []string{"Dana  Lee"}},
			want: []SubjectPlan{{Name: "Dana Lee", Action: ActionCreate, Body: "- Dana Lee prefers tea"}},
		},
		{
			name: "existing agent page: fact appended",
			in: PlanInput{Content: "Dana Lee moved to Lisbon", Scope: ScopeUser, About: []string{"dana lee"},
				Pages: map[string]PageState{"dana lee": agentPage("- Dana Lee prefers tea")}},
			want: []SubjectPlan{{Name: "dana lee", Action: ActionAppend, Body: "- Dana Lee moved to Lisbon"}},
		},
		{
			name: "user-curated page is never changed",
			in: PlanInput{Content: "Dana Lee moved to Lisbon", Scope: ScopeUser, About: []string{"Dana Lee"},
				Pages: map[string]PageState{"dana lee": {Exists: true, UserCurated: true, Body: "Dana is my sister."}}},
			want: []SubjectPlan{{Name: "Dana Lee", Action: ActionSkip, Reason: ReasonUserCurated}},
		},
		{
			name: "fact already on the page, ignoring case and spacing",
			in: PlanInput{Content: "dana lee   PREFERS tea", Scope: ScopeUser, About: []string{"Dana Lee"},
				Pages: map[string]PageState{"dana lee": agentPage("- Dana Lee prefers tea\n- Lives in Lisbon")}},
			want: []SubjectPlan{{Name: "Dana Lee", Action: ActionUnchanged, Reason: ReasonAlreadyThere}},
		},
		{
			name: "page would go over the cap",
			in: PlanInput{Content: "Dana Lee moved to Lisbon", Scope: ScopeUser, About: []string{"Dana Lee"},
				Pages: map[string]PageState{"dana lee": agentPage(full)}},
			want: []SubjectPlan{{Name: "Dana Lee", Action: ActionSkip, Reason: ReasonPageFull}},
		},
		{
			name: "[[links]] count as subjects; a page does not link to itself",
			in:   PlanInput{Content: "[[Dana Lee]] works with [[Alex Rivera|Alex]] on [[Project Orchard]]", Scope: ScopeUser},
			want: []SubjectPlan{
				{Name: "Dana Lee", Action: ActionCreate, Body: "- Dana Lee works with [[Alex Rivera|Alex]] on [[Project Orchard]]"},
				{Name: "Alex Rivera", Action: ActionCreate, Body: "- [[Dana Lee]] works with Alex on [[Project Orchard]]"},
				{Name: "Project Orchard", Action: ActionCreate, Body: "- [[Dana Lee]] works with [[Alex Rivera|Alex]] on Project Orchard"},
			},
		},
		{
			name: "about and links de-duplicated by key, about first",
			in:   PlanInput{Content: "[[dana lee]] prefers tea", Scope: ScopeUser, About: []string{"Dana Lee"}},
			want: []SubjectPlan{{Name: "Dana Lee", Action: ActionCreate, Body: "- dana lee prefers tea"}},
		},
		{
			name: "more than three subjects: the rest are skipped",
			in:   PlanInput{Content: "Met at the cafe", Scope: ScopeUser, About: []string{"A", "B", "C", "D"}},
			want: []SubjectPlan{
				{Name: "A", Action: ActionCreate, Body: "- Met at the cafe"},
				{Name: "B", Action: ActionCreate, Body: "- Met at the cafe"},
				{Name: "C", Action: ActionCreate, Body: "- Met at the cafe"},
				{Name: "D", Action: ActionSkip, Reason: ReasonTooMany},
			},
		},
		{
			name: "invalid name reported, the rest still filed",
			in:   PlanInput{Content: "Likes jazz", Scope: ScopeUser, About: []string{strings.Repeat("n", 201), "Dana"}},
			want: []SubjectPlan{
				{Name: strings.Repeat("n", 60) + "…", Action: ActionSkip, Reason: ReasonInvalidName},
				{Name: "Dana", Action: ActionCreate, Body: "- Likes jazz"},
			},
		},
		{
			name:     "thread-scoped memory stays out of pages",
			in:       PlanInput{Content: "Dana is reviewing this draft", Scope: ScopeChat, About: []string{"Dana"}},
			wantNote: NoEntitiesChatScope,
		},
		{
			name:     "sandboxed chat writes no pages",
			in:       PlanInput{Content: "Dana likes tea", Scope: ScopeUser, About: []string{"Dana"}, Sandboxed: true},
			wantNote: NoEntitiesSandboxed,
		},
		{
			name:     "external memory writes no pages",
			in:       PlanInput{Content: "Dana likes tea", Scope: ScopeUser, About: []string{"Dana"}, External: true},
			wantNote: NoEntitiesExternal,
		},
		{
			name:     "log entry stays a memory",
			in:       PlanInput{Content: "Today Gori and I worked on the extraction loop with [[Vix]]", Scope: ScopeUser},
			wantNote: NoEntitiesLogEntry,
		},
		{
			name: "existing bullet in content is not doubled",
			in:   PlanInput{Content: "* Dana likes tea", Scope: ScopeUser, About: []string{"Dana"}},
			want: []SubjectPlan{{Name: "Dana", Action: ActionCreate, Body: "- Dana likes tea"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := Plan(tc.in)
			require.Equal(t, tc.wantNote, got.NoEntitiesReason)
			if tc.wantNote != "" || tc.wantEmpty {
				require.Empty(t, got.Subjects)
				return
			}
			require.Len(t, got.Subjects, len(tc.want))
			for i, w := range tc.want {
				g := got.Subjects[i]
				require.Equal(t, w.Name, g.Name, "subject %d name", i)
				require.Equal(t, w.Action, g.Action, "subject %d action", i)
				require.Equal(t, w.Reason, g.Reason, "subject %d reason", i)
				require.Equal(t, w.Body, g.Body, "subject %d body", i)
			}
		})
	}
}

func TestLooksLikeLogEntry(t *testing.T) {
	t.Parallel()
	logs := []string{
		"Today we talked about drinks",
		"tonight Gori was tired",
		"This session: refactored the save path",
		"2026-12-05: shipped the import overhaul",
		"[2026-12-05] shipped",
		"12/05 call with Dana",
		"14:30 standup moved",
		"Dec 5 — Dana visited",
		"- Yesterday we argued about tabs",
		"Session log: three PRs",
	}
	for _, s := range logs {
		require.True(t, LooksLikeLogEntry(s), s)
	}
	facts := []string{
		"Dana Lee prefers tea",
		"Gori wants reviews done today", // "today" later on is not a log opener
		"Mayday is the band's name",
		"Decembrists are Gori's favourite band",
		"Project Orchard ships in 2027",
	}
	for _, s := range facts {
		require.False(t, LooksLikeLogEntry(s), s)
	}
}

func TestPageStateOf_UserCurated(t *testing.T) {
	t.Parallel()
	require.Equal(t, PageState{}, PageStateOf(nil))
	userEdited := models.AgentEntity{Body: "b"}
	require.True(t, PageStateOf(&userEdited).UserCurated, "no last writer means the user edited it last")

	chatID := uuid.New()
	agentWritten := models.AgentEntity{Body: "b", LastChatID: &chatID}
	require.False(t, PageStateOf(&agentWritten).UserCurated)
	require.True(t, PageStateOf(&agentWritten).Exists)
}
