package officecomments

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strings"
)

// Limits on what reading a package may cost: its parts are inflated into memory and parsed into
// trees, and a file is the user's (or anyone's who shared it), so a small zip that inflates to
// gigabytes, a part nested thousands of elements deep, or one of millions of tiny elements (a tree
// takes far more memory than its text) is refused rather than read. One file is read at a time
// (filecomments.Office), so these are what a server needs room for once.
const (
	// MaxPartBytes is the most one part may inflate to.
	MaxPartBytes = 64 << 20
	// MaxReadBytes is the most all the parts one change reads may inflate to together.
	MaxReadBytes = 256 << 20
	// MaxXMLDepth is the deepest a part's elements may nest; Office's own parts stay far below it.
	MaxXMLDepth = 256
	// MaxXMLNodes is the most elements and attributes kept in memory from one part, or from all the
	// parts of a Word file that hold its text. A long Word document has some hundred thousand.
	MaxXMLNodes = 2_000_000
	// MaxTagAttrs is the most attributes one element may have.
	MaxTagAttrs = 1 << 16
	// MaxParseBytes is the most all the parts one change parses may add up to, counting a part each
	// time it is parsed.
	MaxParseBytes = 1 << 30
	// MaxPlaceBytes is the most text the places of a file's threads may add up to: many threads can
	// quote the same long text.
	MaxPlaceBytes = 32 << 20
)

// ErrTooLarge means the file is past one of the limits above.
var ErrTooLarge = errors.New("the file is too large or too complex to read")

// Budget counts what reading a package has cost: the bytes its parts inflate to (MaxReadBytes),
// those parsed (MaxParseBytes) and the text of its threads' places (MaxPlaceBytes).
type Budget struct {
	left          int64
	parsed, place int
}

// NewBudget is a Budget of MaxReadBytes.
func NewBudget() *Budget { return &Budget{left: MaxReadBytes} }

// Read inflates f, refusing a part past MaxPartBytes or past what is left of the budget, whatever
// size its header claims.
func (b *Budget) Read(f *zip.File) ([]byte, error) {
	return b.read(f, min(int64(MaxPartBytes), b.left))
}

// ReadLarge is Read for a part that may be larger than MaxPartBytes (a worksheet, which a note
// has to be linked from): it is held only to what is left of the whole budget.
func (b *Budget) ReadLarge(f *zip.File) ([]byte, error) {
	return b.read(f, b.left)
}

func (b *Budget) read(f *zip.File, limit int64) ([]byte, error) {
	if f.UncompressedSize64 > uint64(limit) {
		return nil, ErrTooLarge
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, ErrTooLarge
	}
	b.left -= int64(len(data))
	return data, nil
}

// Parse counts a part of n bytes about to be parsed.
func (b *Budget) Parse(n int) error {
	if b.parsed += n; b.parsed > MaxParseBytes {
		return ErrTooLarge
	}
	return nil
}

// Place counts the text of where a thread is.
func (b *Budget) Place(t Thread) error {
	if b.place += len(t.On) + len(t.Where); b.place > MaxPlaceBytes {
		return ErrTooLarge
	}
	return nil
}

// Nodes counts the elements and attributes kept in memory (MaxXMLNodes).
type Nodes struct{ kept int }

// Keep counts an element with its attributes.
func (n *Nodes) Keep(attrs int) error {
	if n.kept += 1 + attrs; n.kept > MaxXMLNodes {
		return ErrTooLarge
	}
	return nil
}

// Decoder is an xml.Decoder over a part that refuses elements nested past MaxXMLDepth and an
// element with more than MaxTagAttrs attributes.
type Decoder struct {
	*xml.Decoder
	in    *partReader
	depth int
}

// NewDecoder is a Decoder over a part's bytes.
func NewDecoder(data []byte) *Decoder {
	in := &partReader{Reader: bytes.NewReader(data)}
	return &Decoder{Decoder: xml.NewDecoder(in), in: in}
}

// Token is the next token, as xml.Decoder's.
func (d *Decoder) Token() (xml.Token, error) {
	// The decoder reads a comment, a CDATA section or the like as a token of its own.
	if d.in.at == inOther {
		d.in.at = inText
	}
	tok, err := d.Decoder.Token()
	switch tok.(type) {
	case xml.StartElement:
		if d.depth++; d.depth > MaxXMLDepth {
			return nil, ErrTooLarge
		}
	case xml.EndElement:
		d.depth--
	}
	return tok, err
}

// partReader gives an xml.Decoder a part's bytes, stopping at a tag with too many attributes: the
// decoder gathers all of a tag's attributes before it returns the tag.
type partReader struct {
	*bytes.Reader
	at     partPlace
	quote  byte // the quote that ends the attribute value being read, 0 outside one
	equals int  // the attributes of the tag being read so far
}

// partPlace is where in a part a partReader is.
type partPlace int

const (
	inText  partPlace = iota
	atOpen            // just past a "<"
	inTag             // in an element's tag
	inOther           // in a comment, a CDATA section, a processing instruction or a directive
)

func (r *partReader) ReadByte() (byte, error) {
	b, err := r.Reader.ReadByte()
	if err != nil {
		return b, err
	}
	switch r.at {
	case inText:
		if b == '<' {
			r.at, r.quote, r.equals = atOpen, 0, 0
		}
	case atOpen:
		r.at = inTag
		if b == '!' || b == '?' {
			r.at = inOther
		}
	case inTag:
		switch {
		case r.quote != 0:
			if b == r.quote {
				r.quote = 0
			}
		case b == '"' || b == '\'':
			r.quote = b
		case b == '>':
			r.at = inText
		case b == '=':
			if r.equals++; r.equals > MaxTagAttrs {
				return 0, ErrTooLarge
			}
		}
	}
	return b, nil
}

// XMLText is s without the characters XML 1.0 cannot hold, escaped or not: C0 controls other
// than tab, line feed and carriage return, U+FFFE and U+FFFF. Pasted text can hold them (a
// vertical tab, a form feed), and one in a part makes Office refuse the file; the browser's
// escapeXml drops the same ones.
func XMLText(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\t' && r != '\n' && r != '\r' || r == 0xfffe || r == 0xffff {
			return -1
		}
		return r
	}, s)
}

// NotOffice is the error a format reports for a part it could not parse: ErrTooLarge when that is
// why (so the caller is told the file is too large, not that it is not an Office file), else
// ErrNotOffice.
func NotOffice(err error) error {
	if errors.Is(err, ErrTooLarge) {
		return ErrTooLarge
	}
	return ErrNotOffice
}
