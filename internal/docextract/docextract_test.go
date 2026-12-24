package docextract

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func read(t *testing.T, name string, data []byte) string {
	t.Helper()
	got, err := Extract(context.Background(), "", name, data)
	require.NoError(t, err)
	return got.Text
}

func TestKindOf(t *testing.T) {
	for _, tc := range []struct {
		name, contentType string
		want              Kind
	}{
		{"Report.DOCX", "", KindDOCX},
		{"a.xlsx", "application/octet-stream", KindXLSX},
		{"deck", "application/vnd.openxmlformats-officedocument.presentationml.presentation; charset=binary", KindPPTX},
		{"nb.ipynb", "application/json", KindIPYNB},
		{"old.doc", "application/msword", ""},
		{"macro.xlsm", "", ""},
		{"notes.md", "text/markdown", ""},
	} {
		got, ok := KindOf(tc.name, tc.contentType)
		require.Equal(t, tc.want, got, tc.name)
		require.Equal(t, tc.want != "", ok, tc.name)
	}
}

func TestExtractDOCX(t *testing.T) {
	require.Equal(t, `# Lease

# Terms

The rent is 900 & due[^2]

1. First
  1.a Inner
  1.b Inner two
2. Second
- Bullet

Item	Cost
Heating and water	80 EUR

In a box

End

[^2]: Before the 5th.`, read(t, "a.docx", sampleDOCX(t)))
}

func TestExtractXLSX(t *testing.T) {
	got, err := Extract(context.Background(), "", "a.xlsx", sampleXLSX(t))
	require.NoError(t, err)
	require.True(t, got.Truncated, "column ZZ is past the columns read")
	require.Equal(t, "## Budget\n"+
		"Item\t\tDue on\n"+
		"Rent (flat)\t0.3\t2026-01-01\t2026-01-02\t2026-01-01 12:00:00\n"+
		"\n"+
		"7\t=NOW()\tTRUE\t#DIV/0!\n"+
		"[Rows 5 to 89 are empty.]\n"+
		"12\n"+
		"[This sheet has more than 256 columns; the rest are not shown.]\n"+
		"\n## Notes (hidden sheet)\nfirst\t2", got.Text)
}

func TestExtractPPTX(t *testing.T) {
	require.Equal(t, `## Slide 1: Results
Growth
  Up 4%
Q1	10

Speaker notes:
Thank the team

## Slide 2 (hidden)
Last words`, read(t, "a.pptx", samplePPTX(t)))
}

func TestExtractIPYNB(t *testing.T) {
	require.Equal(t, "## Cell 1 (markdown)\n# Plan\nRead the data\n\n## Cell 2 (code)\n```python\nprint(1)\n```\n"+
		"\nOutput:\n```\n1\n```\n\nOutput:\n```\n[a picture]\n```\n\nOutput:\n```\nxy\n```\n\nOutput:\n```\nValueError: bad\n```\n"+
		"\n## Cell 3 (code)", read(t, "a.ipynb", []byte(sampleIPYNB)))
}

func TestFencedOutgrowsBackticksInTheText(t *testing.T) {
	require.Equal(t, "````\na ``` b\n````", fenced("a ``` b", ""))
}

func TestNumberFormats(t *testing.T) {
	for code, want := range map[string]numberFormat{
		"General": formatPlain, "0.00": formatPlain, `#,##0 "days"`: formatPlain, `0\d`: formatPlain, "[Red]0.0": formatPlain,
		"yyyy-mm-dd": formatDate, "mmm-yy": formatDate, "h:mm AM/PM": formatTime, "mm:ss.0": formatTime,
		"m/d/yy h:mm": formatDateTime, "[h]:mm:ss": formatDuration, `[$-409]d mmm;@`: formatDate, `0"unclosed d`: formatPlain, "[unclosed d": formatPlain,
	} {
		require.Equal(t, want, parseNumberFormat(code), code)
	}
	for _, tc := range []struct {
		value  string
		format numberFormat
		dates  dateSystem
		want   string
	}{
		{"1", formatDate, date1900, "1900-01-01"},
		{"61", formatDate, date1900, "1900-03-01"},
		{"0", formatDate, date1904, "1904-01-01"},
		{"0.75", formatTime, date1900, "18:00:00"},
		{"1.5", formatDuration, date1900, "36:00:00"},
		{"-1", formatDate, date1900, "-1"},
		{"1e300", formatDate, date1900, "1e300"},
		{"NaN", formatDate, date1900, "NaN"},
		{"12345678901234567890", formatPlain, date1900, "1.23456789012346e+19"},
		{"n/a", formatPlain, date1900, "n/a"},
	} {
		require.Equal(t, tc.want, formatNumber(tc.value, tc.format, tc.dates), tc.value)
	}
}

func TestListNumbers(t *testing.T) {
	require.Equal(t, "xiv", listNumber(14, "lowerRoman"))
	require.Equal(t, "BB", listNumber(28, "upperLetter"))
	require.Equal(t, "5000", listNumber(5000, "upperRoman"))
}

func TestExtractRefusesWhatItCannotRead(t *testing.T) {
	good := sampleDOCX(t)
	var nested strings.Builder
	nested.WriteString(strings.Repeat("<w:x>", 300) + strings.Repeat("</w:x>", 300))
	for name, tc := range map[string]struct {
		file string
		data []byte
		want error
	}{
		"another type":       {"a.doc", good, ErrUnsupported},
		"not a zip":          {"a.docx", []byte("hello"), ErrMalformed},
		"empty":              {"a.docx", nil, ErrMalformed},
		"cut short":          {"a.docx", good[:len(good)/2], ErrMalformed},
		"another Office app": {"a.xlsx", good, ErrMalformed},
		"password-protected": {"a.docx", []byte("\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1rest"), ErrProtected},
		"over the size cap":  {"a.docx", make([]byte, defaultLimits.input+1), ErrTooLarge},
		"nested too deep":    {"a.docx", docxOf(t, nested.String()), ErrTooLarge},
		"broken XML":         {"a.docx", zipOf(t, "word/document.xml", "<w:document><w:p>"), ErrMalformed},
		"DTD with entities": {"a.docx", zipOf(t, "word/document.xml",
			`<!DOCTYPE x [<!ENTITY a "aaaaaaaaaa"><!ENTITY b "&a;&a;&a;&a;">]><w:document><w:p><w:r><w:t>&b;</w:t></w:r></w:p></w:document>`), ErrMalformed},
		"external entity": {"a.docx", zipOf(t, "word/document.xml",
			`<!DOCTYPE x SYSTEM "file:///etc/passwd"><w:document/>`), ErrMalformed},
		"notebook that is not JSON": {"a.ipynb", []byte("{"), ErrMalformed},
		"JSON that is no notebook":  {"a.ipynb", []byte(`{"a":1}`), ErrMalformed},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := Extract(context.Background(), "", tc.file, tc.data)
			require.ErrorIs(t, err, tc.want)
			require.Empty(t, got.Text)
			require.Equal(t, tc.want.Error(), Reason(err))
		})
	}
}

// A relationship can name any path; only the parts this package knows are read.
func TestExtractReadsOnlyKnownParts(t *testing.T) {
	data := zipOf(t,
		"xl/workbook.xml", `<workbook `+sheetNS+`><sheets><sheet name="S" r:id="rId1"/><sheet name="T" r:id="rId2"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels", relsHead+`<Relationship Id="rId1" Target="../secret.xml"/><Relationship Id="rId2" Target="https://example.com/s.xml" TargetMode="External"/></Relationships>`,
		"secret.xml", `<worksheet><sheetData><row><c><v>42</v></c></row></sheetData></worksheet>`)
	require.Empty(t, read(t, "a.xlsx", data))
}

func TestExtractLimits(t *testing.T) {
	small := func(change func(*limits)) limits {
		lim := defaultLimits
		change(&lim)
		return lim
	}
	long := docxOf(t, strings.Repeat(para("", strings.Repeat("word ", 20)), 200))
	ctx := context.Background()

	t.Run("output", func(t *testing.T) {
		got, err := extract(ctx, KindDOCX, long, small(func(l *limits) { l.output = 1000 }))
		require.NoError(t, err)
		require.True(t, got.Truncated)
		require.LessOrEqual(t, len(got.Text), 1000)
		require.NotEmpty(t, got.Text)
	})
	t.Run("entries", func(t *testing.T) {
		_, err := extract(ctx, KindDOCX, sampleDOCX(t), small(func(l *limits) { l.entries = 3 }))
		require.ErrorIs(t, err, ErrTooLarge)
	})
	t.Run("one entry", func(t *testing.T) {
		_, err := extract(ctx, KindDOCX, long, small(func(l *limits) { l.entry = 1000 }))
		require.ErrorIs(t, err, ErrTooLarge)
	})
	t.Run("all entries", func(t *testing.T) {
		_, err := extract(ctx, KindDOCX, sampleDOCX(t), small(func(l *limits) { l.total = 1000 }))
		require.ErrorIs(t, err, ErrTooLarge)
	})
	t.Run("one token", func(t *testing.T) {
		data := docxOf(t, para("", strings.Repeat("a", 100_000)))
		_, err := extract(ctx, KindDOCX, data, small(func(l *limits) { l.token = 50_000 }))
		require.ErrorIs(t, err, ErrTooLarge)
	})
	t.Run("shared strings", func(t *testing.T) {
		got, err := extract(ctx, KindXLSX, sampleXLSX(t), small(func(l *limits) { l.retained = 25 }))
		require.NoError(t, err)
		require.True(t, got.Truncated)
		require.Contains(t, got.Text, "Item")
		require.NotContains(t, got.Text, "Rent")
	})
}

// A long first sheet leaves room for the ones after it.
func TestExtractSharesTheOutputBetweenSheets(t *testing.T) {
	rows := strings.Repeat(`<row><c t="str"><v>`+strings.Repeat("x", 100)+`</v></c></row>`, 100)
	data := zipOf(t,
		"xl/workbook.xml", `<workbook `+sheetNS+`><sheets><sheet name="Long" r:id="rId1"/><sheet name="Short" r:id="rId2"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels", relsHead+`<Relationship Id="rId1" Target="worksheets/sheet1.xml"/><Relationship Id="rId2" Target="worksheets/sheet2.xml"/></Relationships>`,
		"xl/worksheets/sheet1.xml", `<worksheet><sheetData>`+rows+`</sheetData></worksheet>`,
		"xl/worksheets/sheet2.xml", `<worksheet><sheetData><row><c><v>42</v></c></row></sheetData></worksheet>`)
	lim := defaultLimits
	lim.output = 4000
	got, err := extract(context.Background(), KindXLSX, data, lim)
	require.NoError(t, err)
	require.True(t, got.Truncated)
	require.Contains(t, got.Text, "[There are more rows in this sheet, from row 20 on, than can be shown.]")
	require.True(t, strings.HasSuffix(got.Text, "## Short\n42"), got.Text)
}

// A few hundred kilobytes that unpack to gigabytes are refused, and soon.
func TestExtractZipBomb(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a large file")
	}
	bomb := docxOf(t, para("", strings.Repeat("a", 200<<20)))
	require.Less(t, len(bomb), 1<<20)
	start := time.Now()
	_, err := Extract(context.Background(), docxType, "bomb", bomb)
	require.ErrorIs(t, err, ErrTooLarge)
	require.Less(t, time.Since(start), 5*time.Second)

	// The size in the header is the file's word: with a false one the entry ends where it says.
	size := []byte{0x00, 0x00, 0x80, 0x0c}
	at := bytes.LastIndex(bomb, []byte("word/document.xml")) - 46 + 24
	copy(bomb[at:], size)
	_, err = Extract(context.Background(), docxType, "bomb", bomb)
	require.Error(t, err)
}

func TestExtractHonoursTheContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Extract(ctx, "", "cancelled.docx", docxOf(t, para("", "cancelled")))
	require.ErrorIs(t, err, context.Canceled)

	ctx, cancel = context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	_, err = Extract(ctx, "", "late.docx", docxOf(t, para("", "late")))
	require.ErrorIs(t, err, ErrTimeout)
}

// expiring is a context whose deadline passes after a number of looks at it.
type expiring struct {
	context.Context
	left int
}

func (c *expiring) Err() error {
	if c.left--; c.left < 0 {
		return context.DeadlineExceeded
	}
	return nil
}

func TestExtractKeepsWhatItReadBeforeTimeRanOut(t *testing.T) {
	data := docxOf(t, strings.Repeat(para("", strings.Repeat("word ", 20)), 5000))
	got, err := extract(&expiring{Context: context.Background(), left: 40}, KindDOCX, data, defaultLimits)
	require.NoError(t, err)
	require.True(t, got.Truncated)
	require.NotEmpty(t, got.Text)
}

func TestLongLinesAreBroken(t *testing.T) {
	text := read(t, "a.docx", docxOf(t, para("", strings.Repeat("word ", 5000))))
	lines := strings.Split(text, "\n")
	require.Greater(t, len(lines), 2)
	for _, l := range lines {
		require.LessOrEqual(t, len(l), maxLineBytes)
		require.True(t, strings.HasPrefix(l, "word"), "broken at a space")
	}
	require.Equal(t, 5000, strings.Count(text, "word"))
}

func TestResultCacheDropsTheOldest(t *testing.T) {
	c := &resultCache{results: map[cacheKey]Text{}}
	key := func(i int) cacheKey { return cacheKey{kind: KindDOCX, sum: [32]byte{byte(i)}} }
	for i := 1; i <= recentSize+1; i++ {
		c.put(key(i), Text{Text: fmt.Sprint(i)})
		c.put(key(i), Text{Text: "again"})
	}
	_, ok := c.get(key(1))
	require.False(t, ok)
	got, ok := c.get(key(2))
	require.True(t, ok)
	require.Equal(t, "2", got.Text)
	require.Len(t, c.results, recentSize)
}

// FuzzExtract checks that no input makes a reader panic, run on, take much memory, or go over the
// output limit.
func FuzzExtract(f *testing.F) {
	kinds := []Kind{KindDOCX, KindXLSX, KindPPTX, KindIPYNB}
	f.Add(uint8(0), sampleDOCX(f))
	f.Add(uint8(1), sampleXLSX(f))
	f.Add(uint8(2), samplePPTX(f))
	f.Add(uint8(3), []byte(sampleIPYNB))
	lim := defaultLimits
	lim.output, lim.entry, lim.total = 64<<10, 1<<20, 4<<20
	f.Fuzz(func(t *testing.T, kind uint8, data []byte) {
		checkFuzzed(t, kinds[int(kind)%len(kinds)], data, lim)
	})
}

// FuzzXMLParts puts the input where the readers look, past the zip's checksums.
func FuzzXMLParts(f *testing.F) {
	f.Add(docxBody(para("", "x")), `<w:numbering/>`)
	f.Add(`<worksheet><sheetData><row r="9"><c r="XFD9" s="1"><v>1e9</v></c></row></sheetData></worksheet>`, `<styleSheet><cellXfs><xf numFmtId="14"/></cellXfs></styleSheet>`)
	f.Add(`<p:sld><p:sp><a:p><a:t>x</a:t></a:p></p:sp></p:sld>`, relsHead+`</Relationships>`)
	lim := defaultLimits
	lim.output = 64 << 10
	f.Fuzz(func(t *testing.T, main, side string) {
		checkFuzzed(t, KindDOCX, zipOf(t, "word/document.xml", main, "word/numbering.xml", side, "word/styles.xml", side, "word/footnotes.xml", main), lim)
		checkFuzzed(t, KindXLSX, zipOf(t, "xl/workbook.xml", `<workbook `+sheetNS+`><sheets><sheet name="S" r:id="1"/></sheets></workbook>`,
			"xl/_rels/workbook.xml.rels", relsHead+`<Relationship Id="1" Target="worksheets/s.xml"/></Relationships>`,
			"xl/worksheets/s.xml", main, "xl/styles.xml", side, "xl/sharedStrings.xml", side), lim)
		checkFuzzed(t, KindPPTX, zipOf(t, "ppt/presentation.xml", `<p:presentation `+slideNS+`><p:sldId r:id="1"/></p:presentation>`,
			"ppt/_rels/presentation.xml.rels", relsHead+`<Relationship Id="1" Target="slides/s.xml"/></Relationships>`,
			"ppt/slides/s.xml", main, "ppt/slides/_rels/s.xml.rels", side), lim)
	})
}

func checkFuzzed(t *testing.T, kind Kind, data []byte, lim limits) {
	t.Helper()
	start := time.Now()
	var (
		got Text
		err error
	)
	used := allocated(func() { got, err = extract(context.Background(), kind, data, lim) })
	if used > 256<<20 {
		t.Fatalf("%d bytes allocated for a file of %d", used, len(data))
	}
	if err != nil && strings.Contains(err.Error(), "panic") {
		t.Fatal(err)
	}
	if len(got.Text) > lim.output {
		t.Fatalf("%d bytes of text", len(got.Text))
	}
	if strings.ContainsRune(got.Text, 0) {
		t.Fatal("NUL in the text")
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("took %s", d)
	}
}
