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
			name: "a longer number on the page is not the same fact",
			in: PlanInput{Content: "Dana Lee is 3", Scope: ScopeUser, About: []string{"Dana Lee"},
				Pages: map[string]PageState{"dana lee": agentPage("- Dana Lee is 35")}},
			want: []SubjectPlan{{Name: "Dana Lee", Action: ActionAppend, Body: "- Dana Lee is 3"}},
		},
		{
			name: "a number with decimals on the page is not the same fact",
			in: PlanInput{Content: "Dana Lee weighs 72", Scope: ScopeUser, About: []string{"Dana Lee"},
				Pages: map[string]PageState{"dana lee": agentPage("- Dana Lee weighs 72.5 kg")}},
			want: []SubjectPlan{{Name: "Dana Lee", Action: ActionAppend, Body: "- Dana Lee weighs 72"}},
		},
		{
			name: "nor is one with a thousands separator",
			in: PlanInput{Content: "Dana Lee's rent is 1", Scope: ScopeUser, About: []string{"Dana Lee"},
				Pages: map[string]PageState{"dana lee": agentPage("- Dana Lee's rent is 1,200")}},
			want: []SubjectPlan{{Name: "Dana Lee", Action: ActionAppend, Body: "- Dana Lee's rent is 1"}},
		},
		{
			name: "nor is the end of a longer number",
			in: PlanInput{Content: "200 is Dana Lee's rent", Scope: ScopeUser, About: []string{"Dana Lee"},
				Pages: map[string]PageState{"dana lee": agentPage("- 1,200 is Dana Lee's rent")}},
			want: []SubjectPlan{{Name: "Dana Lee", Action: ActionAppend, Body: "- 200 is Dana Lee's rent"}},
		},
		{
			name: "nor is an hour the same as a time",
			in: PlanInput{Content: "Dana Lee starts at 9", Scope: ScopeUser, About: []string{"Dana Lee"},
				Pages: map[string]PageState{"dana lee": agentPage("- Dana Lee starts at 9:30")}},
			want: []SubjectPlan{{Name: "Dana Lee", Action: ActionAppend, Body: "- Dana Lee starts at 9"}},
		},
		{
			name: "punctuation after a number does not make it longer",
			in: PlanInput{Content: "Dana Lee weighs 72", Scope: ScopeUser, About: []string{"Dana Lee"},
				Pages: map[string]PageState{"dana lee": agentPage("- Dana Lee weighs 72. 5 cats live with her")}},
			want: []SubjectPlan{{Name: "Dana Lee", Action: ActionUnchanged, Reason: ReasonAlreadyThere}},
		},
		{
			name: "a fact is found after a place that only looks like it",
			in: PlanInput{Content: "Dana Lee is 3", Scope: ScopeUser, About: []string{"Dana Lee"},
				Pages: map[string]PageState{"dana lee": agentPage("- Dana Lee is 35\n- Dana Lee is 3, says Alex")}},
			want: []SubjectPlan{{Name: "Dana Lee", Action: ActionUnchanged, Reason: ReasonAlreadyThere}},
		},
		{
			name: "a fact of several lines is found again",
			in: PlanInput{Content: "Dana Lee likes:\n- tea\n- rain", Scope: ScopeUser, About: []string{"Dana Lee"},
				Pages: map[string]PageState{"dana lee": agentPage("- Dana Lee likes:\n- tea\n- rain\n- Lives in Lisbon")}},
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
			name: "a merge of two facts keeps up to three subjects of each",
			in:   PlanInput{Content: "Met", Scope: ScopeUser, About: []string{"A", "B", "C", "A", "D", "E", "F", "G"}, Facts: 2},
			want: []SubjectPlan{
				{Name: "A", Action: ActionCreate, Body: "- Met"},
				{Name: "B", Action: ActionCreate, Body: "- Met"},
				{Name: "C", Action: ActionCreate, Body: "- Met"},
				{Name: "D", Action: ActionCreate, Body: "- Met"},
				{Name: "E", Action: ActionCreate, Body: "- Met"},
				{Name: "F", Action: ActionCreate, Body: "- Met"},
				{Name: "G", Action: ActionSkip, Reason: ReasonTooMany},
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

func TestPlan_UserAndAssistantGetNoPage(t *testing.T) {
	t.Parallel()
	self := func(in PlanInput) PlanInput {
		in.Scope, in.UserName, in.AssistantName = ScopeUser, "Sam Carter", "Wren"
		return in
	}
	for _, tc := range []struct {
		name  string
		in    PlanInput
		about []string
	}{
		{name: "the user's given name", in: PlanInput{Content: "Sam prefers blunt code reviews"}, about: []string{"Sam"}},
		{name: "the user's full name, other case", in: PlanInput{Content: "Prefers blunt code reviews"}, about: []string{"sam  CARTER"}},
		{name: "the word User", in: PlanInput{Content: "Wants to read The Overstory next"}, about: []string{"User"}},
		{name: "me", in: PlanInput{Content: "Likes tea"}, about: []string{"me"}},
		{name: "the personality", in: PlanInput{Content: "Wren is direct"}, about: []string{"wren"}},
		{name: "a [[link]] to the user", in: PlanInput{Content: "[[Sam]] has a passport appointment on January 14"}},
		{name: "only self subjects, several", in: PlanInput{Content: "Sam and Wren talk every day"}, about: []string{"Sam", "yourself", "Myself"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			in := self(tc.in)
			in.About = tc.about
			got := Plan(in)
			require.Equal(t, NoEntitiesSelf, got.NoEntitiesReason)
			require.Empty(t, got.Subjects)
		})
	}

	t.Run("mixed: only the real subjects get pages, self is reported skipped", func(t *testing.T) {
		t.Parallel()
		got := Plan(self(PlanInput{
			Content: "Sam's sister [[Ruth]] adopted a cat",
			About:   []string{"Sam", "Ruth", "User", "Pepper", "Wren", "Biscuit"},
		}))
		require.Empty(t, got.NoEntitiesReason)
		var names []string
		for _, s := range got.Subjects {
			names = append(names, s.Name+":"+string(s.Action))
			if s.Action == ActionSkip && s.Name != "Biscuit" {
				require.Equal(t, ReasonSelf, s.Reason, s.Name)
			}
		}
		// Self subjects do not count toward the three: Ruth, Pepper and Biscuit all get pages.
		require.Equal(t, []string{"Ruth:created", "Pepper:created", "Biscuit:created", "Sam:skipped", "User:skipped", "Wren:skipped"}, names)
	})

	t.Run("without names only the generic words are dropped", func(t *testing.T) {
		t.Parallel()
		got := Plan(PlanInput{Content: "Sam likes tea", Scope: ScopeUser, About: []string{"Sam", "user"}})
		require.Len(t, got.Subjects, 2)
		require.Equal(t, ActionCreate, got.Subjects[0].Action)
		require.Equal(t, ReasonSelf, got.Subjects[1].Reason)
	})

	t.Run("a one-word user name does not match a different person's surname", func(t *testing.T) {
		t.Parallel()
		got := Plan(PlanInput{Content: "Dana Sam is a colleague", Scope: ScopeUser, About: []string{"Dana Sam"}, UserName: "Sam"})
		require.Equal(t, ActionCreate, got.Subjects[0].Action)
	})
}

func TestPlan_CrossLinks(t *testing.T) {
	t.Parallel()
	t.Run("a line links the other subjects of the same save, and not its own", func(t *testing.T) {
		t.Parallel()
		res := Plan(PlanInput{Content: "Dana Lee prefers tea while working on Project Orchard", Scope: ScopeUser,
			About: []string{"Dana Lee", "Project Orchard"}})
		require.Len(t, res.Subjects, 2)
		require.Equal(t, "- Dana Lee prefers tea while working on [[Project Orchard]]", res.Subjects[0].Body)
		require.Equal(t, "- [[Dana Lee]] prefers tea while working on Project Orchard", res.Subjects[1].Body)
	})
	t.Run("a line links existing pages the conversation sees", func(t *testing.T) {
		t.Parallel()
		res := Plan(PlanInput{Content: "Dana moved to Lisbon with Alex Rivera", Scope: ScopeUser, About: []string{"Dana"},
			Known: known("Alex Rivera", "Dana")})
		require.Equal(t, "- Dana moved to Lisbon with [[Alex Rivera]]", res.Subjects[0].Body)
	})
	t.Run("an entity the page already links is not linked again", func(t *testing.T) {
		t.Parallel()
		res := Plan(PlanInput{Content: "Dana works with Alex Rivera", Scope: ScopeUser, About: []string{"Dana"},
			Known: known("Alex Rivera"),
			Pages: map[string]PageState{"dana": agentPage("- Dana met [[Alex Rivera]]")}})
		require.Equal(t, ActionAppend, res.Subjects[0].Action)
		require.Equal(t, "- Dana works with Alex Rivera", res.Subjects[0].Body)
	})
	t.Run("a fact already on the page is unchanged whatever its link markup", func(t *testing.T) {
		t.Parallel()
		res := Plan(PlanInput{Content: "Dana works with Alex Rivera", Scope: ScopeUser, About: []string{"Dana"},
			Known: known("Alex Rivera"),
			Pages: map[string]PageState{"dana": agentPage("- Dana works with [[Alex Rivera|Alex Rivera]]")}})
		require.Equal(t, ActionUnchanged, res.Subjects[0].Action)
	})
	t.Run("a subject past the cap is not linked to", func(t *testing.T) {
		t.Parallel()
		res := Plan(PlanInput{Content: "Aaa knew Bbb, Ccc, Ddd", Scope: ScopeUser, About: []string{"Aaa", "Bbb", "Ccc", "Ddd"}})
		require.Equal(t, "- Aaa knew [[Bbb]], [[Ccc]], Ddd", res.Subjects[0].Body)
	})
}
