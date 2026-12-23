// Package docextracttest builds small documents for the tests of packages that read them.
package docextracttest

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
)

// DOCX is a Word file with the given paragraphs.
func DOCX(paragraphs ...string) []byte {
	var body bytes.Buffer
	body.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	for _, p := range paragraphs {
		body.WriteString(`<w:p><w:r><w:t xml:space="preserve">`)
		_ = xml.EscapeText(&body, []byte(p)) // a bytes.Buffer does not fail
		body.WriteString(`</w:t></w:r></w:p>`)
	}
	body.WriteString(`</w:body></w:document>`)

	var out bytes.Buffer
	w := zip.NewWriter(&out)
	f, err := w.Create("word/document.xml")
	if err == nil {
		_, err = f.Write(body.Bytes())
	}
	if err == nil {
		err = w.Close()
	}
	if err != nil {
		panic(err)
	}
	return out.Bytes()
}
