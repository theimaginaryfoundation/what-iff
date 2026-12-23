package datastore

import (
	"bytes"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// yearExcerptRunes is the longest excerpt of the first message, before the ellipsis.
const yearExcerptRunes = 160

// yearMessageCount is how many messages one thread had in one quarter of an hour, by the personality
// that wrote the replies ("" on the person's own messages).
type yearMessageCount struct {
	chatID   uuid.UUID
	start    time.Time
	speaker  string
	sent     int
	received int
}

// yearThread is what the summary needs of a thread.
type yearThread struct {
	name        string
	createdAt   time.Time
	sandboxed   bool
	personality uuid.UUID // the one it is set to now; Nil for none
}

func yearThreads(chats []*ent.Chat) map[uuid.UUID]yearThread {
	out := make(map[uuid.UUID]yearThread, len(chats))
	for _, c := range chats {
		t := yearThread{name: c.Name, createdAt: c.CreatedAt, sandboxed: c.ContextScope == entchat.ContextScopeSandbox}
		if c.Edges.Personality != nil {
			t.personality = c.Edges.Personality.ID
		}
		out[c.ID] = t
	}
	return out
}

func yearPersonalityNames(people []*ent.Personality) map[uuid.UUID]string {
	out := make(map[uuid.UUID]string, len(people))
	for _, p := range people {
		out[p.ID] = p.Name
	}
	return out
}

// yearSummary is the review worked out from the counts, and what is needed to find the first message.
type yearSummary struct {
	review  *models.YearInReview
	loc     *time.Location
	threads map[uuid.UUID]yearThread
	names   map[uuid.UUID]string
	// firstSlot is the first quarter of an hour the person wrote in, firstChats the threads they
	// wrote in then, and speakers who they were talking with in each thread and slot.
	firstSlot  time.Time
	firstChats []uuid.UUID
	speakers   map[threadSlot]uuid.UUID
}

type threadSlot struct {
	chat  uuid.UUID
	start time.Time
}

func (s *yearSummary) firstSpeaker(chat uuid.UUID) uuid.UUID {
	return s.speakers[threadSlot{chat, s.firstSlot}]
}

// summarizeYear works the review out from the message counts, in loc. Days, hours and the streak
// follow what the person wrote, so a reply that arrives on its own does not make a day they talked;
// threads they never wrote in during the year (one a job reports into, say) are left out entirely.
//
// formerly maps the names replies carry that no personality has now to the one that wrote them, where
// that is known (yearFormerNames).
func summarizeYear(year int, loc *time.Location, counts []yearMessageCount, threads map[uuid.UUID]yearThread, names map[uuid.UUID]string, formerly map[string]uuid.UUID) *yearSummary {
	review := &models.YearInReview{Year: year, Timezone: loc.String(), Days: []models.YearDay{}, Personalities: []models.YearPersonality{}}
	s := &yearSummary{review: review, loc: loc, threads: threads, names: names}

	sentIn := map[uuid.UUID]int{}
	for _, c := range counts {
		sentIn[c.chatID] += c.sent
	}
	kept := counts[:0:0]
	for _, c := range counts {
		if _, known := threads[c.chatID]; known && sentIn[c.chatID] > 0 {
			kept = append(kept, c)
		}
	}
	// The database returns the rows in any order; everything below that breaks a tie relies on this one.
	sort.Slice(kept, func(i, j int) bool {
		if !kept[i].start.Equal(kept[j].start) {
			return kept[i].start.Before(kept[j].start)
		}
		if n := bytes.Compare(kept[i].chatID[:], kept[j].chatID[:]); n != 0 {
			return n < 0
		}
		return kept[i].speaker < kept[j].speaker
	})
	by := yearNames{byName: personalitiesByName(names), names: names, formerly: formerly}
	s.speakers = yearSpeakers(kept, threads, by)

	type day struct{ sent, all int }
	days := map[string]*day{}
	perThread := map[uuid.UUID]int{}
	people := map[uuid.UUID]*models.YearPersonality{}
	wroteTo := map[uuid.UUID]bool{}
	var weekdays [7]int

	for _, c := range kept {
		local := c.start.In(loc)
		date := local.Format(time.DateOnly)
		all := c.sent + c.received
		review.MessagesSent += c.sent
		review.MessagesReceived += c.received
		review.Hours[local.Hour()] += c.sent
		weekdays[local.Weekday()] += c.sent
		perThread[c.chatID] += all
		if days[date] == nil {
			days[date] = &day{}
		}
		days[date].sent += c.sent
		days[date].all += all

		if c.sent > 0 {
			if len(s.firstChats) == 0 {
				s.firstSlot = c.start
			}
			if c.start.Equal(s.firstSlot) {
				s.firstChats = append(s.firstChats, c.chatID)
			}
		}

		who := s.speakers[threadSlot{c.chatID, c.start}]
		if c.sent == 0 && nameKey(c.speaker) != "" {
			who = by.find(c.speaker, threads[c.chatID].personality)
		}
		if names[who] == "" { // no personality, one deleted since, or a name nobody has now
			continue
		}
		p := people[who]
		if p == nil {
			p = &models.YearPersonality{ID: who, Name: names[who], FirstMessageOn: date}
			people[who] = p
		}
		p.Messages += all
		wroteTo[who] = wroteTo[who] || c.sent > 0
	}

	for id := range perThread {
		if y := threads[id].createdAt.In(loc).Year(); y == year {
			review.ThreadsStarted++
		}
	}
	for date, n := range days {
		if n.sent > 0 {
			review.Days = append(review.Days, models.YearDay{Date: date, Messages: n.all})
		}
	}
	sort.Slice(review.Days, func(i, j int) bool { return review.Days[i].Date < review.Days[j].Date })
	review.DaysTalked = len(review.Days)
	for i, d := range review.Days {
		if review.BusiestDay == nil || d.Messages > review.BusiestDay.Messages {
			review.BusiestDay = &review.Days[i]
		}
	}
	review.LongestStreak = longestStreak(review.Days)
	review.FavoriteHour = largest(review.Hours[:])
	review.FavoriteWeekday = largest(weekdays[:])

	for id, p := range people {
		if wroteTo[id] {
			review.Personalities = append(review.Personalities, *p)
		}
	}
	sort.Slice(review.Personalities, func(i, j int) bool {
		a, b := review.Personalities[i], review.Personalities[j]
		if a.Messages != b.Messages {
			return a.Messages > b.Messages
		}
		if a.FirstMessageOn != b.FirstMessageOn {
			return a.FirstMessageOn < b.FirstMessageOn
		}
		return a.Name < b.Name
	})
	review.PersonalityCount = len(review.Personalities)
	if len(review.Personalities) > yearReviewTopPersonalities {
		review.Personalities = review.Personalities[:yearReviewTopPersonalities]
	}
	review.LongestThread = longestThread(perThread, threads)
	return s
}

// yearSpeakers says who the person was talking with in each thread and quarter of an hour: the
// personality that wrote the most replies there, so a thread that changed hands credits each one,
// or else the one the thread is set to. uuid.Nil when whoever replied cannot be told.
func yearSpeakers(counts []yearMessageCount, threads map[uuid.UUID]yearThread, by yearNames) map[threadSlot]uuid.UUID {
	out := make(map[threadSlot]uuid.UUID)
	most := map[threadSlot]int{}
	for _, c := range counts {
		at := threadSlot{c.chatID, c.start}
		if _, ok := out[at]; !ok {
			out[at] = threads[c.chatID].personality
		}
		if nameKey(c.speaker) != "" && c.received > most[at] {
			out[at], most[at] = by.find(c.speaker, threads[c.chatID].personality), c.received
		}
	}
	return out
}

// yearNames finds who wrote a reply from the name it carries, which is the one their personality had
// at the time.
type yearNames struct {
	names    map[uuid.UUID]string
	byName   map[string]uuid.UUID
	formerly map[string]uuid.UUID
}

// find returns uuid.Nil for a name it cannot place. The thread's own personality (own) is only the
// answer when it has that name: the thread may have been given to another since the reply.
func (y yearNames) find(name string, own uuid.UUID) uuid.UUID {
	key := nameKey(name)
	if id, ok := y.byName[key]; ok {
		return id
	}
	if nameKey(y.names[own]) == key { // a name two of them share
		return own
	}
	return y.formerly[key]
}

func nameKey(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

// unknownSpeakers lists the names on the replies that no personality has now.
func unknownSpeakers(counts []yearMessageCount, names map[uuid.UUID]string) []string {
	have := map[string]bool{"": true}
	for _, name := range names {
		have[nameKey(name)] = true
	}
	var out []string
	for _, c := range counts {
		if c.received > 0 && !have[nameKey(c.speaker)] {
			have[nameKey(c.speaker)] = true
			out = append(out, c.speaker)
		}
	}
	return out
}

// personalitiesByName finds a personality by its name. A name two of them share finds neither.
func personalitiesByName(names map[uuid.UUID]string) map[string]uuid.UUID {
	out := make(map[string]uuid.UUID, len(names))
	shared := map[string]bool{}
	for id, name := range names {
		key := nameKey(name)
		if _, taken := out[key]; taken {
			shared[key] = true
		}
		out[key] = id
	}
	for key := range shared {
		delete(out, key)
	}
	delete(out, "")
	return out
}

// longestStreak is the longest run of consecutive days, the earliest of equals.
func longestStreak(days []models.YearDay) *models.YearStreak {
	var best, run *models.YearStreak
	var last time.Time
	for _, d := range days {
		date, err := time.Parse(time.DateOnly, d.Date)
		if err != nil {
			continue
		}
		if run != nil && date.Equal(last.AddDate(0, 0, 1)) {
			run.Days, run.End = run.Days+1, d.Date
		} else {
			run = &models.YearStreak{Days: 1, Start: d.Date, End: d.Date}
		}
		last = date
		if best == nil || run.Days > best.Days {
			copied := *run
			best = &copied
		}
	}
	return best
}

// largest is the index of the largest count, the first of equals; nil when all are zero.
func largest(counts []int) *int {
	best := -1
	for i, n := range counts {
		if n > 0 && (best < 0 || n > counts[best]) {
			best = i
		}
	}
	if best < 0 {
		return nil
	}
	return &best
}

// longestThread is the thread with the most messages, the earliest started of equals. Whether it is
// sandboxed does not change which one it is, only whether the page may say so.
func longestThread(perThread map[uuid.UUID]int, threads map[uuid.UUID]yearThread) *models.YearThread {
	var best uuid.UUID
	for id, n := range perThread {
		if best == uuid.Nil || n > perThread[best] || (n == perThread[best] && threads[id].createdAt.Before(threads[best].createdAt)) {
			best = id
		}
	}
	if best == uuid.Nil {
		return nil
	}
	out := &models.YearThread{Messages: perThread[best]}
	if t := threads[best]; !t.sandboxed {
		out.ChatID, out.Name = &best, t.name
	}
	return out
}

// yearExcerpt is the start of a message on one line, cut at a word.
func yearExcerpt(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	r := []rune(text)
	if len(r) <= yearExcerptRunes {
		return text
	}
	cut := yearExcerptRunes
	for i := cut; i > yearExcerptRunes/2; i-- {
		if unicode.IsSpace(r[i]) {
			cut = i
			break
		}
	}
	return strings.TrimRight(string(r[:cut]), " ,.;:") + "…"
}
