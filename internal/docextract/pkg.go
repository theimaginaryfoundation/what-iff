package docextract

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"path"
	"regexp"
	"strings"
)

// errNoPart means the package does not have a part a reader asked for.
var errNoPart = errors.New("no such part")

// errSkip, returned by a visitor's start, passes over the element and everything in it.
var errSkip = errors.New("skip element")

var (
	zipCentralEntry = []byte("PK\x01\x02")
	oleHeader       = []byte("\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1") // old Office formats, and encrypted new ones
)

// pkg is an Office file: a zip of XML parts.
type pkg struct {
	x     *extraction
	parts map[string]*zip.File
	left  int64 // of limits.total
}

func (x *extraction) openPkg(data []byte) (*pkg, error) {
	if bytes.HasPrefix(data, oleHeader) {
		return nil, ErrProtected
	}
	// Counted before the zip reader makes an object for each: a file can list hundreds of thousands.
	if bytes.Count(data, zipCentralEntry) > x.lim.entries {
		return nil, ErrTooLarge
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, ErrMalformed
	}
	p := &pkg{x: x, parts: make(map[string]*zip.File, len(zr.File)), left: x.lim.total}
	for _, f := range zr.File {
		// Part names ignore case, and the first of two with the same name is the one read.
		name := strings.ToLower(f.Name)
		if p.parts[name] == nil {
			p.parts[name] = f
		}
	}
	return p, nil
}

func (p *pkg) has(name string) bool { return p.parts[strings.ToLower(name)] != nil }

// visitor receives a part's elements in order. Elements are matched by local name only: the same
// format has two sets of namespaces (transitional and strict).
type visitor struct {
	start func(xml.StartElement) error
	end   func(local string) error
	text  func([]byte)
}

// walk reads a part as a stream, so its size does not matter to memory, and stops at the first error.
func (p *pkg) walk(name string, v visitor) error {
	f := p.parts[strings.ToLower(name)]
	if f == nil {
		return errNoPart
	}
	if f.Flags&1 != 0 {
		return ErrProtected
	}
	if f.UncompressedSize64 > uint64(min(p.x.lim.entry, p.left)) {
		return ErrTooLarge
	}
	rc, err := f.Open()
	if err != nil {
		return ErrMalformed
	}
	defer rc.Close()

	r := &partReader{p: p, r: rc}
	dec := xml.NewDecoder(r)
	depth, skipFrom := 0, 0
	for {
		r.tokenStart = dec.InputOffset()
		tok, err := dec.Token()
		if err != nil {
			if err == io.EOF && depth == 0 {
				return nil
			}
			if r.err != nil {
				return r.err
			}
			return ErrMalformed
		}
		switch t := tok.(type) {
		case xml.Directive:
			// A DOCTYPE. Office never writes one; it is how entity-expansion attacks start.
			return ErrMalformed
		case xml.StartElement:
			if depth++; depth > p.x.lim.depth {
				return ErrTooLarge
			}
			if skipFrom == 0 && v.start != nil {
				if err := v.start(t); err == errSkip {
					skipFrom = depth
				} else if err != nil {
					return err
				}
			}
		case xml.EndElement:
			if skipFrom == 0 && v.end != nil {
				if err := v.end(t.Name.Local); err != nil {
					return err
				}
			}
			if skipFrom == depth {
				skipFrom = 0
			}
			depth--
		case xml.CharData:
			if skipFrom == 0 && v.text != nil {
				v.text(t)
			}
		}
	}
}

// partReader counts what a part inflates to, whatever size its header claims, and ends the read
// when a limit is passed or the context is done.
type partReader struct {
	p          *pkg
	r          io.Reader
	read       int64
	tokenStart int64 // where in the part the token being read started
	err        error
}

func (r *partReader) Read(b []byte) (int, error) {
	if r.err == nil {
		r.err = r.check()
	}
	if r.err != nil {
		return 0, r.err
	}
	n, err := r.r.Read(b)
	r.read += int64(n)
	r.p.left -= int64(n)
	return n, err
}

func (r *partReader) check() error {
	if r.p.x.ctx.Err() != nil {
		return contextError(r.p.x.ctx)
	}
	if r.p.left <= 0 || r.read > r.p.x.lim.entry || r.read-r.tokenStart > r.p.x.lim.token {
		return ErrTooLarge
	}
	return nil
}

// optional is err without errNoPart, for a part a file may leave out.
func optional(err error) error {
	if err == errNoPart {
		return nil
	}
	return err
}

// attr is an attribute's value by local name, or "".
func attr(e xml.StartElement, local string) string {
	for _, a := range e.Attr {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

// relID is the relationship id an element names (r:id), told apart from an id of its own by its
// namespace.
func relID(e xml.StartElement) string {
	for _, a := range e.Attr {
		if a.Name.Local == "id" && a.Name.Space != "" {
			return a.Value
		}
	}
	return ""
}

// on reports whether an on/off element or attribute value means on: an absent value does.
func on(v string) bool { return v != "0" && v != "false" && v != "off" }

// rel is a relationship from one part to another.
type rel struct{ kind, target string }

// rels are a part's relationships to other parts of the file by id. Targets outside it are left out.
func (p *pkg) rels(part string) (map[string]rel, error) {
	dir, file := path.Split(part)
	out := map[string]rel{}
	err := p.walk(dir+"_rels/"+file+".rels", visitor{start: func(e xml.StartElement) error {
		if e.Name.Local != "Relationship" || strings.EqualFold(attr(e, "TargetMode"), "External") {
			return nil
		}
		target := attr(e, "Target")
		if strings.HasPrefix(target, "/") {
			target = path.Clean(target)[1:]
		} else {
			target = path.Join(dir, target)
		}
		if err := p.x.room(len(out)); err != nil {
			return err
		}
		out[attr(e, "Id")] = rel{kind: path.Base(attr(e, "Type")), target: target}
		return nil
	}})
	return out, optional(err)
}

// mainPart is the file's main part: the one its root relationships name when allowed matches it,
// else fallback.
func (p *pkg) mainPart(allowed *regexp.Regexp, fallback string) (string, error) {
	rels, err := p.rels("")
	if err != nil {
		return "", err
	}
	for _, r := range rels {
		if r.kind == "officeDocument" && allowed.MatchString(r.target) && p.has(r.target) {
			return r.target, nil
		}
	}
	if p.has(fallback) {
		return fallback, nil
	}
	return "", ErrMalformed
}
