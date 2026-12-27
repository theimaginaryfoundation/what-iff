package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/browser/cdp"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// Site tools (WebMCP, ADR 0x066 §5): functions a page offers to agents, so that one call does what
// would take a dozen clicks. The site writes their names, descriptions and results, and what one
// really does can't be seen from here. So all of that is page content, and every call is asked.

type siteTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Schema      json.RawMessage `json:"inputSchema"`
	Annotations struct {
		Consequential bool `json:"consequential"`
		Debugging     bool `json:"debugging"`
		Autosubmit    bool `json:"autosubmit"`
	} `json:"annotations"`
	FrameID string `json:"frameId"`
	// NodeID is the form behind a tool that was declared in HTML.
	NodeID int64 `json:"backendNodeId"`

	frame *frame
}

const (
	maxSiteTools       = 30
	maxToolDescription = 500
	maxToolSchema      = 2000
	toolWait           = 30 * time.Second
	toolListWait       = time.Second
)

// ref is how the agent names the tool: its name, and its frame if that isn't the page itself.
func (t siteTool) ref() string {
	if t.frame.parent == nil {
		return t.Name
	}
	return t.Name + "@" + t.frame.docKey()
}

// form is whether calling it only fills in a form, which someone then has to send.
func (t siteTool) form() bool { return t.NodeID != 0 && !t.Annotations.Autosubmit }

func (t siteTool) line() string {
	schema := string(t.Schema)
	var small bytes.Buffer
	if json.Compact(&small, t.Schema) == nil {
		schema = small.String()
	}
	line := fmt.Sprintf("[tool %s] %s", oneLine(t.ref()), truncate(oneLine(t.Description), maxToolDescription))
	if schema != "" {
		line += " input: " + shorten(schema, maxToolSchema)
	}
	return line
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// countToolsJS doesn't touch pages without tools, which are nearly all of them.
const countToolsJS = `(async () => {
  const context = document.modelContext;
  return context && context.getTools ? (await context.getTools()).length : 0;
})()`

// siteTools lists the tools the page and its frames offer.
func (p *Page) siteTools(ctx context.Context) ([]siteTool, error) {
	frames, _, err := p.allFrames(ctx)
	if err != nil {
		return nil, err
	}
	var out []siteTool
	want := map[string]int{}
	for _, f := range frames {
		if !p.shown(ctx, f) {
			continue
		}
		wait, cancel := context.WithTimeout(ctx, frameWait)
		var n int
		if err := p.evalIn(wait, f, countToolsJS, &n); err == nil && n > 0 {
			want[f.session] += n
		}
		cancel()
	}
	for session, n := range want {
		for _, t := range p.toolsIn(ctx, session, n) {
			i := slices.IndexFunc(frames, func(f *frame) bool { return f.ID == t.FrameID && f.session == session })
			if i < 0 || t.Name == "" || t.Annotations.Debugging {
				continue
			}
			t.frame = frames[i]
			out = append(out, t)
		}
	}
	slices.SortStableFunc(out, func(a, b siteTool) int { return strings.Compare(a.ref(), b.ref()) })
	return out, ctx.Err()
}

// shown leaves out frames too small to see: a hidden one's tools aren't the page's to the person.
func (p *Page) shown(ctx context.Context, f *frame) bool {
	if f.parent == nil {
		return true
	}
	wait, cancel := context.WithTimeout(ctx, frameWait)
	defer cancel()
	b, err := p.ownerBox(wait, f)
	return err == nil && b.w >= 10 && b.h >= 10
}

// toolsIn asks a session for its tools, which come as events. It waits for n of them, but not long.
func (p *Page) toolsIn(ctx context.Context, session string, n int) []siteTool {
	added := make(chan []siteTool, 64)
	remove := p.conn.OnEvent(func(e cdp.Event) {
		var got struct {
			Tools []siteTool `json:"tools"`
		}
		if e.SessionID == session && e.Method == "WebMCP.toolsAdded" && json.Unmarshal(e.Params, &got) == nil {
			select {
			case added <- got.Tools:
			default:
			}
		}
	})
	defer remove()
	ctx, cancel := context.WithTimeout(ctx, toolListWait)
	defer cancel()
	// Off and on again: it lists what is there only when it is turned on.
	_ = p.callIn(ctx, session, "WebMCP.disable", nil, nil)
	if err := p.callIn(ctx, session, "WebMCP.enable", nil, nil); err != nil {
		return nil
	}
	var out []siteTool
	for len(out) < n {
		select {
		case tools := <-added:
			out = append(out, tools...)
		case <-ctx.Done():
			return out
		}
	}
	return out
}

// toolLines is what read says about the page's tools.
func (p *Page) toolLines(ctx context.Context) []string {
	tools, err := p.siteTools(ctx)
	if err != nil || len(tools) == 0 {
		return nil
	}
	lines := []string{"--- tools this site offers (action site_tool) ---"}
	for i, t := range tools {
		if i == maxSiteTools {
			lines = append(lines, fmt.Sprintf("(%d more tools)", len(tools)-i))
			break
		}
		lines = append(lines, t.line())
	}
	return append(lines, "--- the page ---")
}

var errNoTool = errors.New("the page has no tool with that name now; call read to see its tools")

// toolCall is a call as it was checked.
type toolCall struct {
	tool siteTool
	loc  Location
	// element is a field of the form behind the tool; its Fields are what else would be sent.
	element Element
}

func (p *Page) findTool(ctx context.Context, name string, input map[string]any) (toolCall, error) {
	var c toolCall
	var err error
	if c.loc, err = p.location(ctx); err != nil {
		return c, err
	}
	tools, err := p.siteTools(ctx)
	if err != nil {
		return c, err
	}
	i := slices.IndexFunc(tools, func(t siteTool) bool { return t.ref() == name })
	if i < 0 {
		return c, errNoTool
	}
	c.tool = tools[i]
	secret, err := p.asksSecret(ctx, c.tool, input)
	if err != nil {
		return c, err
	}
	if secret {
		return c, errors.New("that tool wants a password, card, code or ID number, which you can't enter; use hand_over so the user does this step")
	}
	if c.tool.NodeID != 0 {
		n, err := p.nodeIn(ctx, []*frame{c.tool.frame}, c.tool.NodeID)
		if err != nil {
			return c, errNoTool
		}
		if err := p.run(ctx, n, formJS, &c.element); err != nil {
			return c, err
		}
	}
	return c, nil
}

// asksSecret reports whether any argument is something the agent must not enter. An argument is
// judged as a field of that name would be.
func (p *Page) asksSecret(ctx context.Context, t siteTool, input map[string]any) (bool, error) {
	names := argumentNames(t.Schema, input)
	if t.NodeID != 0 {
		n, err := p.nodeIn(ctx, []*frame{t.frame}, t.NodeID)
		if err != nil {
			return false, errNoTool
		}
		var secret bool
		if err := p.run(ctx, n, formSecretJS, &secret, names); err != nil || secret {
			return secret, err
		}
	}
	raw, err := json.Marshal(names)
	if err != nil {
		return false, err
	}
	var secret bool
	err = p.evalIn(ctx, t.frame, fmt.Sprintf(namesSecretJS, raw), &secret)
	return secret, err
}

// argumentNames are the names of everything given, at any depth, and their titles in the schema.
func argumentNames(schema json.RawMessage, input map[string]any) []string {
	type node struct {
		Title      string                     `json:"title"`
		Properties map[string]json.RawMessage `json:"properties"`
		Items      json.RawMessage            `json:"items"`
	}
	names := []string{}
	var walk func(json.RawMessage, any)
	walk = func(raw json.RawMessage, v any) {
		var s node
		_ = json.Unmarshal(raw, &s) // One it doesn't fit only gives no titles.
		switch v := v.(type) {
		case map[string]any:
			for name, inner := range v {
				names = append(names, name)
				var property node
				if json.Unmarshal(s.Properties[name], &property) == nil && property.Title != "" {
					names = append(names, property.Title)
				}
				walk(s.Properties[name], inner)
			}
		case []any:
			for _, inner := range v {
				walk(s.Items, inner)
			}
		}
	}
	walk(schema, input)
	slices.Sort(names)
	return slices.Compact(names)
}

func missingArguments(schema json.RawMessage, input map[string]any) []string {
	var s struct {
		Required []string `json:"required"`
	}
	_ = json.Unmarshal(schema, &s)
	return slices.DeleteFunc(s.Required, func(name string) bool { _, ok := input[name]; return ok })
}

func (c toolCall) same(now toolCall) bool {
	a, b := c.tool, now.tool
	return c.loc.DocumentID == now.loc.DocumentID && a.frame.ID == b.frame.ID && a.frame.LoaderID == b.frame.LoaderID &&
		a.Name == b.Name && a.Description == b.Description && bytes.Equal(a.Schema, b.Schema) &&
		a.Annotations == b.Annotations && a.NodeID == b.NodeID && c.element.Digest == now.element.Digest
}

func (s *Service) prepareSiteTool(ctx context.Context, session *models.BrowserSession, a Action) (*Step, error) {
	var found toolCall
	_, err := s.act(ctx, session, func(ctx context.Context, p *Page) (Result, error) {
		var err error
		found, err = p.findTool(ctx, a.Tool, a.Input)
		return Result{}, err
	})
	if err != nil {
		return nil, err
	}
	if missing := missingArguments(found.tool.Schema, a.Input); len(missing) > 0 {
		return nil, fmt.Errorf("the tool also needs these in input: %s", strings.Join(missing, ", "))
	}
	if Site(found.loc.URL) == "" {
		return nil, errors.New("there is no web page open to act on")
	}
	return &Step{
		Ask: askForTool(found, a),
		Run: func(ctx context.Context) (Result, error) {
			return s.act(ctx, session, func(ctx context.Context, p *Page) (Result, error) {
				now, err := p.findTool(ctx, a.Tool, a.Input)
				if err != nil {
					return Result{}, err
				}
				if !found.same(now) {
					return Result{}, errMoved
				}
				return s.callSiteTool(ctx, session, p, a, now)
			})
		},
	}, nil
}

func askForTool(c toolCall, a Action) *Ask {
	name := Element{Name: c.tool.Name}.Label()
	page, framed := Site(c.loc.URL), c.tool.frame.site()
	where := page
	if framed != "" && framed != page {
		where = framed + " (inside a page of " + page + ")"
	}
	ask := &Ask{Title: "Use the site's tool " + name + " on " + where + "?", Refused: "the tool will not be used"}
	message := "The site runs this itself, so what it does can't be checked."
	switch {
	case c.tool.form():
		message += " It should fill in a form on the page without sending it."
	case c.tool.Annotations.Autosubmit:
		message += " It fills in a form and sends it."
	case c.tool.Annotations.Consequential:
		message += " The site says it does something with consequences, such as booking or paying."
	}
	ask.Message = message
	add := func(field, label, value string) {
		if value != "" {
			ask.Changes = append(ask.Changes, models.AgentPromptChange{Field: field, Label: label, After: value})
		}
	}
	add("page", "Page", truncate(c.loc.URL, 300))
	add("says", "What the site says it does", shorten(oneLine(c.tool.Description), maxToolDescription))
	names := make([]string, 0, len(a.Input))
	for name := range a.Input {
		names = append(names, name)
	}
	slices.Sort(names)
	for i, name := range names {
		value, ok := a.Input[name].(string)
		if !ok {
			raw, _ := json.Marshal(a.Input[name])
			value = string(raw)
		}
		if value == "" {
			value = "(empty)"
		}
		add(fmt.Sprintf("input_%d", i), truncate(oneLine(name), 80), shorten(value, 4000))
	}
	if c.tool.Annotations.Autosubmit {
		for i, f := range c.element.Fields {
			value := f.Value
			if f.Secret {
				value = "(filled in; hidden)"
			}
			add(fmt.Sprintf("field_%d", i), "In the form now: "+f.Label, value)
		}
		if n := c.element.MoreFields; n > 0 {
			add("more", "Also filled in", fmt.Sprintf("%d more fields; look at the page to check them", n))
		}
	}
	return ask
}

type toolAnswer struct {
	ID        string          `json:"invocationId"`
	Status    string          `json:"status"`
	Output    json.RawMessage `json:"output"`
	ErrorText string          `json:"errorText"`
	Exception struct {
		Description string `json:"description"`
	} `json:"exception"`
}

// text is the output as the model gets it.
func (t toolAnswer) text() string {
	var s string
	if json.Unmarshal(t.Output, &s) != nil {
		s = string(t.Output)
	}
	if s = strings.TrimSpace(s); s == "" || s == "null" || s == "[]" {
		return "(the tool gave no answer)"
	}
	return shorten(s, readMaxChars)
}

func (s *Service) callSiteTool(ctx context.Context, session *models.BrowserSession, p *Page, a Action, c toolCall) (Result, error) {
	before, err := listTabs(ctx, p.conn, session.ContextID)
	if err != nil {
		return Result{}, err
	}
	did := "Used the site's tool " + Element{Name: c.tool.Name}.Label()
	s.note(ctx, session, did, nil)
	if err := s.takenOver(ctx, session.ID); err != nil {
		return Result{}, err
	}
	answers := make(chan toolAnswer, 16)
	remove := p.conn.OnEvent(func(e cdp.Event) {
		var got toolAnswer
		if e.Method == "WebMCP.toolResponded" && json.Unmarshal(e.Params, &got) == nil {
			select {
			case answers <- got:
			default:
			}
		}
	})
	defer remove()
	input := a.Input
	if input == nil {
		input = map[string]any{}
	}
	var started struct {
		ID string `json:"invocationId"`
	}
	if err := p.callIn(ctx, c.tool.frame.session, "WebMCP.invokeTool", map[string]any{"frameId": c.tool.FrameID, "toolName": c.tool.Name, "input": input}, &started); err != nil {
		return Result{}, err
	}
	limit := toolWait
	if c.tool.form() {
		limit = time.Second // It answers only once someone sends the form.
	}
	timeout := time.NewTimer(limit)
	defer timeout.Stop()
	for {
		select {
		case got := <-answers:
			if got.ID != started.ID {
				continue
			}
			if got.Status != "Completed" {
				why := got.Exception.Description
				if why == "" {
					why = got.ErrorText
				}
				return Result{Text: "The site's tool failed; it may still have done part of its work, so check with read before you try again.\n" + pageContent(truncate(oneLine(why), 500))}, nil
			}
			p.settle(ctx)
			after, err := s.after(ctx, session, p, target{loc: c.loc}, before, did+".")
			if err != nil {
				return Result{}, err
			}
			after.Text = "The tool answered:\n" + pageContent(got.text()) + "\n" + after.Text
			return after, nil
		case <-timeout.C:
			if c.tool.form() {
				return Result{Text: did + ". It filled in a form and did not send it. Call read to check the form, then click its button."}, nil
			}
			s.cancelTool(p, c, started.ID)
			return Result{}, errors.New("the site's tool didn't answer in time and was told to stop; it may still have done something, so check with read before you try again")
		case <-ctx.Done():
			s.cancelTool(p, c, started.ID)
			return Result{}, context.Cause(ctx)
		}
	}
}

func (s *Service) cancelTool(p *Page, c toolCall, id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := p.callIn(ctx, c.tool.frame.session, "WebMCP.cancelInvocation", map[string]any{"invocationId": id}, nil); err != nil {
		s.logger.Info("could not cancel a site's tool", zap.Error(err))
	}
}
