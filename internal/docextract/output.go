package docextract

import (
	"errors"
	"strings"
	"unicode/utf8"
)

// errFull stops a reader once the output limit is reached; the text so far is the result.
var errFull = errors.New("output limit reached")

// maxLineBytes is the longest line written. A longer one (a paragraph pages long, a wide row) is
// broken at a space, because the tools that page through a file do so by whole lines.
const maxLineBytes = 8000

// maxColumns is how many columns of a table or sheet are read. Word and PowerPoint allow far fewer;
// Excel allows 16,384, and one value in the last of them would make every row that long.
const maxColumns = 256

// output collects the extracted text up to a limit.
type output struct {
	b         strings.Builder
	max       int
	truncated bool
}

func newOutput(limit int) *output { return &output{max: limit} }

func (o *output) empty() bool    { return o.b.Len() == 0 }
func (o *output) left() int      { return o.max - o.b.Len() }
func (o *output) String() string { return strings.TrimSpace(o.b.String()) }

// line writes s and a line feed. s may hold line feeds of its own.
func (o *output) line(s string) error {
	for part := range strings.SplitSeq(clean(s), "\n") {
		for len(part) > maxLineBytes {
			cut := lineCut(part, maxLineBytes)
			if err := o.write(part[:cut]); err != nil {
				return err
			}
			part = strings.TrimPrefix(part[cut:], " ")
		}
		if err := o.write(strings.TrimRight(part, " \t")); err != nil {
			return err
		}
	}
	return nil
}

func (o *output) write(line string) error {
	if len(line)+1 > o.left() {
		if room := o.left() - 1; room > 0 {
			o.b.WriteString(line[:runeCut(line, room)])
			o.b.WriteByte('\n')
		}
		o.truncated = true
		return errFull
	}
	o.b.WriteString(line)
	o.b.WriteByte('\n')
	return nil
}

// runeCut is the largest index up to n that does not split a character of s.
func runeCut(s string, n int) int {
	n = min(n, len(s))
	for n > 0 && n < len(s) && !utf8.RuneStart(s[n]) {
		n--
	}
	return n
}

// lineCut is where to break s so that the first part has at most n bytes: at its last space when
// there is one in the second half, else between two characters.
func lineCut(s string, n int) int {
	n = runeCut(s, n)
	if i := strings.LastIndexByte(s[:n], ' '); i > n/2 {
		return i
	}
	return n
}

// clean is s as valid UTF-8 without control characters other than tab and line feed. The database
// refuses a NUL in text, and notebooks can hold one.
func clean(s string) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\r\n", "\n")
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n':
			return r
		case r == '\r' || r == '\u2028' || r == '\u2029':
			return '\n'
		case r < 0x20 || r >= 0x7f && r < 0xa0 || r == '\uFFFE' || r == '\uFFFF':
			return -1
		}
		return r
	}, s)
}

// oneLine is s on one line with runs of white space made one space, for a table cell or a title.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// tsvRow joins cells with tabs, without the empty ones at the end.
func tsvRow(cells []string) string {
	n := len(cells)
	for n > 0 && cells[n-1] == "" {
		n--
	}
	return strings.Join(cells[:n], "\t")
}
