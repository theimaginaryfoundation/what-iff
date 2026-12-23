package datastore

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/google/uuid"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/agententity"
	"github.com/theimaginaryfoundation/what-iff/ent/buzzagent"
	"github.com/theimaginaryfoundation/what-iff/ent/buzzbinding"
	"github.com/theimaginaryfoundation/what-iff/ent/buzzcommunity"
	"github.com/theimaginaryfoundation/what-iff/ent/buzzmessagelink"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	"github.com/theimaginaryfoundation/what-iff/ent/discordbinding"
	"github.com/theimaginaryfoundation/what-iff/ent/discordbot"
	"github.com/theimaginaryfoundation/what-iff/ent/discordmessagelink"
	entfileattachment "github.com/theimaginaryfoundation/what-iff/ent/fileattachment"
	entmemory "github.com/theimaginaryfoundation/what-iff/ent/memory"
	"github.com/theimaginaryfoundation/what-iff/ent/personality"
	"github.com/theimaginaryfoundation/what-iff/ent/personalityexpression"
	"github.com/theimaginaryfoundation/what-iff/ent/predicate"
	"github.com/theimaginaryfoundation/what-iff/ent/slackapp"
	"github.com/theimaginaryfoundation/what-iff/ent/slackbinding"
	"github.com/theimaginaryfoundation/what-iff/ent/slackmessagelink"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

// "Your year" (GET /user/year/{year}). One aggregate counts the year's messages per thread and
// quarter of an hour, without reading their text; the calendar, streak, hours and people are worked
// out from those rows in Go (year_review_summary.go), in the person's timezone. Doing the timezone
// in Go keeps one code path for Postgres and SQLite, and a quarter of an hour is the finest offset
// any timezone uses.

// ErrYearNotAvailable means the year is in the future, or has passed without a message.
var ErrYearNotAvailable = errors.New("no year in review for that year")

const (
	yearReviewSlot = 15 * time.Minute
	// yearReviewTopPersonalities is how many personalities the page introduces.
	yearReviewTopPersonalities = 5
	// yearReviewExcerptSource is how much of the first message is read to cut the excerpt from.
	yearReviewExcerptSource = 600
)

// GetYearInReview returns the user's year. tz is the browser's timezone, used when the account has
// none of its own; now decides which year is still running.
func (d *Datastore) GetYearInReview(ctx context.Context, userID uuid.UUID, year int, tz string, now time.Time) (*models.YearInReview, error) {
	if err := validateIANATimezone(tz); err != nil {
		return nil, err
	}
	loc, err := d.yearReviewLocation(ctx, userID, tz)
	if err != nil {
		return nil, err
	}
	thisYear := now.In(loc).Year()
	if year > thisYear {
		return nil, ErrYearNotAvailable
	}
	span := yearSpan{
		from: time.Date(year, time.January, 1, 0, 0, 0, 0, loc).UTC(),
		to:   time.Date(year+1, time.January, 1, 0, 0, 0, 0, loc).UTC(),
	}

	chats, err := d.dbClient.Chat.Query().
		Where(entchat.HasOwnerWith(user.ID(userID)), entchat.CreatedAtLT(span.to)).
		Select(entchat.FieldID, entchat.FieldName, entchat.FieldCreatedAt, entchat.FieldContextScope,
			entchat.FieldImportHash, entchat.FieldForkedFromMessageID).
		WithPersonality(func(q *ent.PersonalityQuery) { q.Select(personality.FieldID) }).
		All(ctx)
	if err != nil {
		return nil, fmt.Errorf("year in review: threads: %w", err)
	}
	people, err := d.dbClient.Personality.Query().
		Where(personality.HasUserWith(user.ID(userID))).
		Select(personality.FieldID, personality.FieldName).
		All(ctx)
	if err != nil {
		return nil, fmt.Errorf("year in review: personalities: %w", err)
	}
	conversation := yearConversation(userID, span, chats)
	counts, err := d.yearMessageCounts(ctx, conversation)
	if err != nil {
		return nil, err
	}

	names := yearPersonalityNames(people)
	formerly, err := d.yearFormerNames(ctx, userID, conversation, unknownSpeakers(counts, names))
	if err != nil {
		return nil, err
	}
	s := summarizeYear(year, loc, counts, yearThreads(chats), names, formerly)
	if s.review.MessagesSent == 0 && year < thisYear {
		return nil, ErrYearNotAvailable
	}
	for _, c := range chats {
		if c.CreatedAt.Before(span.from) {
			s.review.HasEarlierYear = true
			break
		}
	}
	if err := d.fillYearPersonalities(ctx, userID, s.review); err != nil {
		return nil, err
	}
	if err := d.fillYearFirstMessage(ctx, conversation, s); err != nil {
		return nil, err
	}
	if s.review.Made, err = d.yearMade(ctx, userID, span); err != nil {
		return nil, err
	}
	return s.review, nil
}

// yearSpan is the year as [from, to), in UTC: SQLite compares stored times as text.
type yearSpan struct{ from, to time.Time }

// yearReviewLocation picks the timezone the year is told in: the account's own; the one the browser
// last reported or sends now when the account's is still the default every account starts with,
// which says nothing about where the person lives; UTC when there is nothing usable.
func (d *Datastore) yearReviewLocation(ctx context.Context, userID uuid.UUID, tz string) (*time.Location, error) {
	u, err := d.dbClient.User.Query().
		Where(user.ID(userID)).
		Select(user.FieldTimezone, user.FieldCurrentTimezone).
		Only(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("year in review: timezone: %w", err)
	}
	order := []string{u.Timezone, u.CurrentTimezone, tz}
	if u.Timezone == user.DefaultTimezone {
		order = []string{u.CurrentTimezone, tz, u.Timezone}
	}
	for _, name := range order {
		if name = strings.TrimSpace(name); name == "" || !modeltypes.ValidTimezoneName(name) {
			continue
		}
		if loc, err := time.LoadLocation(name); err == nil {
			return loc, nil
		}
	}
	return time.UTC, nil
}

// yearConversation selects the year's messages between the person and their personalities. It
// leaves out:
//   - messages taken back or replaced by another try (superseded_at);
//   - replies written for a scheduled job, and lines posted by the scheduler or a webhook;
//   - what other people said in a linked channel, and the replies to them (channelMessages);
//   - the messages a branch copied from the thread it was branched from (branchCopies);
//   - imported conversations that came without dates (undatedImports). Every other imported message
//     keeps the date it was written on and counts there.
//
// Tool output and system prompts are never stored as messages, so there are none to leave out.
func yearConversation(userID uuid.UUID, span yearSpan, chats []*ent.Chat) []predicate.ChatMessage {
	where := []predicate.ChatMessage{
		chatmessage.HasChatWith(entchat.HasOwnerWith(user.ID(userID))),
		chatmessage.SentAtGTE(span.from),
		chatmessage.SentAtLT(span.to),
		chatmessage.SupersededAtIsNil(),
		chatmessage.JobRunIsNil(),
		chatmessage.Or(
			chatmessage.GenerationPersonalityIsNil(),
			chatmessage.GenerationPersonalityNotIn("system", "webhook"),
		),
		channelMessages(userID),
	}
	var branched, imported bool
	for _, c := range chats {
		branched = branched || c.ForkedFromMessageID != nil
		imported = imported || c.ImportHash != ""
	}
	// Most accounts have neither, and are spared the extra work.
	if branched {
		where = append(where, branchCopies(userID))
	}
	if imported {
		where = append(where, undatedImports(userID, span))
	}
	return where
}

// channelMessages leaves out messages that came from a Discord, Slack or Buzz channel, which any
// member may have written, and the replies to them. Discord direct messages are with the person.
func channelMessages(userID uuid.UUID) predicate.ChatMessage {
	type hop struct{ table, parent string } // a table, and its column that names the next one
	relays := [][]hop{
		{{discordmessagelink.Table, discordmessagelink.BindingColumn}, {discordbinding.Table, discordbinding.BotColumn}, {discordbot.Table, discordbot.OwnerColumn}},
		{{slackmessagelink.Table, slackmessagelink.BindingColumn}, {slackbinding.Table, slackbinding.AppColumn}, {slackapp.Table, slackapp.OwnerColumn}},
		{{buzzmessagelink.Table, buzzmessagelink.BindingColumn}, {buzzbinding.Table, buzzbinding.CommunityColumn}, {buzzcommunity.Table, buzzcommunity.AgentColumn}, {buzzagent.Table, buzzagent.OwnerColumn}},
	}
	return func(s *entsql.Selector) {
		b := entsql.Dialect(s.Dialect())
		for _, hops := range relays {
			link := b.Table(hops[0].table)
			q := b.Select(link.C(discordmessagelink.FieldChatMessageID)).From(link)
			prev := link
			for i, h := range hops[1:] {
				t := b.Table(h.table)
				q.Join(t).On(prev.C(hops[i].parent), t.C("id"))
				if h.table == discordbinding.Table {
					q.Where(entsql.EQ(t.C(discordbinding.FieldKind), string(discordbinding.KindChannel)))
				}
				prev = t
			}
			q.Where(entsql.And(
				entsql.EQ(prev.C(hops[len(hops)-1].parent), userID),
				entsql.NotNull(link.C(discordmessagelink.FieldChatMessageID)),
				entsql.Or(
					entsql.EQ(link.C(discordmessagelink.FieldDirection), string(discordmessagelink.DirectionInbound)),
					entsql.NotNull(link.C(discordmessagelink.FieldReplyToLinkID)),
				),
			))
			s.Where(entsql.NotIn(s.C(chatmessage.FieldID), q))
		}
	}
}

// branchCopies leaves out the messages a branch holds up to the one it was branched at: they are
// copies, with their original dates, of messages the first thread still has. Once that thread is
// deleted the copies are the only ones left, and they count.
func branchCopies(userID uuid.UUID) predicate.ChatMessage {
	return func(s *entsql.Selector) {
		b := entsql.Dialect(s.Dialect())
		branch, at := b.Table(entchat.Table).As("branch"), b.Table(chatmessage.Table).As("branched_at")
		s.Where(entsql.NotExists(b.Select(branch.C(entchat.FieldID)).From(branch).
			Join(at).On(branch.C(entchat.FieldForkedFromMessageID), at.C(chatmessage.FieldID)).
			Where(entsql.And(
				entsql.EQ(branch.C(entchat.OwnerColumn), userID),
				entsql.ColumnsEQ(branch.C(entchat.FieldID), s.C(chatmessage.ChatColumn)),
				entsql.ColumnsGTE(at.C(chatmessage.FieldSentAt), s.C(chatmessage.FieldSentAt)),
			))))
	}
}

// undatedImports leaves out imported conversations whose messages all fall within a second. That is
// what one without dates looks like: import gives it the time of the import, a microsecond apart.
func undatedImports(userID uuid.UUID, span yearSpan) predicate.ChatMessage {
	return func(s *entsql.Selector) {
		b := entsql.Dialect(s.Dialect())
		m, c := b.Table(chatmessage.Table).As("dated"), b.Table(entchat.Table).As("imported")
		epoch := epochSeconds(s.Dialect(), m.C(chatmessage.FieldSentAt))
		s.Where(entsql.NotIn(s.C(chatmessage.ChatColumn), b.Select(m.C(chatmessage.ChatColumn)).From(m).
			Join(c).On(m.C(chatmessage.ChatColumn), c.C(entchat.FieldID)).
			Where(entsql.And(
				entsql.EQ(c.C(entchat.OwnerColumn), userID),
				entsql.NotNull(c.C(entchat.FieldImportHash)),
				entsql.GTE(m.C(chatmessage.FieldSentAt), span.from),
				entsql.LT(m.C(chatmessage.FieldSentAt), span.to),
			)).
			GroupBy(m.C(chatmessage.ChatColumn)).
			Having(entsql.ExprP("COUNT(*) > 1 AND MAX("+epoch+") - MIN("+epoch+") < 1"))))
	}
}

// epochSeconds is a time column as seconds since 1970. SQLite holds times as UTC text, read up to
// the second so the format the driver wrote the rest in does not matter.
func epochSeconds(dialectName, column string) string {
	if dialectName == dialect.Postgres {
		return "EXTRACT(EPOCH FROM " + column + ")"
	}
	return "CAST(strftime('%s', substr(" + column + ", 1, 19)) AS INTEGER)"
}

// yearMessageCounts counts the messages that match per thread, quarter of an hour and replying
// personality.
func (d *Datastore) yearMessageCounts(ctx context.Context, where []predicate.ChatMessage) ([]yearMessageCount, error) {
	var rows []struct {
		ChatID   uuid.UUID `sql:"chat_id"`
		Slot     int64     `sql:"slot"`
		Speaker  string    `sql:"speaker"`
		Sent     int       `sql:"sent"`
		Received int       `sql:"received"`
	}
	err := d.dbClient.ChatMessage.Query().
		Where(where...).
		Modify(func(s *entsql.Selector) {
			origin := s.C(chatmessage.FieldOrigin)
			slot := fmt.Sprintf("CAST(FLOOR(%s / %d) AS BIGINT)", epochSeconds(s.Dialect(), s.C(chatmessage.FieldSentAt)), int(yearReviewSlot.Seconds()))
			if s.Dialect() != dialect.Postgres { // integer division, and FLOOR is optional in SQLite
				slot = fmt.Sprintf("%s / %d", epochSeconds(s.Dialect(), s.C(chatmessage.FieldSentAt)), int(yearReviewSlot.Seconds()))
			}
			s.Select(
				entsql.As(s.C(chatmessage.ChatColumn), "chat_id"),
				entsql.As(slot, "slot"),
				entsql.As("COALESCE("+s.C(chatmessage.FieldGenerationPersonality)+", '')", "speaker"),
				entsql.As(fmt.Sprintf("SUM(CASE WHEN %s = '%s' THEN 1 ELSE 0 END)", origin, chatmessage.OriginUser), "sent"),
				entsql.As(fmt.Sprintf("SUM(CASE WHEN %s = '%s' THEN 1 ELSE 0 END)", origin, chatmessage.OriginAssistant), "received"),
			).GroupBy("chat_id", "slot", "speaker")
		}).
		Scan(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("year in review: count messages: %w", err)
	}
	counts := make([]yearMessageCount, len(rows))
	for i, r := range rows {
		counts[i] = yearMessageCount{
			chatID: r.ChatID, start: time.Unix(r.Slot*int64(yearReviewSlot.Seconds()), 0).UTC(),
			speaker: r.Speaker, sent: r.Sent, received: r.Received,
		}
	}
	return counts, nil
}

// yearFormerNames says which personality wrote under each of these names, none of which is in use
// now. A reply stores only the name, but the expression it showed belongs to its personality and
// survives a rename. A name whose replies showed no expression, or those of two personalities, is
// left out: those replies are credited to nobody rather than to a guess.
func (d *Datastore) yearFormerNames(ctx context.Context, userID uuid.UUID, conversation []predicate.ChatMessage, speakers []string) (map[string]uuid.UUID, error) {
	if len(speakers) == 0 {
		return nil, nil
	}
	var rows []struct {
		Speaker       string    `sql:"speaker"`
		PersonalityID uuid.UUID `sql:"personality_id"`
	}
	err := d.dbClient.ChatMessage.Query().
		Where(conversation...).
		Where(
			chatmessage.GenerationPersonalityIn(speakers...),
			chatmessage.HasGenerationExpressionWith(personalityexpression.HasPersonalityWith(personality.HasUserWith(user.ID(userID)))),
		).
		Modify(func(s *entsql.Selector) {
			e := entsql.Dialect(s.Dialect()).Table(personalityexpression.Table).As("shown")
			s.Join(e).On(s.C(chatmessage.GenerationExpressionColumn), e.C(personalityexpression.FieldID))
			s.Select(
				entsql.As(s.C(chatmessage.FieldGenerationPersonality), "speaker"),
				entsql.As(e.C(personalityexpression.PersonalityColumn), "personality_id"),
			).Distinct()
		}).
		Scan(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("year in review: former names: %w", err)
	}
	out := make(map[string]uuid.UUID, len(rows))
	for _, r := range rows {
		key := nameKey(r.Speaker)
		if id, seen := out[key]; seen && id != r.PersonalityID {
			out[key] = uuid.Nil
			continue
		}
		out[key] = r.PersonalityID
	}
	return out, nil
}

// fillYearPersonalities adds the names and portraits of the personalities the review lists.
func (d *Datastore) fillYearPersonalities(ctx context.Context, userID uuid.UUID, review *models.YearInReview) error {
	ids := make([]uuid.UUID, len(review.Personalities))
	for i, p := range review.Personalities {
		ids[i] = p.ID
	}
	if len(ids) == 0 {
		return nil
	}
	onlyID := func(q *ent.FileAttachmentQuery) { q.Select(entfileattachment.FieldID) }
	rows, err := d.dbClient.Personality.Query().
		Where(personality.HasUserWith(user.ID(userID)), personality.IDIn(ids...)).
		Select(personality.FieldID, personality.FieldName, personality.FieldAccentColor, personality.FieldThumbnailCircle).
		WithCoverImage(onlyID).
		WithExpressions(func(q *ent.PersonalityExpressionQuery) { q.WithImage(onlyID) }).
		All(ctx)
	if err != nil {
		return fmt.Errorf("year in review: portraits: %w", err)
	}
	byID := make(map[uuid.UUID]*models.Personality, len(rows))
	for _, r := range rows {
		byID[r.ID] = toPersonalityModel(r)
	}
	for i := range review.Personalities {
		p := &review.Personalities[i]
		if m := byID[p.ID]; m != nil {
			p.Name, p.CoverImageID, p.CoverImageURL = m.Name, m.CoverImageID, m.CoverImageURL
			p.ThumbnailCircle, p.AccentColor = m.ThumbnailCircle, m.AccentColor
		}
	}
	return nil
}

// fillYearFirstMessage finds the person's first message of the year, in the first quarter of an
// hour they wrote in, and reads the start of it unless it is one the page should not quote.
func (d *Datastore) fillYearFirstMessage(ctx context.Context, where []predicate.ChatMessage, s *yearSummary) error {
	if len(s.firstChats) == 0 {
		return nil
	}
	first, err := d.dbClient.ChatMessage.Query().
		Where(where...).
		Where(
			chatmessage.HasChatWith(entchat.IDIn(s.firstChats...)),
			chatmessage.OriginEQ(chatmessage.OriginUser),
			chatmessage.SentAtLT(s.firstSlot.Add(yearReviewSlot)),
		).
		Order(ent.Asc(chatmessage.FieldSentAt), ent.Asc(chatmessage.FieldID)).
		Select(chatmessage.FieldID, chatmessage.FieldSentAt, chatmessage.FieldExcludeFromMemory).
		WithChat(func(q *ent.ChatQuery) { q.Select(entchat.FieldID) }).
		First(ctx)
	if ent.IsNotFound(err) {
		return nil // deleted since it was counted
	}
	if err != nil {
		return fmt.Errorf("year in review: first message: %w", err)
	}
	out := &models.YearFirstMessage{Date: first.SentAt.In(s.loc).Format(time.DateOnly)}
	s.review.FirstMessage = out
	chat := first.Edges.Chat
	if chat == nil {
		return nil
	}
	thread := s.threads[chat.ID]
	if thread.sandboxed {
		return nil
	}
	out.ChatID, out.ChatName = &chat.ID, thread.name
	out.PersonalityName = s.names[s.firstSpeaker(chat.ID)]

	// A message sent with memory saving off was meant to stay in its thread, and one from a direct
	// message is stored with a line saying where it came from.
	if first.ExcludeFromMemory != nil && *first.ExcludeFromMemory {
		return nil
	}
	relayed, err := d.dbClient.DiscordMessageLink.Query().Where(discordmessagelink.ChatMessageID(first.ID)).Exist(ctx)
	if err != nil {
		return fmt.Errorf("year in review: first message source: %w", err)
	}
	if relayed {
		return nil
	}
	var text []struct {
		Start string `sql:"start"`
	}
	err = d.dbClient.ChatMessage.Query().
		Where(chatmessage.ID(first.ID)).
		Modify(func(q *entsql.Selector) {
			q.Select(entsql.As(fmt.Sprintf("SUBSTR(%s, 1, %d)", q.C(chatmessage.FieldMessage), yearReviewExcerptSource), "start"))
		}).
		Scan(ctx, &text)
	if err != nil {
		return fmt.Errorf("year in review: first message text: %w", err)
	}
	if len(text) > 0 {
		out.Excerpt = yearExcerpt(text[0].Start)
	}
	return nil
}

// yearMade counts what was made in the year and still exists. Job runs are not among them: their
// log keeps a day (agent_job_runs), and replies only started naming their job late in 2026.
func (d *Datastore) yearMade(ctx context.Context, userID uuid.UUID, span yearSpan) (made models.YearMade, err error) {
	// Account memories only: a branch copies its thread's own memories, which would count twice.
	if made.Memories, err = d.dbClient.Memory.Query().Where(
		entmemory.OwnerID(userID),
		entmemory.StatusEQ(entmemory.StatusActive),
		entmemory.ScopeEQ(entmemory.ScopeUser),
		entmemory.CreatedAtGTE(span.from), entmemory.CreatedAtLT(span.to),
	).Count(ctx); err != nil {
		return made, fmt.Errorf("year in review: memories: %w", err)
	}

	isImage := entfileattachment.FileTypeHasPrefix(models.ImageMIMEPrefix)
	files := func(extra ...predicate.FileAttachment) (int, error) {
		return d.dbClient.FileAttachment.Query().Where(
			entfileattachment.HasOwnerWith(user.ID(userID)),
			entfileattachment.CreatedAtGTE(span.from), entfileattachment.CreatedAtLT(span.to),
			entfileattachment.ContextOnly(false),
			excludeReferenceCopies(),
		).Where(extra...).Count(ctx)
	}
	// Pictures that came with a reply. Portraits and expressions, made a sheet at a time, are not
	// something the two of you made in conversation.
	if made.Images, err = files(isImage, entfileattachment.HasChatMessageWith(chatmessage.OriginEQ(chatmessage.OriginAssistant))); err != nil {
		return made, fmt.Errorf("year in review: images: %w", err)
	}
	if made.Files, err = files(entfileattachment.Not(isImage), entfileattachment.OriginEQ(entfileattachment.OriginAgent)); err != nil {
		return made, fmt.Errorf("year in review: files: %w", err)
	}

	if made.Entities, err = d.dbClient.AgentEntity.Query().Where(
		agententity.HasOwnerWith(user.ID(userID)),
		agententity.ArchivedAtIsNil(),
		agententity.CreatedAtGTE(span.from), agententity.CreatedAtLT(span.to),
	).Count(ctx); err != nil {
		return made, fmt.Errorf("year in review: entities: %w", err)
	}
	return made, nil
}
