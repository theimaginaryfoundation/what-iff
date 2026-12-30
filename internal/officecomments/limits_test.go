package officecomments

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestBudgetRefusesAPartThatInflatesPastIt(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("big.xml")
	_, _ = w.Write(bytes.Repeat([]byte{'a'}, 4000))
	w, _ = zw.Create("small.xml")
	_, _ = w.Write([]byte("<a/>"))
	_ = zw.Close()
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	b := &Budget{left: 1000}
	if _, err := b.Read(zr.File[0]); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("big part: %v", err)
	}
	// A header that understates the size is refused too (archive/zip checks the size it reads).
	zr.File[0].UncompressedSize64 = 10
	if _, err := b.Read(zr.File[0]); err == nil {
		t.Fatal("lying header read")
	}
	if got, err := b.Read(zr.File[1]); err != nil || string(got) != "<a/>" {
		t.Fatalf("small part: %q %v", got, err)
	}
	if b.left != 1000-4 {
		t.Fatalf("budget left %d", b.left)
	}
}

func TestXMLTextDropsWhatXMLCannotHold(t *testing.T) {
	if got := XMLText("see \v here\f\x00 \t\n\r ok￾"); got != "see  here \t\n\r ok" {
		t.Fatalf("%q", got)
	}
	if got := XMLText(strings.Repeat("é", 3)); got != "ééé" {
		t.Fatalf("%q", got)
	}
}

// The attributes of each tag are counted on their own, whatever comes before the tag.
func TestDecoderLimitsTheAttributesOfEachTag(t *testing.T) {
	attrs := func(n int) string { return strings.Repeat(` a=""`, n) }
	for _, c := range []struct {
		name, part string
		want       error
	}{
		{"the most there may be", `<a` + attrs(MaxTagAttrs) + `/>`, io.EOF},
		{"one more", `<a` + attrs(MaxTagAttrs+1) + `/>`, ErrTooLarge},
		{"one more, after a space", `<r> <a` + attrs(MaxTagAttrs+1) + `/></r>`, ErrTooLarge},
		{"one more, after text", `<r>x=y<a` + attrs(MaxTagAttrs+1) + `/></r>`, ErrTooLarge},
		{"one more, after an entity", `<r>&lt;<a` + attrs(MaxTagAttrs+1) + `/></r>`, ErrTooLarge},
		{"one more, after CDATA", `<r><![CDATA[<]]><a` + attrs(MaxTagAttrs+1) + `/></r>`, ErrTooLarge},
		{"one more, after an element", `<r><b/><a` + attrs(MaxTagAttrs+1) + `/></r>`, ErrTooLarge},
		{"many tags with text between them", `<r>` + strings.Repeat(` <a`+attrs(MaxTagAttrs/2)+`/>=`, 4) + `</r>`, io.EOF},
		{"one more, after a comment", `<r><!-- <b a="' --><a` + attrs(MaxTagAttrs+1) + `/></r>`, ErrTooLarge},
		{"one more, after an instruction", `<?xml version="1.0"?><a` + attrs(MaxTagAttrs+1) + `/>`, ErrTooLarge},
		{"one more, after a directive", `<!DOCTYPE a [<!ENTITY b "'">]><a` + attrs(MaxTagAttrs+1) + `/>`, ErrTooLarge},
		{"one more, after quotes in text", `<r>it's 5" <a` + attrs(MaxTagAttrs+1) + `/></r>`, ErrTooLarge},
		{"one more, after quotes in values", `<r><a b="it's" c='5"' d="1>0"` + attrs(MaxTagAttrs-2) + `/></r>`, ErrTooLarge},
		{"one more, after an end tag", `<r><b></b><a` + attrs(MaxTagAttrs+1) + `/></r>`, ErrTooLarge},
		{"equals signs in a value", `<a b="'` + strings.Repeat("=", MaxTagAttrs+1) + `" c='"` + strings.Repeat("=", MaxTagAttrs+1) + `'/>`, io.EOF},
		{"equals signs in a comment", `<r><!--` + strings.Repeat("=", MaxTagAttrs+1) + `--></r>`, io.EOF},
		{"equals signs in CDATA", `<r><![CDATA[<a ` + strings.Repeat("=", MaxTagAttrs+1) + `]]></r>`, io.EOF},
		{"equals signs in text", `<r> <b/>` + strings.Repeat("=", MaxTagAttrs+1) + `</r>`, io.EOF},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := NewDecoder([]byte(c.part))
			var err error
			for err == nil {
				_, err = d.Token()
			}
			if !errors.Is(err, c.want) {
				t.Fatalf("%v, want %v", err, c.want)
			}
		})
	}
}
