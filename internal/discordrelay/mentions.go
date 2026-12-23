package discordrelay

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/relaykit"
	"go.uber.org/zap"
)

// Tagging: a persona tags someone by writing @ and their name, and the relay turns that into a
// Discord mention. Only people and bots the relay already knows in that channel can be tagged
// (roster), each reply notifies at most models.DiscordMaxMentions of them, and everything else a reply
// contains (@everyone, roles, unknown ids) still notifies nobody (REST.Post).

// recentSpeakers is how long after someone last spoke to the persona it may tag them.
const recentSpeakers = 7 * 24 * time.Hour

// mentionable is someone a reply may name with @. A quiet one is recognised, so that their name
// is not taken for a shorter one and a raw id reads as a name, but is not notified.
type mentionable struct {
	id, name string
	quiet    bool
}

// roster lists who a reply from the binding may tag: those who spoke to the persona there
// recently and the other personas' bots that answer bots in the channel. answered is the inbound
// message the reply answers (nil: none). Quiet are:
//   - the person being replied to, whom the reply notifies already (a bot is not replied to, and
//     hears an answer only when tagged: postInboundReply);
//   - whoever the binding would not answer (its allow and deny lists);
//   - bots, unless the binding answers bots and the loop guard would still answer one, so that
//     the last reply of an exchange does not start another.
//
// A failed lookup is logged and tags nobody (half a roster could hide that two people share a
// name); the reply is still posted.
func (s *Service) roster(ctx context.Context, b models.DiscordBinding, botUserID string, answered *models.DiscordMessageLink) []mentionable {
	log := s.Logger.With(zap.String("binding_id", b.ID.String()))
	speakers, err := s.Store.RecentDiscordSpeakers(ctx, b.ID, time.Now().Add(-recentSpeakers))
	if err != nil {
		log.Warn("discord relay: read who can be tagged", zap.Error(err))
		return nil
	}
	peers, err := s.Store.DiscordPeerBots(ctx, b.ID)
	if err != nil {
		log.Warn("discord relay: read the channel's other bots", zap.Error(err))
		return nil
	}
	depth, author := 0, ""
	if answered != nil {
		depth, author = answered.AgentDepth, answered.AuthorID
	}
	tagBots := b.AnswerAgents && s.guard.Allows(depth+1)
	var out []mentionable
	for _, m := range append(speakers, peers...) {
		if m.UserID == "" || m.UserID == botUserID {
			continue
		}
		out = append(out, mentionable{
			id: m.UserID, name: speakerLabel(m.Name),
			quiet: (m.UserID == author && depth == 0) || !Allowed(m.UserID, b.AllowUserIDs, b.DenyUserIDs) || (m.Bot && !tagBots),
		})
	}
	return out
}

// resolveMentions turns the first "@name" (or raw <@id>) of each person or bot in who into a
// Discord mention, up to limit of them, and returns their ids. Names match in any capitals and as
// whole words, the longest first. A name two ids share is left as text, so nobody can take
// another's tags by copying their name. Code is left alone: Discord shows a mention there as
// written.
func resolveMentions(text string, who []mentionable, limit int) (string, []string) {
	if len(who) == 0 || !strings.Contains(text, "@") {
		return text, nil
	}
	r := mentionResolver{byID: map[string]mentionable{}, limit: limit}
	owner := map[string]string{} // folded name -> id, "" when shared
	for _, m := range who {
		if known, ok := r.byID[m.id]; !ok {
			r.byID[m.id] = m
		} else if m.quiet && !known.quiet {
			known.quiet = true
			r.byID[m.id] = known
		}
		key := strings.ToLower(m.name)
		if id, seen := owner[key]; seen {
			if id != m.id {
				owner[key] = ""
			}
			continue
		}
		owner[key] = m.id
		r.names = append(r.names, m.name)
	}
	slices.SortStableFunc(r.names, func(a, b string) int { return runeLen(b) - runeLen(a) })
	r.owner = owner

	// A table is posted as a code block, so its names must stay as written.
	lines := strings.Split(relaykit.TablesToCodeBlocks(text), "\n")
	inCode := false
	for i, line := range lines {
		if relaykit.IsFenceLine(line) {
			inCode = !inCode
			continue
		}
		if !inCode {
			lines[i] = r.line(line)
		}
	}
	if len(r.tagged) == 0 && !r.changed {
		return text, nil
	}
	return strings.Join(lines, "\n"), r.tagged
}

type mentionResolver struct {
	byID    map[string]mentionable
	names   []string
	owner   map[string]string
	limit   int
	tagged  []string
	changed bool
}

func (r *mentionResolver) line(line string) string {
	var b strings.Builder
	prev := ' '
	for i := 0; i < len(line); {
		rest := line[i:]
		// Inline code, copied as it is.
		if rest[0] == '`' {
			n := len(rest) - len(strings.TrimLeft(rest, "`"))
			if end := closingTicks(rest[n:], n); end >= 0 {
				b.WriteString(rest[:n+end+n])
				i, prev = i+n+end+n, '`'
				continue
			}
			b.WriteString(rest[:n])
			i, prev = i+n, '`'
			continue
		}
		if id, n := rawMention(rest); n > 0 {
			if m, ok := r.byID[id]; ok {
				b.WriteString(r.write(m, "@"+m.name))
				r.changed = true
			} else {
				b.WriteString(rest[:n])
			}
			i, prev = i+n, '>'
			continue
		}
		if rest[0] == '@' && startsMention(prev) {
			if id, n := r.match(rest[1:]); n > 0 {
				if id == "" {
					b.WriteString(rest[:1+n])
				} else {
					b.WriteString(r.write(r.byID[id], rest[:1+n]))
				}
				prev, _ = utf8.DecodeLastRuneInString(rest[:1+n])
				i += 1 + n
				continue
			}
		}
		c, size := utf8.DecodeRuneInString(rest)
		b.WriteString(rest[:size])
		i, prev = i+size, c
	}
	return b.String()
}

// write is a mention of m, or plain when m is not to be notified (again).
func (r *mentionResolver) write(m mentionable, plain string) string {
	if m.quiet || len(r.tagged) >= r.limit || slices.Contains(r.tagged, m.id) {
		return plain
	}
	r.tagged = append(r.tagged, m.id)
	return "<@" + m.id + ">"
}

// match finds the longest known name text starts with, as a whole word: its id ("" when two
// share the name) and its length in text, or 0.
func (r *mentionResolver) match(text string) (string, int) {
	for _, name := range r.names {
		n := runePrefix(text, runeLen(name))
		if n == 0 || !strings.EqualFold(text[:n], name) {
			continue
		}
		if next, _ := utf8.DecodeRuneInString(text[n:]); n < len(text) && wordRune(next) {
			continue
		}
		return r.owner[strings.ToLower(name)], n
	}
	return "", 0
}

// runePrefix is the length in bytes of text's first n runes, or 0 when it has fewer.
func runePrefix(text string, n int) int {
	for i := range text {
		if n == 0 {
			return i
		}
		n--
	}
	if n == 0 {
		return len(text)
	}
	return 0
}

// startsMention reports whether an @ after prev may start a mention: not in an email address
// ("me@alice") or a link ("example.com/@alice").
func startsMention(prev rune) bool { return !wordRune(prev) && prev != '/' && prev != '.' }

func wordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r)
}

// rawMention reads a <@id> or <@!id> at the start of text: its id and length, or 0.
func rawMention(text string) (string, int) {
	body, ok := strings.CutPrefix(text, "<@")
	if !ok {
		return "", 0
	}
	body = strings.TrimPrefix(body, "!")
	id, _, ok := strings.Cut(body, ">")
	if !ok || id == "" || strings.Trim(id, "0123456789") != "" {
		return "", 0
	}
	return id, len(text) - len(body) + len(id) + 1
}

// closingTicks is where the run of exactly n backticks that ends inline code starts, or -1.
func closingTicks(text string, n int) int {
	for i := 0; i < len(text); {
		if text[i] != '`' {
			i++
			continue
		}
		run := len(text[i:]) - len(strings.TrimLeft(text[i:], "`"))
		if run == n {
			return i
		}
		i += run
	}
	return -1
}
