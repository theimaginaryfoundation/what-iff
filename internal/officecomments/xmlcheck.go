package officecomments

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
)

// CheckXML reports why Office would refuse a part: encoding/xml alone also takes a second root
// element, text outside the root, an attribute written twice and a prefix that is not declared. It
// also refuses a part past the limits of a Decoder.
func CheckXML(data []byte) error {
	d := NewDecoder(bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF")))
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	inScope := map[string]int{"": 1, "xmlns": 1, "http://www.w3.org/XML/1998/namespace": 1}
	var declared [][]string // the namespaces each open element declares
	roots := 0
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if len(declared) == 0 {
				if roots++; roots > 1 {
					return fmt.Errorf("a second root element <%s>", t.Name.Local)
				}
			}
			var spaces []string
			for _, a := range t.Attr {
				if a.Name.Space == "xmlns" || a.Name.Space == "" && a.Name.Local == "xmlns" {
					spaces = append(spaces, a.Value)
					inScope[a.Value]++
				}
			}
			declared = append(declared, spaces)
			// A name whose prefix is not declared keeps the prefix as its namespace.
			var seen map[xml.Name]bool
			if len(t.Attr) > 1 {
				seen = make(map[xml.Name]bool, len(t.Attr))
			}
			for _, a := range t.Attr {
				if inScope[a.Name.Space] == 0 {
					return fmt.Errorf("<%s> has an attribute with the undeclared prefix %q", t.Name.Local, a.Name.Space)
				}
				if seen[a.Name] {
					return fmt.Errorf("<%s> has two %s attributes", t.Name.Local, a.Name.Local)
				}
				if seen != nil {
					seen[a.Name] = true
				}
			}
			if inScope[t.Name.Space] == 0 {
				return fmt.Errorf("<%s> has the undeclared prefix %q", t.Name.Local, t.Name.Space)
			}
		case xml.EndElement:
			for _, s := range declared[len(declared)-1] {
				inScope[s]--
			}
			declared = declared[:len(declared)-1]
		case xml.CharData:
			if len(declared) == 0 && strings.TrimSpace(string(t)) != "" {
				return errors.New("text outside the root element")
			}
		}
	}
	if roots == 0 {
		return errors.New("no root element")
	}
	return nil
}

// CheckChanged is the check before a file with changed parts is saved: a part CheckXML refuses is
// ErrNotOffice, so the file keeps its last good version. Drawings in VML are not strict XML.
func CheckChanged(parts map[string][]byte) error {
	for name, data := range parts {
		if strings.HasSuffix(strings.ToLower(name), ".vml") {
			continue
		}
		if err := CheckXML(data); err != nil {
			return fmt.Errorf("%w: %s: %v", ErrNotOffice, name, err)
		}
	}
	return nil
}

// TagAttr is where an attribute is in a start tag's text: its name as written, and its value
// without the quotes, whichever kind they are.
type TagAttr struct {
	Name                 string
	ValueStart, ValueEnd int
}

const xmlSpace = " \t\r\n"

// TagAttrs are the attributes of a start tag that has been parsed already, in order.
func TagAttrs(tag string) []TagAttr {
	var out []TagAttr
	at := strings.IndexAny(tag, xmlSpace)
	for at >= 0 && at < len(tag) {
		eq := strings.IndexByte(tag[at:], '=')
		if eq < 0 {
			break
		}
		name := strings.Trim(tag[at:at+eq], xmlSpace)
		start := at + eq + 1
		start += len(tag[start:]) - len(strings.TrimLeft(tag[start:], xmlSpace))
		if start >= len(tag) || tag[start] != '"' && tag[start] != '\'' {
			break
		}
		end := strings.IndexByte(tag[start+1:], tag[start])
		if end < 0 {
			break
		}
		end += start + 1
		out = append(out, TagAttr{Name: name, ValueStart: start + 1, ValueEnd: end})
		at = end + 1
	}
	return out
}
