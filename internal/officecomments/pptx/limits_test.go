package pptx

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/theimaginaryfoundation/what-iff/internal/officecomments"
	"github.com/theimaginaryfoundation/what-iff/internal/officecomments/officecommentstest"
)

const modernPart = "ppt/comments/modernComment_100_0.xml"

func TestReadingStaysCheap(t *testing.T) {
	list := func(cms string) string {
		return `<p188:cmLst xmlns:a="` + nsA + `" xmlns:p188="` + nsP188 + `" xmlns:ac="` + nsAC + `">` + cms + `</p188:cmLst>`
	}
	many := func(n int, format string) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, format, i)
		}
		return b.String()
	}
	attrs := many(officecomments.MaxTagAttrs+1, ` a%d=""`)
	onText := `<p188:cm id="%d"><ac:txMkLst><ac:spMk id="2"/><ac:txMk cp="0" len="1000000"/></ac:txMkLst></p188:cm>`
	longSlide := slideXML(textShape("2", "Title 1", strings.Repeat("word ", 200_000), ""))
	for _, c := range []struct {
		name  string
		parts map[string]string
		want  error
	}{
		{"text in many pieces", map[string]string{modernPart: list(`<p188:cm id="1"><p188:txBody><a:p><a:r><a:t>` + strings.Repeat(`x<a:b/>`, 200_000) + `</a:t></a:r></a:p></p188:txBody></p188:cm>`)}, nil},
		{"many tiny elements", map[string]string{modernPart: list(strings.Repeat(`<a:b/>`, officecomments.MaxXMLNodes+1))}, officecomments.ErrTooLarge},
		{"an element with many attributes", map[string]string{modernPart: list(`<a:b` + attrs + `/>`)}, officecomments.ErrTooLarge},
		{"an element with many attributes after a space", map[string]string{modernPart: list(` <a:b` + attrs + `/>`)}, officecomments.ErrTooLarge},
		{"an element with many attributes after text", map[string]string{modernPart: list(`a=b<a:b` + attrs + `/>`)}, officecomments.ErrTooLarge},
		{"many authors and comments", map[string]string{
			"ppt/authors.xml": `<p188:authorLst xmlns:p188="` + nsP188 + `">` + many(40_000, `<p188:author id="a%d" name="Pat" userId="u" providerId="AD"/>`) + `</p188:authorLst>`,
			modernPart:        list(many(40_000, `<p188:cm id="c%[1]d" authorId="A%[1]d"/>`)),
		}, nil},
		{"a few comments on a long text", map[string]string{"ppt/slides/slide1.xml": longSlide, modernPart: list(many(5, onText))}, nil},
		{"many comments on a long text", map[string]string{"ppt/slides/slide1.xml": longSlide, modernPart: list(many(500, onText))}, officecomments.ErrTooLarge},
	} {
		t.Run(c.name, func(t *testing.T) {
			parts := commentedParts()
			for name, body := range c.parts {
				parts = withPart(parts, name, body)
			}
			data := build(t, parts)
			officecommentstest.Cheap(t, 1<<30, func() {
				if _, err := New().List(data); !errors.Is(err, c.want) {
					t.Fatalf("%v, want %v", err, c.want)
				}
			})
		})
	}
}

// A slide part listed again is read once, and the slides after it keep their numbers.
func TestASlideListedAgain(t *testing.T) {
	files, _ := entries(t, build(t, commentedParts()))
	const at = "<p:sldIdLst>"
	pres := files["ppt/presentation.xml"]
	first := pres[strings.Index(pres, at)+len(at):]
	first = first[:strings.Index(first, "/>")+2]
	data := build(t, withPart(commentedParts(), "ppt/presentation.xml", strings.Replace(pres, at, at+strings.Repeat(first, 1000), 1)))
	threads, err := New().List(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(threads) != 4 || threads[0].Where != `slide 1, shape "Title 1"` || threads[3].Where != "slide 1002" {
		t.Fatalf("%+v", threads)
	}
	c := officecomments.Comment{AuthorName: "Claude", Text: "Here"}
	out, _, err := New().Add(data, officecomments.Anchor{Slide: 1002}, c)
	if err != nil {
		t.Fatal(err)
	}
	if threads, err = New().List(out); err != nil || len(threads) != 5 || threads[4].Where != "slide 1002" {
		t.Fatalf("%+v %v", threads, err)
	}
	if _, _, err := New().Add(data, officecomments.Anchor{Slide: 1003}, c); !errors.Is(err, officecomments.ErrBadAnchor) {
		t.Fatalf("a slide that is not there: %v", err)
	}
}

// The quote is found where it is, whatever text the shapes and slides after it have.
func TestAddOnAQuoteBeforeOtherText(t *testing.T) {
	parts := withPart(basicParts(), "ppt/slides/slide1.xml", slideXML(textShape("2", "A", "é one thing", "")+textShape("3", "B", "x", "")))
	for _, occurrence := range []int{0, 1} {
		out, _, err := New().Add(build(t, parts), officecomments.Anchor{Quote: "thing", Occurrence: occurrence}, officecomments.Comment{AuthorName: "Claude", Text: "Here"})
		if err != nil {
			t.Fatal(err)
		}
		if threads, err := New().List(out); err != nil || threads[0].On != "thing" || threads[0].Where != `slide 1, shape "A"` {
			t.Fatalf("%+v %v", threads, err)
		}
	}
}

func FuzzComments(f *testing.F) {
	files, _ := entries(f, build(f, commentedParts()))
	for _, name := range []string{modernPart, "ppt/comments/comment1.xml", "ppt/authors.xml", "ppt/slides/slide1.xml"} {
		f.Add(name, files[name])
	}
	f.Add(modernPart, `<p188:cmLst xmlns:p188="`+nsP188+`"/>`)
	f.Add(modernPart, strings.Replace(files[modernPart], `len="4"`, `len="9223372036854775807"`, 1))
	f.Fuzz(func(t *testing.T, name, body string) {
		data := build(t, withPart(commentedParts(), name, body))
		officecommentstest.Fuzzed(t, New(), data, officecomments.Anchor{Quote: "plan", Occurrence: 1})
		officecommentstest.Fuzzed(t, New(), data, officecomments.Anchor{Slide: 2})
	})
}
