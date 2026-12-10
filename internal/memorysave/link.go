package memorysave

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// MaxAutoLinks caps how many links LinkMentions adds to one page line. A line that names more
// entities than this keeps its first mentions linked and the rest as plain text: a wall of links
// is noise, and the reader can follow the first ones.
const MaxAutoLinks = 4

// KnownEntity is a page a line may link to: its normalized key and its display title.
type KnownEntity struct {
	Key   string
	Title string
}

// maskedPattern matches the text LinkMentions never links inside: fenced and inline code, links that
// already exist ([[Name]] and [text](url)) and bare URLs.
var maskedPattern = regexp.MustCompile("(?s)```.*?```|`[^`\n]*`|\\[\\[[^\\[\\]\n]*\\]\\]|\\[[^\\[\\]\n]*\\]\\([^()\\s]*\\)|https?://\\S+")

// LinkMentions returns text with the first mention of each known entity written as a [[link]],
// so a page built from saves reads as a linked graph instead of isolated pages (#621).
//
// The rules keep it from over-linking:
//   - Only whole words match, ignoring case and extra spaces ("Dana" matches "Dana's", not
//     "Danaher"). A title that starts with a capital matches only where the mention does too, so a
//     page called "Home" is not linked from the word "home".
//   - Only the first mention of an entity is linked, at most MaxAutoLinks in a text, and never
//     inside code, an existing link or a URL.
//   - Keys in exclude are never linked (the page's own subject, and entities the page already
//     links). The key of every link the text already holds counts as excluded, so a hand-written
//     [[Dana]] is not followed by an automatic one.
//   - The link keeps the reader's wording: "Dana's" becomes "[[Dana Lee|Dana]]'s" when the page is
//     called "Dana Lee".
func LinkMentions(text string, known []KnownEntity, exclude map[string]bool) string {
	if text == "" || len(known) == 0 {
		return text
	}
	skip := map[string]bool{}
	for k := range exclude {
		skip[k] = true
	}
	for _, k := range linkedKeys(text) {
		skip[k] = true
	}
	titles := make(map[string]string, len(known))
	var keys []string
	for _, k := range known {
		if k.Key == "" || skip[k.Key] || !linkable(k.Title) {
			continue
		}
		if _, dup := titles[k.Key]; dup {
			continue
		}
		titles[k.Key] = k.Title
		keys = append(keys, k.Key)
	}
	// Cheap exact-name prefilter (the pre-turn retrieval matcher), so only names the text holds
	// get a pattern compiled.
	present := models.FindEntityMentions(text, keys)
	if len(present) == 0 {
		return text
	}
	// Longest name first, so "Dana Lee" claims its words before "Dana" can.
	sort.SliceStable(present, func(i, j int) bool { return len(present[i]) > len(present[j]) })

	masked := maskedPattern.FindAllStringIndex(text, -1)
	type edit struct {
		start, end int
		link       string
	}
	var edits []edit
	taken := func(s, e int) bool {
		for _, m := range masked {
			if s < m[1] && m[0] < e {
				return true
			}
		}
		for _, x := range edits {
			if s < x.end && x.start < e {
				return true
			}
		}
		return false
	}
	for _, key := range present {
		title := titles[key]
		for _, loc := range mentionPattern(key).FindAllStringIndex(text, -1) {
			s, e := loc[0], loc[1]
			shown := text[s:e]
			if strings.ContainsRune(shown, '\n') || !wordBoundary(text, s, e) || taken(s, e) || !caseMatches(title, shown) {
				continue
			}
			link := "[[" + title + "]]"
			if shown != title {
				link = "[[" + title + "|" + shown + "]]"
			}
			edits = append(edits, edit{s, e, link})
			break
		}
	}
	if len(edits) == 0 {
		return text
	}
	sort.Slice(edits, func(i, j int) bool { return edits[i].start < edits[j].start })
	if len(edits) > MaxAutoLinks {
		edits = edits[:MaxAutoLinks]
	}
	var b strings.Builder
	last := 0
	for _, x := range edits {
		b.WriteString(text[last:x.start])
		b.WriteString(x.link)
		last = x.end
	}
	b.WriteString(text[last:])
	return b.String()
}

// linkable reports whether a title can be written inside [[ ]].
func linkable(title string) bool {
	return utf8.RuneCountInString(title) >= models.MinEntityMentionRunes && !strings.ContainsAny(title, "[]|\n")
}

// mentionPattern matches a normalized key's words in text, case-insensitively, with any run of
// spaces between the words.
func mentionPattern(key string) *regexp.Regexp {
	words := strings.Fields(key)
	for i, w := range words {
		words[i] = regexp.QuoteMeta(w)
	}
	return regexp.MustCompile(`(?i)` + strings.Join(words, `\s+`))
}

// wordBoundary reports whether text[s:e] has no letter or digit right before or after it.
func wordBoundary(text string, s, e int) bool {
	if s > 0 {
		if r, _ := utf8.DecodeLastRuneInString(text[:s]); unicode.IsLetter(r) || unicode.IsDigit(r) {
			return false
		}
	}
	if e < len(text) {
		if r, _ := utf8.DecodeRuneInString(text[e:]); unicode.IsLetter(r) || unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

// caseMatches is the capital rule: a title that starts with an upper-case letter is linked only
// from a mention that does too. Lower-case titles ("tea preferences") match any case.
func caseMatches(title, shown string) bool {
	t, _ := utf8.DecodeRuneInString(title)
	if !unicode.IsUpper(t) {
		return true
	}
	s, _ := utf8.DecodeRuneInString(shown)
	return unicode.IsUpper(s)
}

// linkedKeys returns the normalized keys of the [[links]] in text.
func linkedKeys(text string) []string {
	var out []string
	for _, name := range linkNames(text) {
		if k, err := models.NormalizeEntityKey(name); err == nil {
			out = append(out, k)
		}
	}
	return out
}

// stripLinks writes [[Name]] and [[Name|shown]] as the text a reader sees, so two lines that differ
// only in their link markup compare equal.
func stripLinks(s string) string {
	return linkPattern.ReplaceAllStringFunc(s, func(m string) string {
		_, shown := splitLink(linkPattern.FindStringSubmatch(m)[1])
		return shown
	})
}
