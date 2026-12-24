package docextract

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// allocated is how many bytes fn allocates in all, freed or not.
func allocated(fn func()) int {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	return int(after.TotalAlloc - before.TotalAlloc)
}

// readWithin extracts data and fails when that allocates more than most bytes.
func readWithin(t *testing.T, kind Kind, data []byte, most int) (Text, error) {
	t.Helper()
	var (
		got Text
		err error
	)
	used := allocated(func() { got, err = extract(context.Background(), kind, data, defaultLimits) })
	t.Logf("%d bytes allocated for a file of %d", used, len(data))
	if !raceEnabled {
		// The race detector makes sync.Pool drop the JSON decoders kept for reuse at random.
		require.Less(t, used, most)
	}
	return got, err
}

func oneSheet(t *testing.T, rows, shared string) []byte {
	return zipOf(t,
		"xl/workbook.xml", `<workbook `+sheetNS+`><sheets><sheet name="S" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels", relsHead+`<Relationship Id="rId1" Target="worksheets/sheet1.xml"/></Relationships>`,
		"xl/sharedStrings.xml", `<sst>`+shared+`</sst>`,
		"xl/worksheets/sheet1.xml", `<worksheet><sheetData>`+rows+`</sheetData></worksheet>`)
}

// Cells share one copy of a text, so a row can stand for far more text than the file holds.
func TestARowOfLongSharedTextsStopsAtTheRoomThatIsLeft(t *testing.T) {
	row := `<row>` + strings.Repeat(`<c t="s"><v>0</v></c>`, maxColumns) + `</row>`
	data := oneSheet(t, `<row><c><v>7</v></c></row>`+row+`<row><c><v>8</v></c></row>`, `<si><t>`+strings.Repeat("x", 1<<20)+`</t></si>`)
	got, err := readWithin(t, KindXLSX, data, 40<<20)
	require.NoError(t, err)
	require.True(t, got.Truncated)
	require.Equal(t, "## S\n7\n[There are more rows in this sheet, from row 2 on, than can be shown.]", got.Text)
}

// The same column given twice in a row counts once, as only its last value is written.
func TestARowThatRepeatsAColumnIsMeasuredAsWritten(t *testing.T) {
	long := `<c r="A1" t="s"><v>0</v></c>`
	data := oneSheet(t, `<row>`+strings.Repeat(long, 5)+`<c r="A1"><v>7</v></c></row>`, `<si><t>`+strings.Repeat("x", 1<<20)+`</t></si>`)
	got, err := extract(context.Background(), KindXLSX, data, defaultLimits)
	require.NoError(t, err)
	require.Equal(t, Text{Text: "## S\n7"}, got)
}

// What is kept to look up later is capped by number: each is small in the file and large in memory.
func TestTooManyDefinitionsAreRefused(t *testing.T) {
	many := func(format string) string {
		var b strings.Builder
		for i := range defaultLimits.kept + 1 {
			fmt.Fprintf(&b, format, i)
		}
		return b.String()
	}
	body := para("", "text")
	for name, tc := range map[string]struct {
		kind Kind
		data []byte
	}{
		"list definitions": {KindDOCX, docxOf(t, body, "word/numbering.xml", `<numbering>`+many(`<abstractNum abstractNumId="%d"/>`)+`</numbering>`)},
		"lists":            {KindDOCX, docxOf(t, body, "word/numbering.xml", `<numbering>`+many(`<num numId="%d"/>`)+`</numbering>`)},
		"styles":           {KindDOCX, docxOf(t, body, "word/styles.xml", `<styles>`+many(`<style type="paragraph" styleId="%d"/>`)+`</styles>`)},
		"cell formats":     {KindXLSX, withStyles(t, `<cellXfs>`+many(`<xf n="%d"/>`)+`</cellXfs>`)},
		"number formats":   {KindXLSX, withStyles(t, many(`<numFmt numFmtId="%d" formatCode="0"/>`))},
		"sheets":           {KindXLSX, zipOf(t, "xl/workbook.xml", `<workbook><sheets>`+many(`<sheet name="%d"/>`)+`</sheets></workbook>`)},
		"relationships": {KindXLSX, zipOf(t, "xl/workbook.xml", `<workbook/>`,
			"xl/_rels/workbook.xml.rels", relsHead+many(`<Relationship Id="%d" Target="x"/>`)+`</Relationships>`)},
		"slides": {KindPPTX, zipOf(t, "ppt/presentation.xml", `<presentation>`+many(`<sldId id="%d"/>`)+`</presentation>`)},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := readWithin(t, tc.kind, tc.data, 120<<20)
			require.ErrorIs(t, err, ErrTooLarge)
		})
	}
}

func withStyles(t *testing.T, styles string) []byte {
	return zipOf(t, "xl/workbook.xml", `<workbook/>`, "xl/styles.xml", `<styleSheet>`+styles+`</styleSheet>`)
}

// A table row costs memory for each cell in it, however little the cells hold.
func TestATableRowIsReadUpToAWidth(t *testing.T) {
	cells := strings.Repeat(`<w:tc><w:tcPr><w:gridSpan w:val="64"/></w:tcPr></w:tc>`, 200_000)
	got, err := readWithin(t, KindDOCX, docxOf(t, `<w:tbl><w:tr><w:tc>`+para("", "first")+`</w:tc>`+cells+`<w:tc>`+para("", "last")+`</w:tc></w:tr></w:tbl>`), 250<<20)
	require.NoError(t, err)
	require.Equal(t, Text{Text: "first", Truncated: true}, got)

	wide := `<a:tbl><a:tr>` + strings.Repeat(`<a:tc><a:txBody><a:p><a:r><a:t>x</a:t></a:r></a:p></a:txBody></a:tc>`, maxColumns+1) + `</a:tr></a:tbl>`
	got, err = extract(context.Background(), KindPPTX, zipOf(t,
		"ppt/presentation.xml", `<p:presentation `+slideNS+`><p:sldId r:id="1"/></p:presentation>`,
		"ppt/_rels/presentation.xml.rels", relsHead+`<Relationship Id="1" Target="slides/s.xml"/></Relationships>`,
		"ppt/slides/s.xml", `<p:sld `+slideNS+`>`+wide+`</p:sld>`), defaultLimits)
	require.NoError(t, err)
	require.True(t, got.Truncated)
	require.Equal(t, maxColumns, strings.Count(got.Text, "x"))
}

// Text put together from many pieces is not kept past what the output can hold.
func TestOneLongTextIsKeptUpToTheOutputLimit(t *testing.T) {
	pieces := strings.Repeat(`<t>`+strings.Repeat("a ", 1<<19)+`</t>`, 20)
	for name, tc := range map[string]struct {
		kind Kind
		data []byte
	}{
		"a paragraph":     {KindDOCX, docxOf(t, `<w:p><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r>`+pieces+`</w:r></w:p>`)},
		"a shared string": {KindXLSX, oneSheet(t, `<row><c t="s"><v>0</v></c></row>`, `<si>`+pieces+`</si>`)},
		"a cell":          {KindXLSX, oneSheet(t, `<row><c t="inlineStr"><is>`+pieces+`</is></c></row>`, ``)},
		"slide text": {KindPPTX, zipOf(t,
			"ppt/presentation.xml", `<p:presentation `+slideNS+`><p:sldId r:id="1"/></p:presentation>`,
			"ppt/_rels/presentation.xml.rels", relsHead+`<Relationship Id="1" Target="slides/s.xml"/></Relationships>`,
			"ppt/slides/s.xml", `<p:sld `+slideNS+`><p:sp><a:p>`+pieces+`</a:p></p:sp></p:sld>`)},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := readWithin(t, tc.kind, tc.data, 200<<20)
			require.NoError(t, err)
			require.True(t, got.Truncated)
			require.LessOrEqual(t, len(got.Text), defaultLimits.output)
		})
	}
}
