package docx

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/theimaginaryfoundation/what-iff/internal/officecomments"
	"github.com/theimaginaryfoundation/what-iff/internal/officecomments/officecommentstest"
)

func TestReadingStaysCheap(t *testing.T) {
	attrs := func(n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, ` a%d=""`, i)
		}
		return b.String()
	}
	ranges := func(n int, text string) string {
		var starts, ends strings.Builder
		for i := range n {
			fmt.Fprintf(&starts, `<w:commentRangeStart w:id="%d"/>`, i)
			fmt.Fprintf(&ends, `<w:commentRangeEnd w:id="%d"/>`, i)
		}
		return `<w:p>` + starts.String() + `<w:r><w:t>` + text + `</w:t></w:r>` + ends.String() + `</w:p>`
	}
	comments := func(n int, inner string) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, `<w:comment w:id="%d" w:author="Pat"><w:p><w:r><w:t>%s</w:t></w:r></w:p></w:comment>`, i, inner)
		}
		return `<w:comments ` + wNS + ` ` + w14NS + `>` + b.String() + `</w:comments>`
	}
	const nested = 100
	for _, c := range []struct {
		name     string
		document string
		comments string
		want     error
	}{
		{"text in many pieces", `<w:p><w:r><w:t>` + strings.Repeat(`x<w:b/>`, 200_000) + `</w:t></w:r></w:p>`, comments(1, "a"), nil},
		{"many tiny elements", strings.Repeat(`<w:b/>`, officecomments.MaxXMLNodes+1), comments(1, "a"), officecomments.ErrTooLarge},
		{"an element with many attributes", `<w:p` + attrs(officecomments.MaxTagAttrs+1) + `/>`, comments(1, "a"), officecomments.ErrTooLarge},
		{"an element with many attributes after a space", `<w:p> <w:r` + attrs(officecomments.MaxTagAttrs+1) + `/></w:p>`, comments(1, "a"), officecomments.ErrTooLarge},
		{"an element with many attributes after text", `<w:p><w:r><w:t>a=b<w:b` + attrs(officecomments.MaxTagAttrs+1) + `/></w:t></w:r></w:p>`, comments(1, "a"), officecomments.ErrTooLarge},
		{"equals signs in text", `<w:p><w:r><w:t>` + strings.Repeat(`=`, officecomments.MaxTagAttrs+1) + `</w:t></w:r></w:p>`, comments(1, "a"), nil},
		{"a long text with one comment", ranges(1, strings.Repeat("word ", 1<<18)), comments(1, "a"), nil},
		{"a long text with many comments", ranges(500, strings.Repeat("word ", 1<<18)), comments(500, "a"), officecomments.ErrTooLarge},
		{"many comments with one id", `<w:p/>`, strings.ReplaceAll(comments(50_000, "a"), `w:id="`, `w:id="1" x="`), nil},
		{"paragraphs inside paragraphs", `<w:p/>`, `<w:comments ` + wNS + `><w:comment w:id="1">` + strings.Repeat(`<w:p>`, nested) +
			`<w:r><w:t>` + strings.Repeat("word ", 1<<18) + `</w:t></w:r>` + strings.Repeat(`</w:p>`, nested) + `</w:comment></w:comments>`, officecomments.ErrTooLarge},
	} {
		t.Run(c.name, func(t *testing.T) {
			data := replaceEntry(t, commented(t), "word/comments.xml", c.comments)
			data = replaceEntry(t, data, "word/document.xml", document(c.document))
			officecommentstest.Cheap(t, 1<<30, func() {
				if _, err := New().List(data); !errors.Is(err, c.want) {
					t.Fatalf("%v, want %v", err, c.want)
				}
			})
		})
	}
}

// A header two sections share is read once.
func TestASharedHeader(t *testing.T) {
	const header = `<Relationship Id="rId%d" Type="` + relHeader + `" Target="header1.xml"/>`
	rels := string(commentedEntry(t, "word/_rels/document.xml.rels"))
	rels = strings.Replace(rels, "</Relationships>", fmt.Sprintf(header, 90)+fmt.Sprintf(header, 91)+"</Relationships>", 1)
	data := replaceEntry(t, commented(t), "word/_rels/document.xml.rels", rels)
	var parts []part
	for name, body := range entries(t, data) {
		parts = append(parts, part{name, body})
	}
	parts = append(parts, part{"word/header1.xml", `<w:hdr ` + wNS + `><w:p><w:r><w:t>Top</w:t></w:r></w:p></w:hdr>`})
	c, err := open(build(t, parts...))
	if err != nil {
		t.Fatal(err)
	}
	stories, err := c.stories()
	if err != nil || len(stories) != 2 {
		t.Fatalf("%d stories, %v", len(stories), err)
	}
}

func FuzzComments(f *testing.F) {
	for _, name := range []string{"word/comments.xml", "word/commentsExtended.xml", "word/people.xml", "word/document.xml"} {
		f.Add(name, string(commentedEntry(f, name)))
	}
	f.Add("word/comments.xml", `<w:comments `+wNS+`/>`)
	f.Add("word/commentsExtended.xml", `<w15:commentsEx xmlns:w15='`+nsW15+`'><w15:commentEx w15:paraId='1A2B3C4D' w15:done = '1'/></w15:commentsEx>`)
	f.Add("word/document.xml", document(`<w:p><w:r><w:t>The qu</w:t><w:r><w:t>ick fox</w:t></w:r></w:r></w:p>`))
	f.Fuzz(func(t *testing.T, name, body string) {
		data := replaceEntry(t, commented(t), name, body)
		officecommentstest.Fuzzed(t, New(), data, officecomments.Anchor{Quote: "quick", Occurrence: 1})
	})
}
