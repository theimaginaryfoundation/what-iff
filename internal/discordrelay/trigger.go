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
	content := foldForNames(ownWords(m.Content))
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
// inline code, quoted lines, links and custom emoji. Code is read as Discord shows a typed
// message: a block runs from ``` anywhere in a line to the next ```, inline code is a run of
// backticks closed by a run of the same length (codeSpan), on one line or across several, and
// backticks never closed are plain text. Code goes first, so a > in code quotes nothing. A quoted
// line starts with "> " after any spaces, and every line from one that starts ">>> " is quoted.
// Each piece taken out leaves a mark (taken) that is not a space, so the words either side stay
// apart and a > after code ("`count` > 0") does not start a quote. The text of a masked link
// ([ask Vix](https://…)) stays: its author wrote it.
func ownWords(content string) string {
	lines := strings.Split(withoutInlineCode(codeBlock.ReplaceAllString(content, taken)), "\n")
	for i, line := range lines {
		quote := strings.TrimLeft(line, " ")
		if strings.HasPrefix(quote, ">>> ") {
			lines = lines[:i]
			break
		}
		if strings.HasPrefix(quote, "> ") {
			lines[i] = ""
		}
	}
	return customEmoji.ReplaceAllString(webLink.ReplaceAllString(strings.Join(lines, "\n"), taken), taken)
}

// taken is what ownWords leaves where it took something out: neither a space nor part of a word.
const taken = "\x00"

// withoutInlineCode is text with each code span (codeSpan) left as taken.
func withoutInlineCode(text string) string {
	var b strings.Builder
	for {
		tick := strings.IndexByte(text, '`')
		if tick < 0 {
			b.WriteString(text)
			return b.String()
		}
		b.WriteString(text[:tick])
		n, closed := codeSpan(text[tick:])
		if closed {
			b.WriteString(taken)
		} else {
			b.WriteString(text[tick : tick+n])
		}
		text = text[tick+n:]
	}
}

// codeBlock is a Discord code block in a typed message: from ``` to the next ```, wherever in a
// line either one is.
var codeBlock = regexp.MustCompile("(?s)```.+?```")

// customEmoji is a Discord custom emoji in message text (<:name:id>, animated <a:name:id>),
// whose name is not someone saying the bot's name.
var customEmoji = regexp.MustCompile(`<a?:[^:>\s]+:\d+>`)

// webLink is a web address in message text, which Discord shows as a link (also inside <…>, which
// only hides its preview, and ends at its >). Its path or host is not someone saying the bot's name.
var webLink = regexp.MustCompile(`(?i)\bhttps?://[^\s>]+`)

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
