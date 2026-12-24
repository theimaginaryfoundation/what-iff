package relaykit

import (
	"strings"
	"unicode/utf8"
)

// SplitText turns a reply into one or more messages of at most limit runes each,
// for a platform with a message length limit (Discord, Slack). Markdown tables,
// which neither renders, become code blocks first. Paragraphs (and whole code blocks) are packed together while
// they fit; a paragraph that is too long on its own is split on lines, and a line
// that is too long on its own is cut at a space. A code block that has to be
// split is closed at the end of one part and reopened, with its language, at the
// start of the next, so every part renders on its own.
func SplitText(text string, limit int) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.TrimSpace(TablesToCodeBlocks(text))
	if text == "" {
		return nil
	}
	var parts []string
	cur := ""
	for _, block := range splitBlocks(text) {
		joined := block
		if cur != "" {
			joined = cur + "\n\n" + block
		}
		if runeLen(joined) <= limit {
			cur = joined
			continue
		}
		if cur != "" {
			parts = append(parts, cur)
			cur = ""
		}
		if runeLen(block) <= limit {
			cur = block
			continue
		}
		pieces := splitLongBlock(block, limit)
		parts = append(parts, pieces[:len(pieces)-1]...)
		cur = pieces[len(pieces)-1]
	}
	if cur != "" {
		parts = append(parts, cur)
	}
	return parts
}

// splitBlocks separates text into paragraphs on blank lines, keeping each code
// block whole (blank lines inside a block do not split it).
func splitBlocks(text string) []string {
	var blocks []string
	var cur []string
	var code CodeBlock
	for _, line := range strings.Split(text, "\n") {
		if !code.Fence(line) && !code.Open() && strings.TrimSpace(line) == "" {
			if len(cur) > 0 {
				blocks = append(blocks, strings.Join(cur, "\n"))
				cur = nil
			}
			continue
		}
		cur = append(cur, line)
	}
	if len(cur) > 0 {
		blocks = append(blocks, strings.Join(cur, "\n"))
	}
	return blocks
}

// splitLongBlock splits one over-long block on lines, cutting single over-long
// lines, and carries an open code fence across parts. It always returns at least
// one part, and never one that only opens and closes a code block.
func splitLongBlock(block string, limit int) []string {
	var parts []string
	var cur strings.Builder
	var code CodeBlock
	fence := ""   // what the block we are inside is reopened with, or ""
	opening := "" // the fence cur starts with, if it starts with one

	flush := func() {
		body := strings.TrimRight(cur.String(), "\n")
		cur.Reset()
		if body == strings.TrimRight(opening, "\n") {
			cur.WriteString(opening) // nothing to post yet
			return
		}
		parts = append(parts, body+code.closing())
		opening = ""
		if fence != "" {
			opening = fence + "\n"
		}
		cur.WriteString(opening)
	}

	lines := strings.Split(block, "\n")
	for i, line := range lines {
		piece := line + "\n"
		after := code
		isFence := after.Fence(line)
		// A part cut after this line gets the closing fence of the block the line leaves open, in
		// place of the newline it ends in.
		fits := func(s string) bool {
			return runeLen(cur.String())+runeLen(strings.TrimSuffix(s, "\n"))+runeLen(after.closing()) <= limit
		}
		opens := isFence && after.Open()
		start := piece
		if opens {
			start = throughFirstCode(lines[i:])
		}
		if !fits(start) {
			flush()
		}
		// piece != "": a reopened fence and the closing one always leave room now (fenceOpening
		// keeps the reopened line short), but never spin on an empty piece if they did not.
		for piece != "" && !fits(piece) {
			room := limit - runeLen(cur.String()) - max(runeLen(code.closing()), runeLen(after.closing()))
			head, tail := cutRunes(piece, room)
			cur.WriteString(head)
			flush()
			piece = tail
		}
		cur.WriteString(piece)
		if isFence {
			fence = ""
			if opens {
				fence = fenceOpening(line)
				if cur.String() == line+"\n" {
					opening = cur.String()
				}
			}
		}
		code = after
	}
	if body := strings.TrimRight(cur.String(), "\n"); body != "" {
		parts = append(parts, body)
	}
	if len(parts) == 0 {
		parts = []string{""}
	}
	return parts
}

// throughFirstCode is an opening fence, lines[0], with the lines after it up to the first that is
// not blank. They go in one part: a fence at the end of one would be posted as an empty code block.
func throughFirstCode(lines []string) string {
	end := 1
	for end < len(lines)-1 && strings.TrimSpace(lines[end]) == "" {
		end++
	}
	return strings.Join(lines[:min(end+1, len(lines))], "\n")
}

// CodeBlock follows the fenced code blocks of a text read line by line. The zero value is outside
// one.
type CodeBlock struct {
	ticks int // the length of the fence that opened the block, 0 outside one
}

// Open reports whether the lines read so far end inside a code block.
func (c CodeBlock) Open() bool { return c.ticks > 0 }

// Fence reads the next line and reports whether it opens or closes a code block. "```npm test```"
// is code on one line, not an opening fence. A block is closed by a line that starts with at least
// as many backticks as opened it, whatever follows them: Discord and Slack end it there too.
func (c *CodeBlock) Fence(line string) bool {
	line = strings.TrimSpace(line)
	rest := strings.TrimLeft(line, "`")
	ticks := len(line) - len(rest)
	if ticks < max(3, c.ticks) || !c.Open() && strings.Contains(rest, "`") {
		return false
	}
	if c.Open() {
		c.ticks = 0
	} else {
		c.ticks = ticks
	}
	return true
}

// closing is what ends a part cut inside the block: its closing fence on a line of its own, or ""
// outside a block.
func (c CodeBlock) closing() string {
	if !c.Open() {
		return ""
	}
	return "\n" + strings.Repeat("`", c.ticks)
}

// maxFenceInfoRunes bounds the language tag a split code block is reopened with.
const maxFenceInfoRunes = 32

// fenceOpening is what a code block split across parts is reopened with: its backticks and,
// when it is a plain language tag, the tag. Not the whole opening line: a line about as long
// as the limit, repeated at the start of every part, would leave no room for the content, and
// the split would never finish.
func fenceOpening(line string) string {
	line = strings.TrimSpace(line)
	ticks := len(line) - len(strings.TrimLeft(line, "`"))
	info := strings.TrimSpace(line[ticks:])
	if info == "" || strings.ContainsAny(info, " \t`") || runeLen(info) > maxFenceInfoRunes {
		return line[:ticks]
	}
	return line[:ticks] + info
}

func runeLen(s string) int { return utf8.RuneCountInString(s) }

// cutRunes splits s so the head has at most n runes, preferring the last space
// in the second half of that window.
func cutRunes(s string, n int) (head, tail string) {
	if n <= 0 {
		n = 1
	}
	runes := []rune(s)
	if len(runes) <= n {
		return s, ""
	}
	cut := n
	for i := n; i > n/2; i-- {
		if runes[i-1] == ' ' {
			cut = i
			break
		}
	}
	return string(runes[:cut]), string(runes[cut:])
}

// TablesToCodeBlocks wraps runs of Markdown table rows (lines starting and ending
// with "|", with a separator row) in a code block, outside existing code blocks.
// Discord and Slack render neither tables nor their pipes, but both show code
// blocks in a fixed-width font.
func TablesToCodeBlocks(text string) string {
	lines := strings.Split(text, "\n")
	var out []string
	var code CodeBlock
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if code.Fence(line) {
			out = append(out, line)
			continue
		}
		if !code.Open() && isTableRow(line) && i+1 < len(lines) && isTableSeparator(lines[i+1]) {
			j := i
			for j < len(lines) && isTableRow(lines[j]) {
				j++
			}
			out = append(out, "```")
			out = append(out, lines[i:j]...)
			out = append(out, "```")
			i = j - 1
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func isTableRow(line string) bool {
	t := strings.TrimSpace(line)
	return len(t) >= 2 && strings.HasPrefix(t, "|") && strings.HasSuffix(t, "|")
}

func isTableSeparator(line string) bool {
	t := strings.TrimSpace(line)
	if !isTableRow(t) {
		return false
	}
	return strings.Trim(t, "|-: ") == ""
}
