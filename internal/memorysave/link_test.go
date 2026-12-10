package memorysave

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func known(titles ...string) []KnownEntity {
	out := make([]KnownEntity, len(titles))
	for i, t := range titles {
		out[i] = KnownEntity{Key: strings.ToLower(t), Title: t}
	}
	return out
}

func TestLinkMentions(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		text    string
		known   []KnownEntity
		exclude map[string]bool
		want    string
	}{
		{
			name:  "links the first mention only",
			text:  "Dana Lee runs Project Orchard; Project Orchard ships in May",
			known: known("Dana Lee", "Project Orchard"),
			want:  "[[Dana Lee]] runs [[Project Orchard]]; Project Orchard ships in May",
		},
		{
			name:  "keeps the reader's wording when it differs from the title",
			text:  "The Project orchard team",
			known: known("Project Orchard"),
			want:  "The [[Project Orchard|Project orchard]] team",
		},
		{
			name:  "a lower-case mention of a capitalised title waits for a capitalised one",
			text:  "dana lee and Dana Lee's team",
			known: known("Dana Lee"),
			want:  "dana lee and [[Dana Lee]]'s team",
		},
		{
			name:  "capitalised title is not linked from a lower-case word",
			text:  "Going home to see Alex",
			known: known("Home", "Alex"),
			want:  "Going home to see [[Alex]]",
		},
		{
			name:  "lower-case title matches any case",
			text:  "Tea preferences are noted",
			known: known("tea preferences"),
			want:  "[[tea preferences|Tea preferences]] are noted",
		},
		{
			name:  "whole words only",
			text:  "Alexandra met Alex's friend",
			known: known("Alex"),
			want:  "Alexandra met [[Alex]]'s friend",
		},
		{
			name:  "longest name wins over a name inside it",
			text:  "Dana Lee called Dana",
			known: known("Dana", "Dana Lee"),
			want:  "[[Dana Lee]] called [[Dana]]",
		},
		{
			name:    "excluded keys (own page, already linked) stay plain",
			text:    "Dana Lee works with Alex Rivera",
			known:   known("Dana Lee", "Alex Rivera"),
			exclude: map[string]bool{"dana lee": true},
			want:    "Dana Lee works with [[Alex Rivera]]",
		},
		{
			name:  "a hand-written link is not followed by an automatic one",
			text:  "[[Alex Rivera]] and Alex Rivera again",
			known: known("Alex Rivera"),
			want:  "[[Alex Rivera]] and Alex Rivera again",
		},
		{
			name:  "never inside code, links or URLs",
			text:  "run `Alex Rivera` or see [Alex Rivera](https://x.test/a) or https://x.test/Alex",
			known: known("Alex Rivera", "Alex"),
			want:  "run `Alex Rivera` or see [Alex Rivera](https://x.test/a) or https://x.test/Alex",
		},
		{
			name:  "a short name is not linked",
			text:  "Al went home",
			known: known("Al"),
			want:  "Al went home",
		},
		{
			name:  "titles that cannot sit inside a link are skipped",
			text:  "See a|b and x]y",
			known: []KnownEntity{{Key: "a|b", Title: "a|b"}, {Key: "x]y", Title: "x]y"}},
			want:  "See a|b and x]y",
		},
		{
			name:  "no known entities leaves the text alone",
			text:  "Dana Lee",
			known: nil,
			want:  "Dana Lee",
		},
		{
			name:  "extra spaces between the words still match",
			text:  "Dana   Lee moved",
			known: known("Dana Lee"),
			want:  "[[Dana Lee|Dana   Lee]] moved",
		},
		{
			name:  "at most MaxAutoLinks links",
			text:  "Aaa Bbb Ccc Ddd Eee Fff",
			known: known("Aaa", "Bbb", "Ccc", "Ddd", "Eee", "Fff"),
			want:  "[[Aaa]] [[Bbb]] [[Ccc]] [[Ddd]] Eee Fff",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, LinkMentions(tc.text, tc.known, tc.exclude))
		})
	}
}

func TestLinkMentions_Idempotent(t *testing.T) {
	t.Parallel()
	k := known("Dana Lee", "Project Orchard")
	once := LinkMentions("Dana Lee runs Project Orchard", k, nil)
	require.Equal(t, once, LinkMentions(once, k, nil))
}

func TestStripLinks(t *testing.T) {
	t.Parallel()
	require.Equal(t, "Dana Lee and Alex work", stripLinks("[[Dana Lee]] and [[Alex Rivera|Alex]] work"))
}
