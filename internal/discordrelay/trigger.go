package discordrelay

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/relaykit"
)

// InboundMessage is the part of a Discord message the relay needs. The gateway
// fills it from a MESSAGE_CREATE event; keeping it a plain struct keeps the
// trigger rules testable without Discord.
type InboundMessage struct {
	ID        string
	GuildID   string
	ChannelID string
	// DirectMessage: the message is in a DM with the bot (it has no server). Every message
	// in a DM is addressed to the bot, so it needs no mention.
	DirectMessage bool
	// ParentChannelID is set when the message is in a Discord thread: the
	// channel the thread belongs to. Bindings are made on channels, so a thread
	// inherits its parent's binding.
	ParentChannelID string
	AuthorID        string
	AuthorName      string
	// AuthorIsBot: another bot (another persona's, say) wrote it. Answered only when the
	// binding answers agents, within the loop guard.
	AuthorIsBot bool
	// WebhookID is set for messages posted by a webhook (never answered).
	WebhookID      string
	Content        string
	MentionUserIDs []string
	// BotNames are the names the bot goes by where the message was posted: its Discord
	// username and its nickname in that server, from the gateway's state cache. With the
	// persona's name they are what the name trigger matches (NamedBy).
	BotNames []string
	// BindingChannelName is the current name of the bound channel (BindingChannelID), from
	// the gateway's cache; "" when unknown. A differing name is recorded on the binding.
	BindingChannelName string
	// Attachments are the files posted with the message.
	Attachments []Attachment
	// Referenced* describe the message this one replies to, if any.
	ReferencedMessageID  string
	ReferencedAuthorID   string
	ReferencedAuthorName string
	ReferencedContent    string
	// ReferencedAuthorIsBot: a bot or a webhook wrote it.
	ReferencedAuthorIsBot bool
	// EditedAt is the time of the message's latest edit, set on an edit (HandleEdit).
	EditedAt time.Time
}

// sender is who wrote m, for the loop guard. A bot's reply to a person counts as the person still
// asking; only the first part of a long reply is a Discord reply, so a tag in a later part counts
// as the bot's own. The person must be one the binding answers: someone its owner shut out may not
// keep an exchange going through another bot.
func (m InboundMessage) sender(b models.DiscordBinding) relaykit.Sender {
	switch {
	case !m.AuthorIsBot:
		return relaykit.Person
	case m.ReferencedAuthorID != "" && !m.ReferencedAuthorIsBot && Allowed(m.ReferencedAuthorID, b.AllowUserIDs, b.DenyUserIDs):
		return relaykit.AgentForPerson
	default:
		return relaykit.Agent
	}
}

// TriggerReason says why a message should be answered.
type TriggerReason string

const (
	// TriggerMention: the message @mentions the bot.
	TriggerMention TriggerReason = "mention"
	// TriggerReply: the message is a Discord reply to one of the bot's messages.
	TriggerReply TriggerReason = "reply"
	// TriggerName: the message names the bot (NamedBy). It is answered only where the binding
	// answers to its name (answer_name), which the relay checks once it has the binding.
	TriggerName TriggerReason = "name"
	// TriggerListen: nobody addressed the bot, but it joins the conversation where its binding
	// listens (listen.go). It is re-checked against the binding's listen when its turn comes, and
	// never answered with a notice.
	TriggerListen TriggerReason = "listen"
	// TriggerContext: an overheard message a tag or name took along into its turn, so the
	// persona sees what the tag is about. It is answered only beside a message that addressed
	// the persona: when that one is dropped before its turn, so is the context.
	TriggerContext TriggerReason = "context"
	// TriggerDirectMessage: the message is in a DM with the bot.
	TriggerDirectMessage TriggerReason = "direct_message"
)

// addressed reports whether reason is a message that addressed the persona (a tag, a reply or
// its name), not one it overheard.
func addressed(reason TriggerReason) bool {
	return reason != TriggerListen && reason != TriggerContext
}

// Triggered reports whether m tags the bot (by @mention, or by replying to one of
// its messages), or is in a DM with it. The bot's own messages and webhooks never trigger, so a persona cannot
// answer itself. Other bots may: the binding decides (AnswerAgents), and the relay's loop
// guard bounds the exchange.
func Triggered(m InboundMessage, botUserID string) (TriggerReason, bool) {
	if botUserID == "" || m.WebhookID != "" || m.AuthorID == botUserID {
		return "", false
	}
	if m.DirectMessage {
		return TriggerDirectMessage, true
	}
	if slices.Contains(m.MentionUserIDs, botUserID) {
		return TriggerMention, true
	}
	if m.ReferencedMessageID != "" && m.ReferencedAuthorID == botUserID {
		return TriggerReply, true
	}
	return "", false
}

// minNameRunes is the shortest name the name trigger matches: a one-letter name would match far
// too much.
const minNameRunes = 2

// NamedBy reports whether m names the bot: one of names, as a whole word in any capitals ("hey
// vix," names Vix; "vixen" does not). Text and names are compared case-folded and in Unicode
// NFC, so "ΟΔΥΣΣΕΥΣ" names "Οδυσσευς" and a decomposed "zoë" names "Zoë". Only the author's
// own words count (ownWords): a name in a custom emoji, a link, code or a quote is not someone
// talking to the bot. Like Triggered, the bot's own messages and webhooks never count.
// Whether a name starts a turn is the binding's choice (answer_name), checked by the caller;
// without the Message Content intent an untagged message has no text, so nothing matches.
func NamedBy(m InboundMessage, botUserID string, names []string) bool {
	if botUserID == "" || m.WebhookID != "" || m.AuthorID == botUserID || strings.TrimSpace(m.Content) == "" {
		return false
	}
	content := foldForNames(ownWords(m.Content, true))
	for _, name := range names {
		name = foldForNames(strings.TrimSpace(name))
		if utf8.RuneCountInString(name) < minNameRunes {
			continue
		}
		for from := 0; ; {
			i := strings.Index(content[from:], name)
			if i < 0 {
				break
			}
			start, end := from+i, from+i+len(name)
			if !wordRuneBefore(content, start) && !wordRuneAfter(content, end) {
				return true
			}
			from = start + 1
		}
	}
	return false
}

// ownWords is message text without what its author pasted or quoted, for NamedBy: code blocks,
// inline code, quoted lines, links and custom emoji. It reads the text once from left to right, as
// Discord reads a typed message, so whichever of these pieces starts first wins: three backticks
// inside inline code open no block, and a backtick on a quoted line pairs with none outside the
// quote. (Bold, italics and spoilers are not read, so a backtick inside one of them may pair
// differently than on Discord.) lineStart says content starts a line: a message does, the text
// of a masked link does not.
//   - At the start of a line, after any spaces, "> " quotes the line and ">>> " the rest of the
//     message.
//   - A code block runs from ``` to the next ``` past its language name and leading line breaks
//     (codeBlock), wherever in a line either one is.
//   - Otherwise a run of backticks opens inline code, closed by the next run of the same length
//     (codeSpan), on one line or across several. A run that closes nothing is tried again one
//     backtick shorter, as Discord does, and backticks that close nothing are plain text.
//   - A masked link ([ask Vix](https://…)) loses its address and keeps its text, which its author
//     wrote, read the same way, so code, a link or an emoji in it still goes. A web address (also
//     inside <…>, which only hides its preview) and a custom emoji go.
//   - A backslash before a backtick, <, [ or another backslash makes it plain text.
//
// Each piece taken out leaves a mark (taken) that is not a space, so the words either side stay
// apart.
func ownWords(content string, lineStart bool) string {
	var b strings.Builder
	for i := 0; i < len(content); {
		rest := content[i:]
		if (i == 0 && lineStart) || (i > 0 && content[i-1] == '\n') {
			line := strings.TrimLeft(rest, " ")
			if strings.HasPrefix(line, ">>> ") {
				b.WriteString(taken)
				break
			}
			if strings.HasPrefix(line, "> ") {
				// The quote ends at the line break, which stays, so the next line starts a line.
				end := strings.IndexByte(rest, '\n')
				if end < 0 {
					end = len(rest)
				}
				b.WriteString(taken)
				i += end
				continue
			}
		}
		// n is how many bytes of rest this step reads; pasted says they are taken out.
		n, pasted := 1, false
		switch rest[0] {
		case '`':
			if block := codeBlock.FindString(rest); block != "" {
				n, pasted = len(block), true
			} else if span, closed := codeSpan(rest); closed {
				n, pasted = span, true
			}
		case '\\':
			if len(rest) > 1 && strings.IndexByte("`<[\\", rest[1]) >= 0 {
				n = 2
			}
		case '<':
			if piece := customEmoji.FindString(rest); piece != "" {
				n, pasted = len(piece), true
			} else if piece := autoLink.FindString(rest); piece != "" {
				n, pasted = len(piece), true
			}
		case '[':
			if link := maskedLink.FindStringSubmatch(rest); link != nil {
				b.WriteString(ownWords(link[1], false))
				n, pasted = len(link[0]), true
			}
		case 'h', 'H':
			if piece := webLink.FindString(rest); piece != "" {
				n, pasted = len(piece), true
			}
		}
		if pasted {
			b.WriteString(taken)
		} else {
			b.WriteString(rest[:n])
		}
		i += n
	}
	return b.String()
}

// taken is what ownWords leaves where it took something out: neither a space nor part of a word.
const taken = "\x00"

// codeBlock is a Discord code block at the start of the text, in Discord's own pattern: ```, an
// optional language name and line breaks, at least one character, and the next ```. Go picks the
// match Discord's backtracking picks, so in ```, a line break and ```, the block runs on to a
// later ``` if there is one.
var codeBlock = regexp.MustCompile("(?s)^```(?:[a-z0-9-]+?\n+)?\n*.+?\n*```")

// customEmoji is a Discord custom emoji at the start of the text (<:name:id>, animated
// <a:name:id>), whose name is not someone saying the bot's name.
var customEmoji = regexp.MustCompile(`^<a?:[^:>\s]+:\d+>`)

// autoLink is an address in <…> at the start of the text, which Discord shows as a link without
// its preview. Neither part may hold a space, a line break or another < or >, so a message of many
// <s is read in one pass, not once from each of them.
var autoLink = regexp.MustCompile(`^<[^:\s<>]+:/[^\s<>]+>`)

// maskedLink is a masked link at the start of the text: its text in [ ] on one line (group 1),
// then a web address in ( ), which may hold one level of parentheses of its own and sit in <…>.
var maskedLink = regexp.MustCompile(`^\[([^\[\]\n]*)\]\(\s*<?(?i:https?://)(?:\([^()\s]*\)|[^\s()<>])+>?\s*\)`)

// webLink is a web address at the start of the text, which Discord shows as a link: it runs to a
// space or <, and a trailing . , : ; " ' ) or ] is not part of it. Its path or host is not someone
// saying the bot's name.
var webLink = regexp.MustCompile(`(?i)^https?://[^\s<]+[^<.,:;"')\]\s]`)

// foldForNames puts s in the form NamedBy compares: Unicode NFC, case-folded. A Caser is not
// safe to share between goroutines, so each call makes its own.
func foldForNames(s string) string {
	return cases.Fold().String(norm.NFC.String(s))
}

// wordRuneBefore and wordRuneAfter report whether a letter, digit, combining mark or underscore
// touches the match at s[start:end], so "vixen" does not name Vix but "vix," and "@vix" do. A mark
// counts as part of a word: in scripts such as Devanagari a vowel sign after "राम" makes "रामू",
// a different name.
func wordRuneBefore(s string, start int) bool {
	r, _ := utf8.DecodeLastRuneInString(s[:start])
	return start > 0 && isWordRune(r)
}

func wordRuneAfter(s string, end int) bool {
	r, _ := utf8.DecodeRuneInString(s[end:])
	return end < len(s) && isWordRune(r)
}

func isWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r)
}

// Allowed applies a binding's allow and deny lists to a Discord user id. Deny
// always wins; an empty allow list means anyone who is not denied.
func Allowed(authorID string, allow, deny []string) bool {
	return relaykit.Allowed(authorID, allow, deny)
}

// BindingChannelID is the channel a message is bound through: the thread's
// parent when the message is in a Discord thread, otherwise its own channel.
func (m InboundMessage) BindingChannelID() string {
	if m.ParentChannelID != "" {
		return m.ParentChannelID
	}
	return m.ChannelID
}

// maxQuoteRunes bounds how much of a replied-to message is quoted to the model.
const maxQuoteRunes = 500

// PromptText is what the relay thread records for an inbound message, and so what
// the model reads:
//
//	alice (Discord, #general): what do you think?
//	alice (Discord DM): what do you think?
//
// The bot's own mention is removed (the model knows it was addressed). When the
// message replies to someone other than the bot, the replied-to message is quoted
// first, since it is not in the relay thread; a reply to the bot needs no quote,
// because the bot's message is already the previous reply in the thread.
func PromptText(m InboundMessage, botUserID, channelName string) string {
	content := stripMention(m.Content, botUserID)
	if content == "" {
		content = "(no text)"
	}
	where := "Discord"
	if m.DirectMessage {
		where += " DM"
	} else if channelName != "" {
		where += ", #" + strings.TrimPrefix(channelName, "#")
	}
	author := speakerLabel(m.AuthorName)
	var b strings.Builder
	if m.ReferencedMessageID != "" && m.ReferencedAuthorID != botUserID && strings.TrimSpace(m.ReferencedContent) != "" {
		quoted := strings.TrimSpace(m.ReferencedContent)
		if r := []rune(quoted); len(r) > maxQuoteRunes {
			quoted = string(r[:maxQuoteRunes]) + "…"
		}
		refAuthor := speakerLabel(m.ReferencedAuthorName)
		fmt.Fprintf(&b, "(replying to %s: %q)\n", refAuthor, quoted)
	}
	fmt.Fprintf(&b, "%s (%s): %s", author, where, relaykit.MessageBody(content))
	return b.String()
}

// speakerLabel is a display name as it may appear at the start of a relayed line
// (relaykit.SpeakerLabel): a nickname cannot pose as another speaker's label.
func speakerLabel(name string) string { return relaykit.SpeakerLabel(name) }

// stripMention removes <@id> and <@!id> mentions of the bot, with the spaces after them.
// Everything else is kept as written: line breaks and runs of spaces matter in code blocks and
// lists, and MessageBody marks the further lines so none can pose as another speaker's.
func stripMention(content, botUserID string) string {
	if botUserID != "" {
		content = regexp.MustCompile(`<@!?`+regexp.QuoteMeta(botUserID)+`>[ \t]*`).ReplaceAllString(content, "")
	}
	return strings.TrimSpace(content)
}
