package discordrelay

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// Edits and deletes in Discord. The relay thread is never rewritten: a turn's history must
// read the same on every turn (the prompt cache), and the persona's later replies must still
// match what they answered. Instead, a change to a message the relay already took becomes a
// relay note at the top of the relay chat's next turn: an edit with the new text, a delete, or one
// of the persona's own replies removed from Discord. A tag still waiting in the queue is simply
// answered as it now reads, or dropped when it was deleted. An edit that adds the bot's tag to
// a message sent moments ago, never answered, is answered like a fresh tag. Where the binding
// answers to its name, naming the bot counts as tagging it here too. A message the bot only
// overheard while listening (listen.go) never had a tag to lose: it stays in the conversation as
// it now reads, and leaves it only when deleted.
//
// All of this is held in memory on the instance running the gateway: notes not yet delivered
// are lost on a restart or a leader handover, which costs only the note.

// DeletedMessages is a MESSAGE_DELETE or MESSAGE_DELETE_BULK event: Discord sends only the ids.
type DeletedMessages struct {
	ChannelID string
	// ParentChannelID is set when the messages were in a Discord thread (InboundMessage's).
	ParentChannelID string
	IDs             []string
}

// BindingChannelID is the channel whose binding the messages fall under (InboundMessage's).
func (d DeletedMessages) BindingChannelID() string {
	if d.ParentChannelID != "" {
		return d.ParentChannelID
	}
	return d.ChannelID
}

const (
	// addedTagWindow is how soon after a message was sent an edit adding the bot's tag is still
	// answered. Later, the conversation it belonged to has moved on.
	addedTagWindow = 10 * time.Minute
	// changeKeep is how long an edit or delete of a message the relay has not taken is kept, for
	// a copy of it waiting in the queue, and how long an enqueued tag is remembered as one.
	changeKeep = 30 * time.Minute
	// editKeep is how long a message's latest edit time is kept, so an update that repeats it
	// (a pin, an embed) is not taken for a new edit.
	editKeep = 24 * time.Hour
	// maxNotes bounds the notes waiting for one relay chat's next turn; the oldest go first.
	maxNotes = 20
	// noteTimeLayout matches the agent's message stamps (relay turns are stamped in UTC).
	noteTimeLayout = "Mon 2006-01-02 15:04:05 -07:00"
)

// change is an edit or delete of a message, as one bot saw it.
type change struct {
	content string
	deleted bool
	// edited is an edit's time in Discord; at is when the relay handled the change, and seq
	// its place among the changes and seals (editState.seq).
	edited, at time.Time
	seq        uint64
	// untagged is an edit that took the bot's tag out of the message: a waiting tag is then
	// dropped (seal), the mirror of an edit that adds a tag.
	untagged bool
}

// tagKey is one bot's view of a message: two bots bound in one channel each queue it, and see
// its changes, apart. A bot without the Message Content intent sees an edit that does not
// mention it as empty, which must not become the other bot's text.
type tagKey struct {
	botID uuid.UUID
	id    string
}

// tag is an enqueued tag: taken once its turn has fixed what it reads (seal), at seq; failed
// when that turn did not start (unseal). overheard is a message that waits without a tag
// (listen.go), so an edit without one does not drop it.
type tag struct {
	at                       time.Time
	taken, failed, overheard bool
	seq                      uint64
}

// note is a relay note waiting for a chat's next relay turn. Its key is what it is about, so a
// newer note about the same thing replaces it: a message's latest edit or its delete, or one
// removed reply (every part of a split reply gives the same key).
type note struct {
	key, text string
}

// editState is the Service's memory of edits and deletes; the zero value is ready. One lock
// orders a change against the turn fixing its prompt (seal), and a note is checked again under
// it when added (addNote), after the lookups that found it: so a change reaches either that
// turn or a note, never neither and never both, and a later change is not undone by an earlier
// one handled late.
type editState struct {
	mu sync.Mutex
	// seq orders changes against seals, which two clock readings cannot when they are equal.
	seq uint64
	// changes are each bot's latest change of a message.
	changes map[tagKey]change
	// tagged are the enqueued tags, so an edit of one is not taken as a tag newly added.
	tagged map[tagKey]tag
	// edited is each message's latest edit time, per bot (each bot gets the event).
	edited map[tagKey]time.Time
	// notes wait for each relay chat's next turn, oldest first: by chat, not binding, so a
	// binding pointed at another chat does not carry them there.
	notes map[uuid.UUID][]note
}

// prune drops changes and tags past changeKeep, except a tag still waiting in the queue and
// its change: its turn must still see it waiting, and read the change. Callers hold mu.
func (e *editState) prune(now time.Time) {
	waiting := func(k tagKey) bool {
		t, ok := e.tagged[k]
		return ok && !t.taken && !t.failed
	}
	for k, c := range e.changes {
		if now.Sub(c.at) > changeKeep && !waiting(k) {
			delete(e.changes, k)
		}
	}
	for k, t := range e.tagged {
		if now.Sub(t.at) > changeKeep && !waiting(k) {
			delete(e.tagged, k)
		}
	}
	for k, at := range e.edited {
		if now.Sub(at) > editKeep {
			delete(e.edited, k)
		}
	}
}

// newEdit records a message's edit time, and reports whether it is newer than the last one seen.
// Discord sends a message's edit time with every later update of it (a pin, say), and handles
// events at once, so an update that repeats an edit, or comes behind a newer one, is no edit.
func (e *editState) newEdit(botID uuid.UUID, id string, at time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.prune(time.Now())
	if e.edited == nil {
		e.edited = map[tagKey]time.Time{}
	}
	k := tagKey{botID, id}
	if last, ok := e.edited[k]; ok && !at.After(last) {
		return false
	}
	e.edited[k] = at
	return true
}

// remember records an edit or delete of a message one bot sees, and returns it with the time
// it was handled. It reports whether that bot's tag of it is waiting in the queue, not yet
// taken: the turn then reads the change itself, and no note is needed. And whether the message
// was deleted. The gateway's handlers run concurrently, so changes can be handled out of order:
// an edit never undoes a delete, nor a newer edit.
func (e *editState) remember(botID uuid.UUID, id string, c change) (_ change, waiting, deleted bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	c.at = time.Now()
	e.seq++
	c.seq = e.seq
	e.prune(c.at)
	if e.changes == nil {
		e.changes = map[tagKey]change{}
	}
	k := tagKey{botID, id}
	if cur := e.changes[k]; !cur.deleted && (c.deleted || !cur.edited.After(c.edited)) {
		e.changes[k] = c
	}
	t, ok := e.tagged[k]
	return c, ok && !t.taken && !t.failed, e.changes[k].deleted
}

// latest is the last edit or delete one bot saw of a message (zero: none is kept).
func (e *editState) latest(botID uuid.UUID, id string) change {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.changes[tagKey{botID, id}]
}

// markTagged records an enqueued tag. It reports false when the bot's tag of it is already
// recorded: checked and marked in one step, so a create and an edit handled at once do not
// both enqueue it.
func (e *editState) markTagged(botID uuid.UUID, id string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := time.Now()
	e.prune(now)
	if e.tagged == nil {
		e.tagged = map[tagKey]tag{}
	}
	k := tagKey{botID, id}
	if t, ok := e.tagged[k]; ok && !t.failed {
		return false
	}
	e.tagged[k] = tag{at: now}
	return true
}

// markOverheard records the overheard messages among works as waiting in the queue, as
// markTagged does a tag.
func (e *editState) markOverheard(botID uuid.UUID, works []inboundWork) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.tagged == nil {
		e.tagged = map[tagKey]tag{}
	}
	for _, w := range works {
		k := tagKey{botID, w.msg.ID}
		if t, ok := e.tagged[k]; !addressed(w.reason) && (!ok || t.failed) {
			e.tagged[k] = tag{at: time.Now(), overheard: true}
		}
	}
}

// forgetTagged drops tags that were not taken (the queue was full, or the turn dropped them
// before its prompt was fixed), so a redelivery or an edit can enqueue them again.
func (e *editState) forgetTagged(botID uuid.UUID, ids ...string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, id := range ids {
		k := tagKey{botID, id}
		if t := e.tagged[k]; !t.taken && !t.failed {
			delete(e.tagged, k)
		}
	}
}

// dropped reports whether a waiting message will not be answered: deleted, or its tag edited out.
func (e *editState) dropped(botID uuid.UUID, id string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.gone(tagKey{botID, id})
}

// gone is dropped for callers that hold mu.
func (e *editState) gone(k tagKey) bool {
	c := e.changes[k]
	return c.deleted || (c.untagged && !e.tagged[k].overheard)
}

// seal fixes a turn's tags as they now read, in one step with taking the chat's waiting notes:
// each tag with an edit made while it waited, or gone when it was deleted or its tag edited
// out. Its tags are taken
// from here on, so a later change becomes a note (remember); one before this is in the turn.
func (e *editState) seal(botID, chatID uuid.UUID, msgs []InboundMessage) (current []InboundMessage, gone []bool, notes []note) {
	e.mu.Lock()
	defer e.mu.Unlock()
	current, gone = make([]InboundMessage, len(msgs)), make([]bool, len(msgs))
	e.seq++
	if e.tagged == nil {
		e.tagged = map[tagKey]tag{}
	}
	for i, m := range msgs {
		k := tagKey{botID, m.ID}
		c, ok := e.changes[k]
		if ok && !c.deleted {
			m.Content = c.content
		}
		current[i] = m
		gone[i] = e.gone(k)
		e.tagged[k] = tag{at: time.Now(), taken: true, seq: e.seq}
	}
	notes = e.notes[chatID]
	delete(e.notes, chatID)
	return current, gone, notes
}

// unseal undoes seal for a turn that did not start: its tags are marked failed, so a
// redelivery or an edit can enqueue them again, and notes about them are dropped, now and when
// a lookup that ran meanwhile adds one (the chat never saw them).
func (e *editState) unseal(botID, chatID uuid.UUID, ids []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.tagged == nil {
		e.tagged = map[tagKey]tag{}
	}
	for _, id := range ids {
		e.tagged[tagKey{botID, id}] = tag{at: time.Now(), failed: true}
	}
	if notes, ok := e.notes[chatID]; ok {
		e.notes[chatID] = slices.DeleteFunc(notes, func(n note) bool {
			return slices.ContainsFunc(ids, func(id string) bool { return n.key == messageKey(id) })
		})
	}
}

// addNote queues a note about change c to message id (from remember) for the chat's next relay
// turn, in place of an older one about the same thing. It is checked again first, since the
// lookups that found it took a while: an edit is dropped when the message was deleted or edited
// again since, and any note when the message waits in the queue or its turn fixed its prompt
// after the change (that turn reads the change itself), or that turn did not start (the chat never
// saw the message).
func (e *editState) addNote(botID, chatID uuid.UUID, id string, c change, n note) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if cur := e.changes[tagKey{botID, id}]; !c.deleted && (cur.deleted || cur.edited.After(c.edited)) {
		return
	}
	if t, ok := e.tagged[tagKey{botID, id}]; ok && (!t.taken || t.seq > c.seq) {
		return
	}
	if e.notes == nil {
		e.notes = map[uuid.UUID][]note{}
	}
	notes := slices.DeleteFunc(e.notes[chatID], func(old note) bool { return old.key == n.key })
	notes = append(notes, n)
	if len(notes) > maxNotes {
		notes = notes[len(notes)-maxNotes:]
	}
	e.notes[chatID] = notes
}

// takeNotes returns and forgets the chat's waiting notes.
func (e *editState) takeNotes(chatID uuid.UUID) []note {
	e.mu.Lock()
	defer e.mu.Unlock()
	notes := e.notes[chatID]
	delete(e.notes, chatID)
	return notes
}

// putBackNotes returns notes taken for a turn that did not start, ahead of any added since; one
// added since about the same thing is newer, and is kept instead.
func (e *editState) putBackNotes(chatID uuid.UUID, notes []note) {
	if len(notes) == 0 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.notes == nil {
		e.notes = map[uuid.UUID][]note{}
	}
	since := e.notes[chatID]
	merged := slices.DeleteFunc(slices.Clone(notes), func(old note) bool {
		return slices.ContainsFunc(since, func(n note) bool { return n.key == old.key })
	})
	merged = append(merged, since...)
	if len(merged) > maxNotes {
		merged = merged[len(merged)-maxNotes:]
	}
	e.notes[chatID] = merged
}

// HandleEdit is called for every edited message a connected bot sees (MESSAGE_UPDATE with an
// edit time; Discord also sends updates that only add a link preview, which are not edits).
func (s *Service) HandleEdit(ctx context.Context, botID uuid.UUID, botUserID string, msg InboundMessage) {
	s.defaults()
	target, err := s.Store.FindDiscordBindingTarget(ctx, botID, msg.BindingChannelID())
	if err != nil {
		return // not a bound channel
	}
	b := target.Binding
	// The binding says whether this is a DM: an update that left out its server must not make
	// every edited channel message a tag.
	msg.DirectMessage = b.Kind == models.DiscordBindingDM
	// Recorded while inbound is off too, so an update repeating it later is not taken for an edit.
	if !s.edits.newEdit(botID, msg.ID, msg.EditedAt) {
		return // an update repeating an edit already handled
	}
	if !b.InboundEnabled || b.Status != models.DiscordBindingActive {
		return
	}
	// Whether the edit tags the bot, or names it where the binding answers to its name.
	reason, tagged := s.trigger(ctx, botID, botUserID, msg)
	if reason == TriggerName && !b.AnswerName {
		tagged = false
	}
	// Whether a waiting tag still stands. Discord can't change what a message replies to, so a
	// reply whose author the update leaves out (a reference with no referenced message) is taken
	// as still tagged: a reply-to-the-bot tag is never dropped for a missing author.
	stillTagged := tagged || (msg.ReferencedMessageID != "" && msg.ReferencedAuthorID == "")
	c, waiting, deleted := s.edits.remember(botID, msg.ID, change{content: msg.Content, edited: msg.EditedAt, untagged: !stillTagged})
	if waiting || deleted {
		return // waiting in the queue: answered as it now reads, or dropped if untagged; or deleted, and told so
	}
	s.changeHeard(placeKey(b.ID, msg.ChannelID), c, msg.ID)
	// The binding's filters, as for a tag (HandleInbound): someone denied since, or a bot no
	// longer answered, cannot put new text before the persona through an edit.
	answered := func() bool {
		return (!msg.AuthorIsBot || b.AnswerAgents) && Allowed(msg.AuthorID, b.AllowUserIDs, b.DenyUserIDs)
	}
	if msg.AuthorID != "" && !answered() {
		return
	}
	link, err := s.Store.FindInboundDiscordLinkByMessage(ctx, b.ID, msg.ID)
	if err != nil {
		s.Logger.Warn("discord relay: find the edited message", zap.String("binding_id", b.ID.String()), zap.Error(err))
		return
	}
	// Discord may leave out what an edit did not change, the author included: the filters then go
	// by who the message was taken from. One never taken has no author to check, so it is left.
	if msg.AuthorID == "" {
		if link == nil {
			return
		}
		msg.AuthorID, msg.AuthorIsBot = link.AuthorID, link.AgentDepth > 0
		if !answered() {
			return
		}
	}
	if link != nil {
		if s.inChat(ctx, *target, link) {
			s.edits.addNote(botID, b.ChatID, msg.ID, c, editNote(link.AuthorName, b.ChannelName, msg, botUserID))
		}
		return
	}
	// Never taken: a tag added moments after sending is answered (HandleInbound skips it when
	// it is already queued).
	if tagged && sentWithin(msg.ID, addedTagWindow) {
		s.HandleInbound(ctx, botID, botUserID, msg)
	}
}

// HandleDelete is called for every deleted message (or bulk delete) a connected bot sees.
func (s *Service) HandleDelete(ctx context.Context, botID uuid.UUID, d DeletedMessages) {
	s.defaults()
	target, err := s.Store.FindDiscordBindingTarget(ctx, botID, d.BindingChannelID())
	if err != nil {
		return // not a bound channel
	}
	b := target.Binding
	if !b.InboundEnabled || b.Status != models.DiscordBindingActive {
		return
	}
	log := s.Logger.With(zap.String("binding_id", b.ID.String()))
	// Every id first, before any lookup: a tag later in a purge must not start its turn while
	// the ones before it are looked up.
	changes, waiting := make([]change, len(d.IDs)), make([]bool, len(d.IDs))
	for i, id := range d.IDs {
		changes[i], waiting[i], _ = s.edits.remember(botID, id, change{deleted: true})
	}
	s.changeHeard(placeKey(b.ID, d.ChannelID), change{deleted: true}, d.IDs...)
	for i, id := range d.IDs {
		c := changes[i]
		if waiting[i] {
			continue // waiting in the queue: it is dropped
		}
		in, err := s.Store.FindInboundDiscordLinkByMessage(ctx, b.ID, id)
		if err != nil {
			log.Warn("discord relay: find the deleted message", zap.Error(err))
			continue
		}
		if in != nil {
			if s.inChat(ctx, *target, in) {
				s.edits.addNote(botID, b.ChatID, id, c, deleteNote(in.AuthorName, b.ChannelName, id))
			}
			continue
		}
		out, err := s.Store.FindOutboundDiscordLinkByPosted(ctx, b.ID, id)
		if err != nil {
			log.Warn("discord relay: find the deleted reply", zap.Error(err))
			continue
		}
		if out != nil && s.inChat(ctx, *target, out) {
			// The first part's id, so every part of a split reply gives the same note.
			s.edits.addNote(botID, b.ChatID, id, c, removedReplyNote(b.ChannelName, out.PostedMessageIDs[0]))
		}
	}
}

// inChat reports whether a link's What Iff message is in the binding's relay chat now: a binding
// pointed at another chat keeps its links, and the new chat never saw those messages. A link not
// yet attached to a message is a turn starting in this chat. A message deleted from the chat, or
// one that cannot be checked, gets no note.
func (s *Service) inChat(ctx context.Context, t models.DiscordBindingTarget, link *models.DiscordMessageLink) bool {
	if link.ChatMessageID == nil {
		return true
	}
	in, err := s.Store.ChatMessageInChat(ctx, *link.ChatMessageID, t.Binding.ChatID)
	if err != nil {
		s.Logger.Warn("discord relay: check the changed message's chat", zap.String("binding_id", t.Binding.ID.String()), zap.Error(err))
		return false
	}
	return in
}

// sentWithin reports whether a Discord message was sent less than d ago.
func sentWithin(id string, d time.Duration) bool {
	t, err := discordgo.SnowflakeTimestamp(id)
	return err == nil && time.Since(t) < d
}

// sentAt is " from <time>" for a Discord message id, or "" when the id carries no time.
func sentAt(id string) string {
	t, err := discordgo.SnowflakeTimestamp(id)
	if err != nil {
		return ""
	}
	return " from " + t.UTC().Format(noteTimeLayout)
}

// inChannel is " in #name" for the bound channel, or "" when its name is unknown: a relay chat
// can be bound to more than one channel.
func inChannel(channelName string) string {
	if channelName == "" {
		return ""
	}
	return " in #" + strings.TrimPrefix(channelName, "#")
}

// messageKey is the key of the notes about one Discord message: its latest edit, or its delete.
func messageKey(id string) string { return "message " + id }

// editNote tells the persona a message it has seen now reads differently. The new text is
// quoted (escaped onto one line), so it cannot pose as another line of the prompt.
func editNote(author, channelName string, msg InboundMessage, botUserID string) note {
	text := stripMention(msg.Content, botUserID)
	now := "It now has no text you can read."
	if text != "" {
		if r := []rune(text); len(r) > maxQuoteRunes {
			text = string(r[:maxQuoteRunes]) + "…"
		}
		now = fmt.Sprintf("It now reads: %q", text)
	}
	return note{key: messageKey(msg.ID), text: fmt.Sprintf("(Relay note: %s edited their Discord message%s%s, which you have already seen. %s)",
		speakerLabel(author), inChannel(channelName), sentAt(msg.ID), now)}
}

// deleteNote tells the persona a message it has seen was deleted. Discord does not say by whom:
// the author, or a moderator.
func deleteNote(author, channelName, id string) note {
	return note{key: messageKey(id), text: fmt.Sprintf("(Relay note: %s's Discord message%s%s was deleted. It is no longer in the channel.)",
		speakerLabel(author), inChannel(channelName), sentAt(id))}
}

// removedReplyNote tells the persona one of its replies was removed from Discord. Discord does
// not say by whom.
func removedReplyNote(channelName, firstPostedID string) note {
	return note{key: "reply " + firstPostedID, text: fmt.Sprintf("(Relay note: your Discord reply%s%s was removed from the channel.)",
		inChannel(channelName), sentAt(firstPostedID))}
}

// withNotes puts the chat's waiting notes above a turn's prompt.
func withNotes(notes []note, prompt string) string {
	if len(notes) == 0 {
		return prompt
	}
	texts := make([]string, 0, len(notes)+1)
	for _, n := range notes {
		texts = append(texts, n.text)
	}
	return strings.Join(append(texts, prompt), "\n")
}
