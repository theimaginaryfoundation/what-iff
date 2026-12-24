package agent

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/browser"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// fakeBrowser is one thread's browser, which asks before a click.
type fakeBrowser struct {
	mu      sync.Mutex
	session *models.BrowserSession
	did     []browser.Action
	getErr  error
}

func (f *fakeBrowser) Get(context.Context, uuid.UUID, uuid.UUID) (*models.BrowserSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getErr != nil {
		return nil, f.getErr
	}
	if f.session == nil {
		return nil, browser.ErrNotOpen
	}
	cp := *f.session
	return &cp, nil
}

func (f *fakeBrowser) SetControl(_ context.Context, _ *models.BrowserSession, control string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.session == nil {
		return browser.ErrNotOpen
	}
	f.session.Control = control
	return nil
}

func (f *fakeBrowser) control() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.session.Control
}

func (f *fakeBrowser) actions() []browser.Action {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]browser.Action(nil), f.did...)
}

func (f *fakeBrowser) Prepare(_ context.Context, _, _ uuid.UUID, a browser.Action) (*browser.Step, error) {
	step := &browser.Step{Run: func(context.Context) (browser.Result, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.did = append(f.did, a)
		if a.Kind == "screenshot" {
			return browser.Result{Text: "a picture", Picture: []byte{1}}, nil
		}
		return browser.Result{Text: "did " + a.Kind}, nil
	}}
	if a.Kind == "click" {
		step.Ask = &browser.Ask{Title: "Click “Buy” on shop.test?", Message: "This may buy something.", Refused: "nothing will be clicked",
			Changes: []models.AgentPromptChange{{Field: "page", Label: "Page", After: "https://shop.test/"}}}
	}
	return step, nil
}

// allowBrowser switches the feature on or off for the test.
func allowBrowser(t *testing.T, ok bool) {
	t.Helper()
	orig := browserToolOn
	browserToolOn = func() bool { return ok }
	t.Cleanup(func() { browserToolOn = orig })
}

func newBrowserHarness(t *testing.T) (*approvalHarness, *fakeBrowser) {
	t.Helper()
	allowBrowser(t, true)
	h := newApprovalHarness(t, time.Minute)
	f := &fakeBrowser{session: &models.BrowserSession{ID: uuid.New(), Control: models.BrowserControlAgent}}
	h.a.browser = f
	h.chatCtx.chat.ToolsEnabled = true
	return h, f
}

func TestBrowserTool_IsInTheCatalogOnlyWithAHost(t *testing.T) {
	inCatalog := func() bool {
		for _, d := range tools.AdditionalFunctionToolCatalog() {
			if d.Spec.Name == browserToolName {
				return true
			}
		}
		return false
	}
	allowBrowser(t, false)
	assert.False(t, inCatalog())
	allowBrowser(t, true)
	assert.True(t, inCatalog())
	assert.True(t, tools.ToolRequiresApproval(browserToolName), "every call runs through the gate")
}

func TestBrowserTool_LookingAsksNobody(t *testing.T) {
	h, f := newBrowserHarness(t)
	got := wait(t, h.call(t, context.Background(), browserToolName, map[string]any{"action": "read", "find": "bread"}))
	require.NoError(t, got.err)
	assert.Equal(t, "did read", got.out)
	assert.Equal(t, "bread", f.actions()[0].Find)
	assert.Empty(t, h.prompts.prompts)
}

func TestBrowserTool_ABigStepRunsOnlyOnceApproved(t *testing.T) {
	h, f := newBrowserHarness(t)
	done := h.call(t, context.Background(), browserToolName, map[string]any{"action": "click", "ref": "e42"})
	p := nextPrompt(t, h.prompts)
	assert.Equal(t, models.AgentPromptSourceToolApproval, p.Source)
	assert.Equal(t, "Click “Buy” on shop.test?", p.Payload.Title)
	assert.Equal(t, "https://shop.test/", p.Payload.Changes[0].After)
	assert.Empty(t, f.actions(), "nothing happens before the answer")
	h.answer(t, p, models.AgentPromptResponse{Action: models.AgentPromptAccept})
	got := wait(t, done)
	require.NoError(t, got.err)
	assert.Equal(t, int64(42), f.actions()[0].NodeID)

	done = h.call(t, context.Background(), browserToolName, map[string]any{"action": "click", "ref": "[e43]"})
	h.answer(t, nextPrompt(t, h.prompts), models.AgentPromptResponse{Action: models.AgentPromptDecline})
	got = wait(t, done)
	require.NoError(t, got.err)
	assert.Contains(t, got.out, "nothing will be clicked")
	assert.Len(t, f.actions(), 1, "declined: nothing ran")
}

func TestBrowserTool_NeedsSomebodyWatching(t *testing.T) {
	h, f := newBrowserHarness(t)
	h.chatCtx.promptJob = nil
	for _, action := range []string{"open", "read", "hand_over"} {
		got := wait(t, h.call(t, context.Background(), browserToolName, map[string]any{"action": action, "url": "shop.test", "request": "x"}))
		assert.ErrorIs(t, got.err, errApprovalUnavailable, action)
	}
	assert.Empty(t, f.actions())
	disabled := map[string]bool{}
	disableApprovalToolsWithoutHuman(h.chatCtx, disabled)
	assert.True(t, disabled[browserToolName])
}

func TestBrowserTool_ScreenshotsAreForModelsThatSee(t *testing.T) {
	h, _ := newBrowserHarness(t)
	h.chatCtx.setOfferedTools(map[string]struct{}{browserToolName: {}})
	call := func() (*tools.ResultImages, error) {
		ctx, shown := tools.WithResultImages(context.Background())
		_, _, err := h.a.dispatchToolUse(ctx, h.chatCtx, provider.ToolUse{Name: browserToolName, Input: []byte(`{"action":"screenshot"}`)})
		return shown, err
	}
	_, err := call()
	assert.ErrorContains(t, err, "use read")
	h.chatCtx.modelVisionSupport = true
	shown, err := call()
	require.NoError(t, err)
	assert.Len(t, shown.Images(), 1)
}

func TestBrowserTool_ChecksItsArguments(t *testing.T) {
	h, f := newBrowserHarness(t)
	for name, args := range map[string]map[string]any{
		"a click on nothing":       {"action": "click"},
		"half a point":             {"action": "click", "x": 3},
		"typing at a point":        {"action": "type", "x": 3, "y": 4, "text": "hi"},
		"a reference it made up":   {"action": "click", "ref": "the button"},
		"a list without an option": {"action": "select", "ref": "e3"},
		"a key press without one":  {"action": "press"},
		"a wordless hand over":     {"action": "hand_over"},
	} {
		got := wait(t, h.call(t, context.Background(), browserToolName, args))
		assert.Error(t, got.err, name)
	}
	assert.Empty(t, f.actions())
}

func TestBrowserHandOver_GivesControlAndTakesItBack(t *testing.T) {
	for _, tc := range []struct {
		name string
		resp models.AgentPromptResponse
		want string
	}{
		{"done", models.AgentPromptResponse{Action: models.AgentPromptAccept, Answers: map[string]models.AgentPromptAnswer{"q1": {Selected: []string{handOverDone}}}}, "says it is done"},
		{"not now", models.AgentPromptResponse{Action: models.AgentPromptAccept, Answers: map[string]models.AgentPromptAnswer{"q1": {Selected: []string{handOverSkip}}}}, "chose not to"},
		{"own words", models.AgentPromptResponse{Action: models.AgentPromptAccept, Answers: map[string]models.AgentPromptAnswer{"q1": {Text: "use my other card"}}}, "use my other card"},
		{"declined", models.AgentPromptResponse{Action: models.AgentPromptDecline}, "chose not to"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, f := newBrowserHarness(t)
			done := h.call(t, context.Background(), browserToolName, map[string]any{"action": "hand_over", "request": "Sign in to the shop"})
			p := nextPrompt(t, h.prompts)
			assert.Equal(t, "Sign in to the shop", p.Payload.Questions[0].Question)
			assert.Equal(t, models.BrowserControlUser, f.control(), "the agent can't look while they sign in")
			h.answer(t, p, tc.resp)
			got := wait(t, done)
			require.NoError(t, got.err)
			assert.Contains(t, got.out, tc.want)
			assert.Equal(t, models.BrowserControlAgent, f.control())
		})
	}
}

func TestBrowserHandOver_EndsWhenGivenBackInThePane(t *testing.T) {
	orig := browserControlPoll
	browserControlPoll = 5 * time.Millisecond
	t.Cleanup(func() { browserControlPoll = orig })
	h, f := newBrowserHarness(t)
	done := h.call(t, context.Background(), browserToolName, map[string]any{"action": "hand_over", "request": "Sign in"})
	p := nextPrompt(t, h.prompts)
	require.NoError(t, f.SetControl(context.Background(), nil, models.BrowserControlAgent))
	got := wait(t, done)
	require.NoError(t, got.err)
	assert.Contains(t, got.out, "gave the browser back")
	stored, err := h.prompts.GetAgentPrompt(context.Background(), h.chatCtx.userID, p.ID)
	require.NoError(t, err)
	assert.Equal(t, models.AgentPromptCancelled, stored.Status, "the card goes away")
	assert.False(t, h.chatCtx.awaitingUser)
}

func TestBrowserHandOver_AnUnansweredOneLeavesItWithThem(t *testing.T) {
	h, f := newBrowserHarness(t)
	h.a.testHooks.PromptTimeout = 20 * time.Millisecond
	got := wait(t, h.call(t, context.Background(), browserToolName, map[string]any{"action": "hand_over", "request": "Sign in"}))
	require.NoError(t, got.err)
	assert.Contains(t, got.out, "still has control")
	assert.Equal(t, models.BrowserControlUser, f.control())
	assert.True(t, h.chatCtx.awaitingUser, "the turn wraps up")
}

func TestBrowserHandOver_DoesNotAskWhenTheyAlreadyHaveIt(t *testing.T) {
	h, f := newBrowserHarness(t)
	require.NoError(t, f.SetControl(context.Background(), nil, models.BrowserControlUser))
	got := wait(t, h.call(t, context.Background(), browserToolName, map[string]any{"action": "hand_over", "request": "Sign in"}))
	assert.ErrorContains(t, got.err, "already has control")
	assert.Equal(t, models.BrowserControlUser, f.control(), "answering a card can't give away what they took")
}

func TestBrowserHandOver_StoppingTheTurnStopsTheWait(t *testing.T) {
	h, _ := newBrowserHarness(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := h.call(t, ctx, browserToolName, map[string]any{"action": "hand_over", "request": "Sign in"})
	nextPrompt(t, h.prompts)
	cancel()
	assert.ErrorIs(t, wait(t, done).err, context.Canceled)
}

func TestBrowserDeveloperContext(t *testing.T) {
	h, f := newBrowserHarness(t)
	ctx, chat := context.Background(), h.chatCtx.chat
	assert.Contains(t, h.a.browserDeveloperContext(ctx, chat), "this page")
	f.session.Control = models.BrowserControlUser
	assert.Contains(t, h.a.browserDeveloperContext(ctx, chat), "Give back")

	chat.DisabledTools = []string{browserToolName}
	assert.Empty(t, h.a.browserDeveloperContext(ctx, chat))
	chat.DisabledTools = nil
	f.session = nil
	assert.Empty(t, h.a.browserDeveloperContext(ctx, chat))
	f.getErr = errors.New("db down")
	assert.Empty(t, h.a.browserDeveloperContext(ctx, chat))
	h.a.browser = sharedBrowserOrNil(nil)
	assert.Empty(t, h.a.browserDeveloperContext(ctx, chat))
}
