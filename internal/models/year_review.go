package models

import "github.com/google/uuid"

// YearInReview is one person's year with their personalities ("Your year"), for that person only.
// Dates are YYYY-MM-DD in Timezone. A part with nothing behind it is null, empty or zero, and the
// page leaves it out.
type YearInReview struct {
	Year     int    `json:"year"`
	Timezone string `json:"timezone"`
	// MessagesSent is what the person wrote; MessagesReceived is what they got back.
	MessagesSent     int `json:"messages_sent"`
	MessagesReceived int `json:"messages_received"`
	// ThreadsStarted counts threads created in the year that the person wrote in.
	ThreadsStarted int `json:"threads_started"`
	// DaysTalked counts days the person wrote on; Days has one entry for each, in order.
	DaysTalked    int         `json:"days_talked"`
	Days          []YearDay   `json:"days"`
	LongestStreak *YearStreak `json:"longest_streak"`
	BusiestDay    *YearDay    `json:"busiest_day"`
	// Hours is how many messages the person wrote in each hour of the day, 0 to 23.
	Hours           [24]int `json:"hours"`
	FavoriteHour    *int    `json:"favorite_hour"`
	FavoriteWeekday *int    `json:"favorite_weekday"` // 0 is Sunday
	// Personalities are the ones talked with most, at most five; PersonalityCount is all of them.
	Personalities    []YearPersonality `json:"personalities"`
	PersonalityCount int               `json:"personality_count"`
	FirstMessage     *YearFirstMessage `json:"first_message"`
	LongestThread    *YearThread       `json:"longest_thread"`
	Made             YearMade          `json:"made"`
	// HasEarlierYear says the person has threads from before this year.
	HasEarlierYear bool `json:"has_earlier_year"`
}

// YearDay is one day and the messages exchanged on it.
type YearDay struct {
	Date     string `json:"date"`
	Messages int    `json:"messages"`
}

// YearStreak is a run of days in a row that the person wrote on.
type YearStreak struct {
	Days  int    `json:"days"`
	Start string `json:"start"`
	End   string `json:"end"`
}

// YearPersonality is a personality the person talked with, with its portrait as the personality
// endpoints return it.
type YearPersonality struct {
	ID              uuid.UUID                   `json:"id"`
	Name            string                      `json:"name"`
	CoverImageID    *uuid.UUID                  `json:"cover_image_id"`
	CoverImageURL   *string                     `json:"cover_image_url"`
	ThumbnailCircle *PersonalityThumbnailCircle `json:"thumbnail_circle,omitempty"`
	AccentColor     *string                     `json:"accent_color,omitempty"`
	Messages        int                         `json:"messages"`
	FirstMessageOn  string                      `json:"first_message_on"`
}

// YearFirstMessage is the person's first message of the year. Only the date is set when it was
// written in a sandboxed thread: nothing on this page says what is in one.
type YearFirstMessage struct {
	Date            string     `json:"date"`
	ChatID          *uuid.UUID `json:"chat_id,omitempty"`
	ChatName        string     `json:"chat_name,omitempty"`
	PersonalityName string     `json:"personality_name,omitempty"`
	// Excerpt is the start of the person's own message, never of a reply.
	Excerpt string `json:"excerpt,omitempty"`
}

// YearThread is the thread with the most messages in the year. A sandboxed thread has no id or name.
type YearThread struct {
	ChatID   *uuid.UUID `json:"chat_id,omitempty"`
	Name     string     `json:"name,omitempty"`
	Messages int        `json:"messages"`
}

// YearMade counts what came out of the year and is still there.
type YearMade struct {
	Memories int `json:"memories"`
	Images   int `json:"images"`
	Files    int `json:"files"`
	Entities int `json:"entities"`
}
