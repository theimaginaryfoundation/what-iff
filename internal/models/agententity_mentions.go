package models

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MinEntityMentionRunes is the shortest entity key FindEntityMentions looks for. Shorter keys
// ("al", "x") match inside too much ordinary text to be worth a hint.
const MinEntityMentionRunes = 3

// FindEntityMentions returns the entity keys (normalized, see NormalizeEntityKey) that text names
// as whole words, ignoring case and extra spaces, in the order they first appear. A key counts only
// where neither neighbour is a letter or digit, so "alex" matches "Alex's" but not "Alexandra".
// Where keys overlap, the longest wins ("alex rivera" over "alex" in "Alex Rivera"). Keys shorter
// than MinEntityMentionRunes are skipped. No embedding and no model call: it is the cheap,
// exact-name half of entity retrieval (ADR 0x056 §1).
func FindEntityMentions(text string, keys []string) []string {
	hay := strings.ToLower(strings.Join(strings.Fields(text), " "))
	if hay == "" || len(keys) == 0 {
		return nil
	}
	cands := make([]string, 0, len(keys))
	seen := make(map[string]bool, len(keys))
	for _, k := range keys {
		n := strings.ToLower(strings.Join(strings.Fields(k), " "))
		if utf8.RuneCountInString(n) < MinEntityMentionRunes || seen[n] {
			continue
		}
		seen[n] = true
		cands = append(cands, n)
	}
	// Longest first, so a longer name claims its span before a name inside it.
	sort.SliceStable(cands, func(i, j int) bool { return len(cands[i]) > len(cands[j]) })

	type span struct{ start, end int }
	var taken []span
	overlaps := func(s, e int) bool {
		for _, t := range taken {
			if s < t.end && t.start < e {
				return true
			}
		}
		return false
	}
	first := make(map[string]int)
	for _, k := range cands {
		for from := 0; from < len(hay); {
			i := strings.Index(hay[from:], k)
			if i < 0 {
				break
			}
			s, e := from+i, from+i+len(k)
			from = s + 1
			if !mentionBoundary(hay, s, e) || overlaps(s, e) {
				continue
			}
			taken = append(taken, span{s, e})
			if _, ok := first[k]; !ok {
				first[k] = s
			}
		}
	}
	out := make([]string, 0, len(first))
	for k := range first {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return first[out[i]] < first[out[j]] })
	return out
}

// mentionBoundary reports whether hay[s:e] has no letter or digit right before or after it.
func mentionBoundary(hay string, s, e int) bool {
	if s > 0 {
		r, _ := utf8.DecodeLastRuneInString(hay[:s])
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return false
		}
	}
	if e < len(hay) {
		r, _ := utf8.DecodeRuneInString(hay[e:])
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return false
		}
	}
	return true
}
