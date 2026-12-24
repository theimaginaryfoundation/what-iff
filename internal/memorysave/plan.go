// Package memorysave is the one save path for what agents keep (ADR 0x059): it stores a memory
// and files the fact under the entity pages of the subjects it is about. Plan is the routing
// decision, a pure function; Service carries it out.
package memorysave

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// MaxSubjects caps how many entity pages one fact may touch.
const MaxSubjects = 3

// Memory scopes, as the create_memory tool names them.
const (
	ScopeUser = "User"
	ScopeChat = "Chat"
)

// Source says who is saving. The routing rules are the same for both but one: an extraction save
// never makes a page again whose archived copy is still there (PageState.Deleted).
type Source string

const (
	SourceAgentTool  Source = "agent_tool"
	SourceExtraction Source = "extraction"
)

// Action is what happened (or would happen) to one subject's entity page.
type Action string

const (
	ActionCreate    Action = "created"
	ActionAppend    Action = "appended"
	ActionUnchanged Action = "unchanged"
	ActionSkip      Action = "skipped"
)

// Skip and no-change reasons, as the model reads them in a tool result.
const (
	ReasonInvalidName  = "the name must be 1-200 characters"
	ReasonTooMany      = "a fact files under at most 3 subjects"
	ReasonUserCurated  = "the user edits this page by hand, so saves never change it; the fact is kept as a memory"
	ReasonAlreadyThere = "the page already says this"
	ReasonPageFull     = "the page is full (5000 characters); condense it with entity_write update, then save again"
	ReasonWriteFailed  = "the page could not be written; the fact is kept as a memory"
	ReasonSelf         = "facts about the user or yourself need no subject"
	ReasonDeleted      = "this page was deleted and is in the archive, so a checkpoint does not make it again; the fact is kept as a memory"
)

// Reasons no page is touched at all (PlanResult.NoEntitiesReason).
const (
	NoEntitiesChatScope = "thread-scoped memories stay out of entity pages"
	NoEntitiesSandboxed = "a sandboxed thread does not write entity pages"
	NoEntitiesExternal  = "memories from other people do not change entity pages"
	NoEntitiesLogEntry  = "this reads like a log entry, so it is kept as a memory only; if it established a lasting fact about someone or something, save that fact on its own with about"
	NoEntitiesSelf      = "facts about the user or yourself need no subject, so it is kept as a memory only"
)

// PageState is what the router needs to know about one subject's current page.
type PageState struct {
	Exists bool
	// UserCurated is true when the user edited the page last (no "last written by" personality or
	// chat; a user edit in the Memories panel clears both).
	UserCurated bool
	// Deleted is true when there is no page but an archived one had the name (an agent deleted it).
	// Only an extraction save looks: it runs unattended, so it never brings a deleted page back.
	Deleted bool
	Body    string
}

// PageStateOf describes e for Plan; nil means there is no page.
func PageStateOf(e *models.AgentEntity) PageState {
	if e == nil {
		return PageState{}
	}
	return PageState{
		Exists:      true,
		UserCurated: e.LastPersonalityID == nil && e.LastChatID == nil,
		Body:        e.Body,
	}
}

// PlanInput is everything the routing decision depends on.
type PlanInput struct {
	Content string
	Scope   string
	About   []string
	// Facts is how many facts Content was merged from. Each may name MaxSubjects subjects, so a merge
	// does not cost any of them its pages. 0 and 1 both mean a single fact.
	Facts     int
	Sandboxed bool
	External  bool
	// UserName and AssistantName are the user's name as the model knows it and the personality's
	// name. Subjects naming either (or "user", "me", "you" and the like) get no page: facts about
	// the user or the assistant are memories, not entity pages.
	UserName      string
	AssistantName string
	// Pages maps a normalized entity key (models.NormalizeEntityKey) to its page's state. A key
	// that is missing has no page.
	Pages map[string]PageState
	// Known are the pages the conversation can see. A page line links to the ones it mentions
	// (LinkMentions), so pages built from saves form a linked graph. Empty means no automatic links
	// to existing pages; the other subjects of the same save are still linked.
	Known []KnownEntity
}

// SubjectPlan is the routing decision for one subject.
type SubjectPlan struct {
	// Name is the display name (models.EntityTitle); Key the normalized key ("" when invalid).
	Name   string
	Key    string
	Action Action
	Reason string
	// Body is the page body to write for ActionCreate, or the text to append for ActionAppend.
	Body string
}

// PlanResult is the whole routing decision: the memory is always stored; Subjects says what
// happens to each page. When NoEntitiesReason is set, no page is touched and Subjects is empty.
type PlanResult struct {
	NoEntitiesReason string
	Subjects         []SubjectPlan
}

// Subjects returns the distinct subjects of a save: the about names, then the [[Name]] links in
// content, de-duplicated by normalized key, in order. Invalid names are kept (with an empty key)
// so the caller can report them.
func Subjects(content string, about []string) []SubjectPlan {
	var out []SubjectPlan
	seen := map[string]bool{}
	add := func(raw string) {
		name := models.EntityTitle(raw)
		if name == "" {
			return
		}
		key, err := models.NormalizeEntityKey(name)
		if err != nil {
			out = append(out, SubjectPlan{Name: truncateRunes(name, 60), Action: ActionSkip, Reason: ReasonInvalidName})
			return
		}
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, SubjectPlan{Name: name, Key: key})
	}
	for _, a := range about {
		add(a)
	}
	for _, link := range linkNames(content) {
		add(link)
	}
	return out
}

// Plan decides what a save does to entity pages. It never fails: anything it cannot do is an
// outcome with a reason.
func Plan(in PlanInput) PlanResult {
	content := strings.TrimSpace(in.Content)
	subjects, self := splitSelf(Subjects(content, in.About), in.UserName, in.AssistantName)
	if len(subjects) == 0 {
		if len(self) > 0 {
			return PlanResult{NoEntitiesReason: NoEntitiesSelf}
		}
		return PlanResult{}
	}
	switch {
	case in.Sandboxed:
		return PlanResult{NoEntitiesReason: NoEntitiesSandboxed}
	case in.Scope == ScopeChat:
		return PlanResult{NoEntitiesReason: NoEntitiesChatScope}
	case in.External:
		return PlanResult{NoEntitiesReason: NoEntitiesExternal}
	case LooksLikeLogEntry(content):
		return PlanResult{NoEntitiesReason: NoEntitiesLogEntry}
	}

	limit := MaxSubjects * max(in.Facts, 1)
	res := PlanResult{Subjects: make([]SubjectPlan, 0, len(subjects))}
	// The pages a line may link to: the ones the conversation sees, and the subjects of this save
	// (their pages exist once it is done).
	peers := append([]KnownEntity(nil), in.Known...)
	for filed, i := 0, 0; i < len(subjects) && filed < limit; i++ {
		if subjects[i].Key != "" {
			peers = append(peers, KnownEntity{Key: subjects[i].Key, Title: subjects[i].Name})
			filed++
		}
	}
	valid := 0
	for _, s := range subjects {
		if s.Key == "" {
			res.Subjects = append(res.Subjects, s)
			continue
		}
		if valid == limit {
			s.Action, s.Reason = ActionSkip, ReasonTooMany
			res.Subjects = append(res.Subjects, s)
			continue
		}
		valid++
		res.Subjects = append(res.Subjects, planSubject(s, content, in.Pages[s.Key], peers))
	}
	// The user and the assistant are reported as skipped so the model sees why they got no page.
	res.Subjects = append(res.Subjects, self...)
	return res
}

// selfWords are subjects that always mean the user or the assistant.
var selfWords = []string{"user", "the user", "me", "myself", "i", "you", "yourself", "the assistant"}

// splitSelf separates the subjects naming the user or the assistant (returned in self, skipped with
// ReasonSelf) from the rest. The user matches by full name and, for a name of several words, by its
// first word, since models usually write the given name ("Sam" for "Sam Carter").
func splitSelf(subjects []SubjectPlan, userName, assistantName string) (rest, self []SubjectPlan) {
	keys := map[string]bool{}
	addKey := func(name string) {
		if k, err := models.NormalizeEntityKey(name); err == nil {
			keys[k] = true
		}
	}
	for _, w := range selfWords {
		addKey(w)
	}
	addKey(userName)
	if f := strings.Fields(userName); len(f) > 1 {
		addKey(f[0])
	}
	addKey(assistantName)
	for _, s := range subjects {
		if s.Key != "" && keys[s.Key] {
			s.Action, s.Reason = ActionSkip, ReasonSelf
			self = append(self, s)
			continue
		}
		rest = append(rest, s)
	}
	return rest, self
}

func planSubject(s SubjectPlan, content string, page PageState, peers []KnownEntity) SubjectPlan {
	line := pageLine(content, s.Key, page.Body, peers)
	switch {
	case !page.Exists && page.Deleted:
		s.Action, s.Reason = ActionSkip, ReasonDeleted
	case !page.Exists:
		s.Action, s.Body = ActionCreate, line
	case page.UserCurated:
		s.Action, s.Reason = ActionSkip, ReasonUserCurated
	case containsFold(page.Body, strings.TrimPrefix(line, "- ")):
		s.Action, s.Reason = ActionUnchanged, ReasonAlreadyThere
	case utf8.RuneCountInString(AppendLine(page.Body, line)) > models.MaxEntityBodyRunes:
		s.Action, s.Reason = ActionSkip, ReasonPageFull
	default:
		s.Action, s.Body = ActionAppend, line
	}
	return s
}

// AppendLine is body with line added on a line of its own.
func AppendLine(body, line string) string {
	if strings.TrimSpace(body) == "" {
		return line
	}
	return strings.TrimRight(body, "\n") + "\n" + line
}

// pageLine is the fact as a page line: a bullet, with links to the page's own subject written as
// plain text so a page never links to itself, and the first mention of each other known entity
// written as a [[link]] (LinkMentions). An entity the page already links is not linked again, so a
// name is linked where the page first says it. known holds the pages the conversation sees and the
// other subjects of the same save, whose pages exist once the save is done. A subject the text does
// not name gets no link: the line is the fact as written, and nothing is added to it.
func pageLine(content, ownKey, pageBody string, known []KnownEntity) string {
	text := linkPattern.ReplaceAllStringFunc(content, func(m string) string {
		inner := linkPattern.FindStringSubmatch(m)
		name, shown := splitLink(inner[1])
		if key, err := models.NormalizeEntityKey(name); err == nil && key == ownKey {
			return shown
		}
		return m
	})
	text = strings.TrimSpace(text)
	text = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(text, "- "), "* "))
	exclude := map[string]bool{ownKey: true}
	for _, k := range linkedKeys(pageBody) {
		exclude[k] = true
	}
	text = LinkMentions(text, known, exclude)
	return "- " + text
}

// linkPattern matches [[Name]] and [[Name|shown text]].
var linkPattern = regexp.MustCompile(`\[\[([^\[\]\n]{1,200})\]\]`)

func splitLink(inner string) (name, shown string) {
	if i := strings.Index(inner, "|"); i >= 0 {
		name, shown = inner[:i], inner[i+1:]
		if strings.TrimSpace(shown) == "" {
			shown = name
		}
		return strings.TrimSpace(name), strings.TrimSpace(shown)
	}
	return strings.TrimSpace(inner), strings.TrimSpace(inner)
}

// linkNames returns the entity names linked in text, in order.
func linkNames(text string) []string {
	var out []string
	for _, m := range linkPattern.FindAllStringSubmatch(text, -1) {
		name, _ := splitLink(m[1])
		if name != "" {
			out = append(out, name)
		}
	}
	return out
}

// containsFold reports whether body contains needle as whole words, ignoring case and runs of
// whitespace: "is 3" is not in "is 35" or "is 3.5". The body is searched as one text, not line by
// line, because a fact may span several lines.
func containsFold(body, needle string) bool {
	b, n := squash(stripLinks(body)), squash(stripLinks(needle))
	if n == "" {
		return false
	}
	for from := 0; ; {
		i := strings.Index(b[from:], n)
		if i < 0 {
			return false
		}
		start := from + i
		end := start + len(n)
		if wordBoundary(b, start, end) && !joinsDigits(b, start-1) && !joinsDigits(b, end) {
			return true
		}
		_, size := utf8.DecodeRuneInString(b[start:])
		from = start + size
	}
}

// joinsDigits reports whether the byte at i sits between two digits and makes one value of them, as
// in 72.5, 1,200, 9:30 and 3/4.
func joinsDigits(text string, i int) bool {
	digit := func(c byte) bool { return '0' <= c && c <= '9' }
	return i > 0 && i+1 < len(text) && strings.IndexByte(".,:/-", text[i]) >= 0 && digit(text[i-1]) && digit(text[i+1])
}

func squash(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

// logEntryOpeners are how a diary line starts. Only the start of the text is checked, so a fact
// that mentions "today" later on is not caught.
var (
	logDatePattern  = regexp.MustCompile(`^[\[(]?(\d{4}-\d{1,2}-\d{1,2}|\d{1,2}/\d{1,2}(/\d{2,4})?|\d{1,2}:\d{2})\b`)
	logMonthPattern = regexp.MustCompile(`(?i)^[\[(]?(jan|feb|mar|apr|may|jun|jul|aug|sep|sept|oct|nov|dec)[a-z]*\.? \d{1,2}\b`)
	logWordPattern  = regexp.MustCompile(`(?i)^(today|tonight|this (morning|afternoon|evening|session|week)|earlier today|just now|in this session|session (log|note)s?\b|log\s*:|yesterday)\b`)
)

// LooksLikeLogEntry reports whether content reads like a log line rather than a fact: it starts
// with a date or time, or with an opener like "Today" or "This session".
func LooksLikeLogEntry(content string) bool {
	s := strings.TrimSpace(content)
	s = strings.TrimLeft(s, "-*# ")
	return logDatePattern.MatchString(s) || logMonthPattern.MatchString(s) || logWordPattern.MatchString(s)
}
