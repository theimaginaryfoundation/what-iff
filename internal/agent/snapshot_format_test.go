package agent

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
)

// A snapshot shows a request as the bytes that were sent, laid out to be read and diffed: every
// field in the order it was sent, with long text on its own lines. What repeats in every request
// (the base prompt, tool definitions, the standing notes) is kept once, in shared files, and a
// request names it in {{double braces}}. Images are named rather than spelled out.

// snapNode is a JSON value that remembers the order of its fields.
type snapNode struct {
	fields []snapField // an object's
	items  []*snapNode // an array's
	kind   byte        // '{', '[', 's' for a string, 'v' for anything else
	text   string      // the string, or the literal
}

type snapField struct {
	name  string
	value *snapNode
}

func parseSnap(t testing.TB, raw string) *snapNode {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	n, err := readSnap(dec)
	require.NoError(t, err)
	return n
}

func readSnap(dec *json.Decoder) (*snapNode, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch v := tok.(type) {
	case json.Delim:
		n := &snapNode{kind: byte(v)}
		for dec.More() {
			var name string
			if v == '{' {
				key, err := dec.Token()
				if err != nil {
					return nil, err
				}
				name = key.(string)
			}
			value, err := readSnap(dec)
			if err != nil {
				return nil, err
			}
			if v == '{' {
				n.fields = append(n.fields, snapField{name, value})
			} else {
				n.items = append(n.items, value)
			}
		}
		_, err := dec.Token()
		return n, err
	case string:
		return &snapNode{kind: 's', text: v}, nil
	case nil:
		return &snapNode{kind: 'v', text: "null"}, nil
	default:
		return &snapNode{kind: 'v', text: fmt.Sprint(v)}, nil
	}
}

func (n *snapNode) get(name string) *snapNode {
	for _, f := range n.fields {
		if f.name == name {
			return f.value
		}
	}
	return nil
}

// without returns the object's fields except the named ones.
func (n *snapNode) without(names ...string) *snapNode {
	out := &snapNode{kind: '{'}
	for _, f := range n.fields {
		if !slices.Contains(names, f.name) {
			out.fields = append(out.fields, f)
		}
	}
	return out
}

// bare matches text that reads the same without quotes.
var bare = regexp.MustCompile(`^[^\s"\x00-\x1f][^\x00-\x1f]*$`)

// write lays n out at the given indent. The caller has written the field name or dash before it.
func (n *snapNode) write(b *strings.Builder, indent string) {
	switch n.kind {
	case '{':
		if len(n.fields) == 0 {
			b.WriteString(" {}\n")
			return
		}
		b.WriteString("\n")
		for _, f := range n.fields {
			b.WriteString(indent + f.name + ":")
			f.value.write(b, indent+"  ")
		}
	case '[':
		if len(n.items) == 0 {
			b.WriteString(" []\n")
			return
		}
		b.WriteString("\n")
		for _, it := range n.items {
			b.WriteString(indent + "-")
			if it.kind == '{' && len(it.fields) > 0 {
				// The first field goes on the dash's line.
				var inner strings.Builder
				it.write(&inner, indent+"  ")
				b.WriteString(" " + strings.TrimPrefix(inner.String(), "\n"+indent+"  "))
				continue
			}
			it.write(b, indent+"  ")
		}
	case 's':
		switch {
		case strings.Contains(n.text, "\n"):
			b.WriteString(" |\n")
			for line := range strings.SplitSeq(n.text, "\n") {
				line = strings.ReplaceAll(line, "\r", `{{\r}}`)
				if line == "" {
					b.WriteString("\n")
				} else {
					b.WriteString(indent + line + "\n")
				}
			}
		case bare.MatchString(n.text) && !strings.HasSuffix(n.text, " ") && !looksLiteral(n.text):
			b.WriteString(" " + n.text + "\n")
		default:
			b.WriteString(" " + strconv.Quote(n.text) + "\n")
		}
	default:
		b.WriteString(" " + n.text + "\n")
	}
}

// looksLiteral is whether the string would read as a number, true, false, null, or an empty value.
func looksLiteral(s string) bool {
	if s == "|" || s == "{}" || s == "[]" {
		return true
	}
	return json.Valid([]byte(s)) && !strings.ContainsAny(s[:1], "{[")
}

func (n *snapNode) String() string {
	var b strings.Builder
	n.write(&b, "")
	return strings.TrimPrefix(b.String(), "\n")
}

// each calls f on every string value in n.
func (n *snapNode) each(f func(*snapNode)) {
	if n.kind == 's' {
		f(n)
	}
	for _, x := range n.fields {
		x.value.each(f)
	}
	for _, x := range n.items {
		x.each(f)
	}
}

// snapShared collects what requests have in common, by file. A text that comes in several versions
// gets a number after its name from the second on, in the order the cases are listed.
type snapShared struct {
	files map[string]*snapSharedFile
	// tools is each API's usual tool list: the one its first case sends.
	tools map[string][]string
	// loadable is the usual note listing the tools that can be loaded.
	loadable string
}

type snapSharedFile struct {
	names []string
	texts map[string]string // by name
}

func (s *snapShared) keep(file, name, text string) string {
	f := s.files[file]
	if f == nil {
		f = &snapSharedFile{texts: map[string]string{}}
		s.files[file] = f
	}
	for i := 1; ; i++ {
		as := name
		if i > 1 {
			as = fmt.Sprintf("%s (version %d)", name, i)
		}
		kept, ok := f.texts[as]
		if !ok {
			f.names, f.texts[as] = append(f.names, as), text
			return as
		}
		if kept == text {
			return as
		}
	}
}

// sharedParagraphs are the standing notes kept once, by how they start.
var sharedParagraphs = []struct{ name, start string }{
	{"tool lifecycle note", "Tool lifecycle: "},
	{"skills and modes note", "Skills and modes: "},
}

var loadableToolLine = regexp.MustCompile(`(?m)^- ([a-z_]+): (.*)$`)

// shorten replaces shared text in s with its name.
func (s *snapShared) shorten(text string) string {
	for _, whole := range []struct{ name, text string }{
		{"base system prompt", strings.TrimSpace(baseSystemPrompt)},
		{"about these instructions", systemPromptBoundaryNote},
	} {
		if strings.Contains(text, whole.text) {
			text = strings.ReplaceAll(text, whole.text, "{{"+s.keep("prompts.txt", whole.name, whole.text)+"}}")
		}
	}
	summaries := agenttools.LoadableFunctionToolNames()
	paragraphs := strings.Split(text, "\n\n")
	for i, p := range paragraphs {
		for _, shared := range sharedParagraphs {
			if strings.HasPrefix(p, shared.start) {
				paragraphs[i] = "{{" + s.keep("prompts.txt", shared.name, p) + "}}"
			}
		}
		if strings.HasPrefix(p, "Loadable built-in tools: ") {
			paragraphs[i] = loadableToolLine.ReplaceAllStringFunc(p, func(line string) string {
				m := loadableToolLine.FindStringSubmatch(line)
				if summaries[m[1]] != m[2] {
					return line
				}
				return "- " + m[1] + ": {{" + s.keep("tool-summaries.txt", m[1], m[2]) + "}}"
			})
			paragraphs[i] = strings.ReplaceAll(paragraphs[i], ": {{", " {{")
			if s.loadable == "" {
				s.loadable = s.keep("prompts.txt", "loadable tools note", paragraphs[i])
			}
			if s.files["prompts.txt"].texts[s.loadable] == paragraphs[i] {
				paragraphs[i] = "{{" + s.loadable + "}}"
			}
		}
	}
	return strings.Join(paragraphs, "\n\n")
}

// toolList names a request's tools by how they differ from the API's usual ones, so that a tool added
// to every request shows once and not in every case.
func (s *snapShared) toolList(api string, names []string) string {
	usual, ok := s.tools[api]
	if !ok {
		s.tools[api] = names
		s.keep("tool-list.txt", api, strings.Join(names, "\n"))
		usual = names
	}
	kept := slices.DeleteFunc(slices.Clone(names), func(n string) bool { return !slices.Contains(usual, n) })
	left := slices.DeleteFunc(slices.Clone(usual), func(n string) bool { return !slices.Contains(names, n) })
	if len(kept) == 0 || !slices.Equal(kept, left) {
		return "\n  - " + strings.Join(names, "\n  - ") + "\n"
	}
	var b strings.Builder
	b.WriteString(" the usual ones")
	if len(left) < len(usual) {
		b.WriteString(", without " + strings.Join(slices.DeleteFunc(slices.Clone(usual), func(n string) bool { return slices.Contains(names, n) }), ", "))
	}
	b.WriteString("\n")
	for i, n := range names {
		if slices.Contains(usual, n) {
			continue
		}
		if i == 0 {
			b.WriteString("  + " + n + " (first)\n")
		} else {
			b.WriteString("  + " + n + " (after " + names[i-1] + ")\n")
		}
	}
	return b.String()
}

var (
	anyUUID   = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	imageData = regexp.MustCompile(`[A-Za-z0-9+/]{40,}={0,2}`)
	// memoryAge is the part of a recalled memory that changes from day to day.
	memoryAge = regexp.MustCompile(`\[stored_at=(\S+) age_days=(\d+)`)
	// sentStamp is a message's time stamp. A scheduled job's says when the test ran.
	sentStamp = regexp.MustCompile(`\[sys:([^\],]+)(, [^\]]+ since the last message)?\]`)
	base64Run = regexp.MustCompile(`^(data:[a-z/+-]+;base64,)?([A-Za-z0-9+/]{40,}={0,2})$`)
)

// tidy names the images, shared text and ids in a request. newIDs are the ids the app made up
// during the case, in the order they appeared.
func (s *snapShared) tidy(w *snapWorld, n *snapNode, newIDs *[]string) {
	n.each(func(v *snapNode) {
		if m := base64Run.FindStringSubmatch(v.text); m != nil {
			if raw, err := base64.StdEncoding.DecodeString(m[2]); err == nil {
				v.text = m[1] + "{{" + w.nameOf(raw) + "}}"
				return
			}
		}
		v.text = s.shorten(v.text)
		v.text = memoryAge.ReplaceAllStringFunc(v.text, func(line string) string {
			m := memoryAge.FindStringSubmatch(line)
			stored, err := time.Parse(time.RFC3339, m[1])
			if days := int(time.Since(stored).Hours() / 24); err != nil || m[2] != strconv.Itoa(days) {
				return line // wrong, so shown
			}
			return "[stored_at=" + m[1] + " age_days={{days until today}}"
		})
		v.text = sentStamp.ReplaceAllStringFunc(v.text, func(stamp string) string {
			m := sentStamp.FindStringSubmatch(stamp)
			if sent, err := time.Parse(agentMessageTimestampLayout, m[1]); err != nil || time.Since(sent).Abs() > time.Hour {
				return stamp
			}
			if m[2] != "" {
				return "[sys:{{now}}, {{how long}} since the last message]"
			}
			return "[sys:{{now}}]"
		})
		v.text = anyUUID.ReplaceAllStringFunc(v.text, func(id string) string {
			if name, ok := w.names[id]; ok {
				return "{{id of the " + name + "}}"
			}
			i := slices.Index(*newIDs, id)
			if i < 0 {
				i = len(*newIDs)
				*newIDs = append(*newIDs, id)
			}
			return fmt.Sprintf("{{new id %d}}", i+1)
		})
	})
}

// nameOf is the name of the stored file holding these bytes.
func (w *snapWorld) nameOf(raw []byte) string {
	if key := w.files.keyOf(raw); key != "" {
		return "bytes of " + anyUUID.ReplaceAllStringFunc(key, func(id string) string { return "<" + w.names[id] + ">" })
	}
	return fmt.Sprintf("%d bytes the case did not store", len(raw))
}

// snapBlocks are a request's parts in the order a vendor reads them, which is the order its prompt
// cache matches them in: each tool, the system prompt, then each message.
type snapBlocks struct {
	raw []string // as sent, without cache markers
	// tools is how many of them are tools.
	tools int
}

var cacheMarker = regexp.MustCompile(`,?"cache_control":\{[^}]*\}`)

func blocksOf(t testing.TB, raw string) snapBlocks {
	t.Helper()
	var body map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(raw), &body))
	var out snapBlocks
	add := func(field string) {
		v, ok := body[field]
		if !ok {
			return
		}
		var items []json.RawMessage
		if json.Unmarshal(v, &items) != nil {
			items = []json.RawMessage{v}
		}
		for _, it := range items {
			out.raw = append(out.raw, cacheMarker.ReplaceAllString(string(it), ""))
		}
	}
	add("tools")
	out.tools = len(out.raw)
	for _, field := range []string{"system", "instructions", "messages", "input"} {
		add(field)
	}
	return out
}

// shares is how many blocks b starts with that a starts with too.
func (a snapBlocks) shares(b snapBlocks) int {
	n := 0
	for n < len(a.raw) && n < len(b.raw) && a.raw[n] == b.raw[n] {
		n++
	}
	return n
}
