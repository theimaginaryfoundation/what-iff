package xlsx

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/theimaginaryfoundation/what-iff/internal/officecomments"
	"github.com/theimaginaryfoundation/what-iff/internal/officecomments/officecommentstest"
)

// withParts is the commented workbook with some parts' content replaced.
func withParts(t testing.TB, bodies map[string]string) []byte {
	entries := commentedBook()
	for i := range entries {
		if body, ok := bodies[entries[i].name]; ok {
			entries[i].body = body
		}
	}
	return build(t, entries)
}

func TestReadingStaysCheap(t *testing.T) {
	const threads, persons = "xl/threadedComments/threadedComment1.xml", "xl/persons/person.xml"
	many := func(n int, format string) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, format, i)
		}
		return b.String()
	}
	list := func(body string) string {
		return `<ThreadedComments xmlns="` + nsThreaded + `">` + body + `</ThreadedComments>`
	}
	attrs := many(officecomments.MaxTagAttrs+1, ` a%d=""`)
	for _, c := range []struct {
		name  string
		parts map[string]string
		want  error
	}{
		{"text in many pieces", map[string]string{threads: list(`<threadedComment ref="A1" id="1"><text>` + strings.Repeat(`x<b/>`, 200_000) + `</text></threadedComment>`)}, nil},
		{"many tiny elements", map[string]string{threads: list(strings.Repeat(`<b/>`, officecomments.MaxXMLNodes+1))}, officecomments.ErrTooLarge},
		{"an element with many attributes", map[string]string{threads: list(`<b` + attrs + `/>`)}, officecomments.ErrTooLarge},
		{"an element with many attributes after a space", map[string]string{threads: list(` <b` + attrs + `/>`)}, officecomments.ErrTooLarge},
		{"an element with many attributes after text", map[string]string{threads: list(`a=b<b` + attrs + `/>`)}, officecomments.ErrTooLarge},
		{"many people and comments", map[string]string{
			persons: `<personList xmlns="` + nsThreaded + `">` + many(40_000, `<person id="p%d" displayName="Pat"/>`) + `</personList>`,
			threads: list(many(40_000, `<threadedComment ref="A1" id="c%[1]d" personId="P%[1]d"/>`)),
		}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			data := withParts(t, c.parts)
			officecommentstest.Cheap(t, 1<<30, func() {
				if _, err := New().List(data); !errors.Is(err, c.want) {
					t.Fatalf("%v, want %v", err, c.want)
				}
			})
		})
	}
}

// A large sheet with each cell on a line of its own is not too large, nor slow, to reply on: only
// what is directly in the sheet is kept.
func TestReplyOnALargeSheet(t *testing.T) {
	sheet := `<worksheet xmlns="` + nsMain + `"><sheetData>` +
		strings.Repeat("<row>\n<c><v>1</v></c>\n</row>\n", 400_000) + `</sheetData></worksheet>`
	data := withParts(t, map[string]string{"xl/worksheets/sheet1.xml": sheet})
	officecommentstest.Cheap(t, 2<<30, func() {
		if _, err := New().Reply(data, tID1, officecomments.Comment{AuthorName: "Ann B", CreatedAt: when, Text: "New"}); err != nil {
			t.Fatal(err)
		}
	})
}

// A sheet part listed again is not another sheet.
func TestASheetListedAgain(t *testing.T) {
	files, _ := parts(t, build(t, commentedBook()))
	book := strings.Replace(files["xl/workbook.xml"], "</sheets>", `<sheet name="Again" sheetId="9" r:id="rId1"/></sheets>`, 1)
	threads, err := New().List(withParts(t, map[string]string{"xl/workbook.xml": book}))
	if err != nil || len(threads) != 2 {
		t.Fatalf("%+v %v", threads, err)
	}
}

func FuzzComments(f *testing.F) {
	files, _ := parts(f, build(f, commentedBook()))
	for _, name := range []string{"xl/threadedComments/threadedComment1.xml", "xl/persons/person.xml", "xl/comments1.xml", "xl/worksheets/sheet1.xml", "xl/drawings/vmlDrawing1.vml"} {
		f.Add(name, files[name])
	}
	f.Add("xl/comments1.xml", `<comments xmlns='`+nsMain+`'/>`)
	f.Fuzz(func(t *testing.T, name, body string) {
		officecommentstest.Fuzzed(t, New(), withParts(t, map[string]string{name: body}), officecomments.Anchor{Cell: "D4"})
	})
}
