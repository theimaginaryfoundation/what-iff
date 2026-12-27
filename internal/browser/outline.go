package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// The outline is the page as text for the model: what it says, and its controls with a reference
// to act on. It comes from the accessibility tree, which leaves out what a person wouldn't see.

type axValue struct {
	Value json.RawMessage `json:"value"`
}

func (v axValue) String() string {
	var s string
	if json.Unmarshal(v.Value, &s) == nil {
		return strings.Join(strings.Fields(s), " ")
	}
	return strings.Trim(string(v.Value), `"`)
}

type axNode struct {
	ID         string  `json:"nodeId"`
	Ignored    bool    `json:"ignored"`
	Role       axValue `json:"role"`
	Name       axValue `json:"name"`
	Value      axValue `json:"value"`
	Properties []struct {
		Name  string  `json:"name"`
		Value axValue `json:"value"`
	} `json:"properties"`
	Children []string `json:"childIds"`
	ParentID string   `json:"parentId"`
	DOMID    int64    `json:"backendDOMNodeId"`
}

func (n axNode) prop(name string) string {
	for _, p := range n.Properties {
		if p.Name == name {
			return p.Value.String()
		}
	}
	return ""
}

// controlRoles are listed with a reference.
var controlRoles = map[string]bool{
	"button": true, "link": true, "textbox": true, "searchbox": true, "combobox": true, "listbox": true, "checkbox": true,
	"radio": true, "switch": true, "slider": true, "spinbutton": true, "menuitem": true, "menuitemcheckbox": true,
	"menuitemradio": true, "tab": true, "option": true, "treeitem": true, "DisclosureTriangle": true, "PopUpButton": true,
	"DateTime": true, "Date": true, "InputTime": true, "ColorWell": true,
}

// nameCovers are the roles whose name already says what is inside them.
var nameCovers = map[string]bool{
	"button": true, "link": true, "checkbox": true, "radio": true, "switch": true, "menuitem": true, "menuitemcheckbox": true,
	"menuitemradio": true, "tab": true, "option": true, "textbox": true, "searchbox": true, "slider": true, "spinbutton": true,
	"heading": true, "DisclosureTriangle": true, "Date": true, "DateTime": true, "InputTime": true, "ColorWell": true,
}

type outliner struct {
	nodes map[string]axNode
	lines []string
	text  strings.Builder
	// secret reports whether a filled-in field's value must be left out.
	secret func(domID int64) bool
	// mark goes behind the references, for a frame whose node ids aren't the page's (frame.key).
	mark string
}

func (o *outliner) flush() {
	if s := strings.TrimSpace(o.text.String()); s != "" {
		o.lines = append(o.lines, s)
	}
	o.text.Reset()
}

func (o *outliner) visit(id string, depth int) {
	n, ok := o.nodes[id]
	if !ok || depth > 400 {
		return
	}
	role := n.Role.String()
	name := n.Name.String()
	covered := false
	if !n.Ignored {
		switch {
		case role == "StaticText":
			if name != "" {
				if o.text.Len() > 0 {
					o.text.WriteByte(' ')
				}
				o.text.WriteString(name)
			}
			return
		case role == "InlineTextBox":
			return
		case role == "heading":
			o.flush()
			level, err := strconv.Atoi(n.prop("level"))
			if err != nil {
				level = 2
			}
			o.lines = append(o.lines, strings.Repeat("#", max(1, min(6, level)))+" "+truncate(name, 300))
			// A heading is often also the link to its article.
			o.controlsUnder(n, depth)
			return
		case role == "image" || role == "img":
			if name != "" {
				o.flush()
				o.lines = append(o.lines, "(image: "+truncate(name, 150)+")")
			}
			return
		case controlRoles[role]:
			o.flush()
			o.lines = append(o.lines, o.control(n, role, name))
			covered = nameCovers[role]
		case role == "row" || role == "listitem" || role == "paragraph" || role == "cell" || role == "gridcell" || role == "generic" || role == "LineBreak":
			// Each starts a line, cells of a row excepted.
			if role != "cell" && role != "gridcell" {
				o.flush()
			} else if o.text.Len() > 0 {
				o.text.WriteString(" |")
			}
		case role == "dialog" || role == "alertdialog" || role == "alert":
			o.flush()
			o.lines = append(o.lines, "["+role+"] "+truncate(name, 150))
		}
	}
	if covered {
		return
	}
	for _, c := range n.Children {
		o.visit(c, depth+1)
	}
}

func (o *outliner) controlsUnder(n axNode, depth int) {
	for _, c := range n.Children {
		child, ok := o.nodes[c]
		if !ok || depth > 400 {
			continue
		}
		if role := child.Role.String(); !child.Ignored && controlRoles[role] {
			o.lines = append(o.lines, o.control(child, role, child.Name.String()))
			continue
		}
		o.controlsUnder(child, depth+1)
	}
}

func (o *outliner) control(n axNode, role, name string) string {
	var b strings.Builder
	kind := strings.ToLower(role)
	switch role { // The forms typeJS wants.
	case "Date":
		kind = "date field (YYYY-MM-DD)"
	case "InputTime":
		kind = "time field (HH:MM)"
	case "DateTime":
		kind = "date and time field"
	}
	fmt.Fprintf(&b, "[e%d%s] %s", n.DOMID, o.mark, kind)
	if name != "" {
		fmt.Fprintf(&b, " %q", truncate(name, 200))
	}
	if v := n.Value.String(); v != "" && v != "null" && v != name {
		if o.secret(n.DOMID) {
			b.WriteString(" (filled in; hidden from you)")
		} else {
			fmt.Fprintf(&b, " = %q", truncate(v, 200))
		}
	}
	if c := n.prop("checked"); c == "true" || c == "mixed" {
		b.WriteString(" (checked)")
	}
	for _, p := range []string{"selected", "expanded", "disabled", "required"} {
		if n.prop(p) == "true" {
			b.WriteString(" (" + p + ")")
		}
	}
	return b.String()
}

// outline reads the whole page: its own frames, and then those of other sites.
func (p *Page) outline(ctx context.Context) ([]string, error) {
	frames, whole, err := p.allFrames(ctx)
	if err != nil {
		return nil, err
	}
	lines, err := p.outlineOf(ctx, frames[0])
	if err != nil {
		return nil, err
	}
	for _, f := range frames[1:] {
		if f.key() != "" {
			continue
		}
		if inside, err := p.outlineOf(ctx, f); err == nil && len(inside) > 0 {
			lines = append(append(lines, "--- inside a frame ---"), inside...)
		}
	}
	unread := func(address string) {
		if u, err := url.Parse(address); err == nil && u.Host != "" {
			lines = append(lines, fmt.Sprintf("(part of the page comes from %s and can't be read as text; screenshot shows it)", u.Host))
		}
	}
	for i, f := range p.readable(ctx, frames) {
		if i >= maxFrames {
			lines = append(lines, "(the page has more frames, which aren't listed; screenshot shows them)")
			break
		}
		wait, cancel := context.WithTimeout(ctx, frameWait)
		inside, err := p.outlineOf(wait, f)
		cancel()
		switch {
		case err != nil:
			unread(f.URL)
		case len(inside) > 0:
			from := f.site()
			if from == "" {
				from = "elsewhere"
			}
			lines = append(append(lines, "--- inside a frame from "+from+" ---"), inside...)
		}
	}
	if !whole {
		var others []string
		_ = p.eval(ctx, `[...document.querySelectorAll('iframe')].filter(f => { const r = f.getBoundingClientRect(); if (r.width < 60 || r.height < 30) return false; try { return !f.contentDocument } catch { return true } }).slice(0, 8).map(f => f.src)`, &others)
		for _, src := range others {
			unread(src)
		}
	}
	return lines, ctx.Err()
}

func (p *Page) outlineOf(ctx context.Context, f *frame) ([]string, error) {
	var tree struct {
		Nodes []axNode `json:"nodes"`
	}
	if err := p.callIn(ctx, f.session, "Accessibility.getFullAXTree", map[string]any{"frameId": f.ID}, &tree); err != nil {
		return nil, err
	}
	o := outliner{nodes: make(map[string]axNode, len(tree.Nodes)), secret: func(id int64) bool { return p.secret(ctx, f, id) }}
	if key := f.key(); key != "" {
		o.mark = "-" + key
	}
	for _, n := range tree.Nodes {
		o.nodes[n.ID] = n
	}
	for _, n := range tree.Nodes {
		if _, hasParent := o.nodes[n.ParentID]; !hasParent {
			o.visit(n.ID, 0)
		}
	}
	o.flush()
	return o.lines, nil
}

// secret reports whether a field holds a secret. A field that can't be checked counts as one.
func (p *Page) secret(ctx context.Context, f *frame, nodeID int64) bool {
	n, err := p.nodeIn(ctx, []*frame{f}, nodeID)
	if err != nil {
		return true
	}
	e, err := p.describe(ctx, n)
	return err != nil || e.Secret
}
