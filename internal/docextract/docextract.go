// Package docextract reads the text out of documents that are not text files: Word, Excel and
// PowerPoint files and Jupyter notebooks (what-iff#493, #296). The result is Markdown-like plain
// text for a model or a search index, not a rendering of the document.
//
// The files are untrusted. Every reader works within limits (see limits), reads only the parts it
// knows by name, refuses XML with a DTD, and returns an error rather than panicking.
package docextract

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
)

// Kind is a document format this package reads.
type Kind string

const (
	KindDOCX  Kind = "docx"
	KindXLSX  Kind = "xlsx"
	KindPPTX  Kind = "pptx"
	KindIPYNB Kind = "ipynb"
)

var kindsByExtension = map[string]Kind{
	".docx":  KindDOCX,
	".xlsx":  KindXLSX,
	".pptx":  KindPPTX,
	".ipynb": KindIPYNB,
}

var kindsByContentType = map[string]Kind{
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document":   KindDOCX,
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         KindXLSX,
	"application/vnd.openxmlformats-officedocument.presentationml.presentation": KindPPTX,
	"application/x-ipynb+json": KindIPYNB,
}

// KindOf is the format of a file by its name's extension, or by its content type when the name has
// no extension this package knows. ok is false for every other file.
func KindOf(name, contentType string) (Kind, bool) {
	if k, ok := kindsByExtension[strings.ToLower(path.Ext(name))]; ok {
		return k, true
	}
	ct, _, _ := strings.Cut(contentType, ";")
	k, ok := kindsByContentType[strings.ToLower(strings.TrimSpace(ct))]
	return k, ok
}

// Label names the format for a person or a model.
func (k Kind) Label() string {
	switch k {
	case KindDOCX:
		return "Word document"
	case KindXLSX:
		return "Excel spreadsheet"
	case KindPPTX:
		return "PowerPoint presentation"
	case KindIPYNB:
		return "Jupyter notebook"
	}
	return "document"
}

// Text is what was read from a document.
type Text struct {
	Text string
	// Truncated means the document holds more text than this: it passed a limit, or time ran out.
	Truncated bool
}

var (
	// ErrUnsupported means the file is not a format this package reads.
	ErrUnsupported = errors.New("not a document whose text can be read")
	// ErrMalformed means the file is damaged or is not the format its name says.
	ErrMalformed = errors.New("the file is damaged or is not the format its name says")
	// ErrProtected means the file is encrypted, or is an Office format from before 2007.
	ErrProtected = errors.New("the file is password-protected or in an older Office format")
	// ErrTooLarge means the file, or what it unpacks to, is over a limit.
	ErrTooLarge = errors.New("the file is too large or too complex to read")
	// ErrTimeout means time ran out before any text was read.
	ErrTimeout = errors.New("the file took too long to read")
)

// Reason is why Extract failed, safe to show: one of this package's errors, or a general one.
func Reason(err error) string {
	for _, known := range []error{ErrUnsupported, ErrMalformed, ErrProtected, ErrTooLarge, ErrTimeout} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	return "its text could not be read"
}

// limits bound what reading one file may cost.
type limits struct {
	input     int   // the file as stored
	entries   int   // entries in the zip
	entry     int64 // one zip entry, uncompressed
	total     int64 // all the entries read, uncompressed
	token     int64 // one XML token (a tag with its attributes, or a run of text)
	depth     int   // nesting of XML elements
	retained  int   // text kept in memory to look up later (a workbook's shared strings)
	kept      int   // other things kept to look up later, of each sort: styles, lists, relationships, sheets
	output    int   // the extracted text
	timeLimit time.Duration
}

var defaultLimits = limits{
	input:     30 << 20, // the largest upload the API takes
	entries:   10_000,
	entry:     64 << 20,
	total:     160 << 20,
	token:     8 << 20,
	depth:     256,
	retained:  32 << 20,
	kept:      1 << 16, // Excel's own cap on cell formats, the largest count a real file comes near
	output:    2 << 20,
	timeLimit: 20 * time.Second,
}

// maxConcurrent bounds how many files are read at once in the process: a large workbook can take
// 100 MB, which a small server has room for once. Callers beyond it wait until their context ends.
const maxConcurrent = 1

var slots = make(chan struct{}, maxConcurrent)

// Extract reads the text of a document. It picks the format from name and contentType (KindOf) and
// reads for a fixed time at most, or until ctx ends; a request should set a deadline on ctx, because
// waiting for other files to be read comes on top. The most recent results are kept, so paging
// through a document does not read it again each time.
func Extract(ctx context.Context, contentType, name string, data []byte) (Text, error) {
	kind, ok := KindOf(name, contentType)
	if !ok {
		return Text{}, ErrUnsupported
	}
	if len(data) > defaultLimits.input {
		return Text{}, ErrTooLarge
	}
	key := cacheKey{kind: kind, sum: sha256.Sum256(data)}
	if t, ok := recent.get(key); ok {
		return t, nil
	}
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-ctx.Done():
		return Text{}, contextError(ctx)
	}
	ctx, cancel := context.WithTimeout(ctx, defaultLimits.timeLimit)
	defer cancel()
	t, err := extract(ctx, kind, data, defaultLimits)
	if err == nil && ctx.Err() == nil {
		recent.put(key, t)
	}
	return t, err
}

// extraction is the state of reading one file.
type extraction struct {
	ctx context.Context
	lim limits
	out *output
}

// extract is Extract without the queue and the cache, within lim.
func extract(ctx context.Context, kind Kind, data []byte, lim limits) (t Text, err error) {
	// The readers do not panic on any input we know of; this is for the ones we do not.
	defer func() {
		if r := recover(); r != nil {
			t, err = Text{}, fmt.Errorf("%w (panic: %v)", ErrMalformed, r)
		}
	}()
	if len(data) > lim.input {
		return Text{}, ErrTooLarge
	}
	if ctx.Err() != nil {
		return Text{}, contextError(ctx)
	}
	x := &extraction{ctx: ctx, lim: lim, out: newOutput(lim.output)}
	switch kind {
	case KindDOCX:
		err = x.docx(data)
	case KindXLSX:
		err = x.xlsx(data)
	case KindPPTX:
		err = x.pptx(data)
	case KindIPYNB:
		err = x.ipynb(data)
	default:
		return Text{}, ErrUnsupported
	}
	truncated := x.out.truncated
	switch {
	case errors.Is(err, errFull):
		truncated = true
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		// Out of time: what was read so far is worth more than nothing.
		if x.out.empty() {
			return Text{}, ErrTimeout
		}
		truncated = true
	case ctx.Err() != nil:
		return Text{}, ctx.Err()
	case errors.Is(err, ErrTooLarge) && !x.out.empty():
		truncated = true
	case err != nil:
		return Text{}, err
	}
	return Text{Text: x.out.String(), Truncated: truncated}, nil
}

// room refuses one more of something kept to look up later when n are kept already. They are
// counted rather than measured, since a short tag in the file can stand for much more in memory.
func (x *extraction) room(n int) error {
	if n >= x.lim.kept {
		return ErrTooLarge
	}
	return nil
}

// gather adds text to b up to what the whole output can hold; the rest could never be shown.
func (x *extraction) gather(b *strings.Builder, text []byte) {
	if room := x.lim.output - b.Len(); len(text) > room {
		x.out.truncated = true
		text = text[:max(room, 0)]
	}
	b.Write(text)
}

func contextError(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return ErrTimeout
	}
	return ctx.Err()
}
