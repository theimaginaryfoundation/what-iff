package officecomments

import (
	"strings"
	"testing"
)

func TestCheckXML(t *testing.T) {
	for _, c := range []struct{ part, want string }{
		{"\uFEFF<?xml version='1.0'?>\n<a xmlns:x=\"u\" x:b='1' b='2' xml:space='preserve'><x:c/>text<x:c x:b=''/></a>\n<!-- end -->", ""},
		{`<a xmlns="u"><b xmlns=""/></a>`, ""},
		{`<a/><b/>`, "second root"},
		{`<a></a><b></b>`, "second root"},
		{`<a/>text`, "outside the root"},
		{`<a b="1" b="2"/>`, "two b attributes"},
		{`<a xmlns:x="u" xmlns:y="u" x:b="1" y:b="2"/>`, "two b attributes"},
		{`<a xmlns:x="u" xmlns:x="u"/>`, "two x attributes"},
		{`<a><b xmlns:x="u"/><x:c/></a>`, "undeclared prefix"},
		{`<a x:b="1"/>`, "undeclared prefix"},
		{``, "no root"},
		{`<a>`, "unexpected EOF"},
	} {
		err := CheckXML([]byte(c.part))
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %v, want %q", c.part, err, c.want)
		}
	}
}

func TestTagAttrs(t *testing.T) {
	tag := "<w:a\tw:b = \"1 c='2'\"\n d='x=\"y\"' e=\"\"/>"
	got := ""
	for _, a := range TagAttrs(tag) {
		got += a.Name + "[" + tag[a.ValueStart:a.ValueEnd] + "]"
	}
	if want := `w:b[1 c='2']d[x="y"]e[]`; got != want {
		t.Fatalf("%s, want %s", got, want)
	}
	if TagAttrs("<a/>") != nil || TagAttrs("<a />") != nil {
		t.Fatal("a tag with no attributes")
	}
}
