package docextract

import (
	"encoding/xml"
	"fmt"
	"regexp"
	"strings"
)

var (
	pptxMainPart  = regexp.MustCompile(`^ppt/[^/]+\.xml$`)
	pptxSlidePart = regexp.MustCompile(`^ppt/slides/[^/]+\.xml$`)
	pptxNotesPart = regexp.MustCompile(`^ppt/notesslides/[^/]+\.xml$`)
)

// pptx writes each slide of a deck under a heading with its title, in the order they are shown,
// followed by its speaker notes. Text inside charts, SmartArt and pictures is left out.
func (x *extraction) pptx(data []byte) error {
	p, err := x.openPkg(data)
	if err != nil {
		return err
	}
	main, err := p.mainPart(pptxMainPart, "ppt/presentation.xml")
	if err != nil {
		return err
	}
	var ids []string
	if err := p.walk(main, visitor{start: func(e xml.StartElement) error {
		if e.Name.Local == "sldId" {
			if err := x.room(len(ids)); err != nil {
				return err
			}
			ids = append(ids, relID(e))
		}
		return nil
	}}); err != nil {
		return err
	}
	rels, err := p.rels(main)
	if err != nil {
		return err
	}
	for i, id := range ids {
		part := rels[id].target
		if !pptxSlidePart.MatchString(part) || !p.has(part) {
			continue
		}
		s, err := x.pptxShapes(p, part)
		if err != nil {
			return err
		}
		heading := fmt.Sprintf("## Slide %d", i+1)
		if s.hidden {
			heading += " (hidden)"
		}
		if s.title != "" {
			heading += ": " + s.title
		}
		if i > 0 {
			heading = "\n" + heading
		}
		for _, line := range append([]string{heading}, s.lines...) {
			if err := x.out.line(line); err != nil {
				return err
			}
		}
		if s.cut {
			return errFull
		}
		if err := x.pptxNotes(p, part); err != nil {
			return err
		}
	}
	return nil
}

func (x *extraction) pptxNotes(p *pkg, slide string) error {
	rels, err := p.rels(slide)
	if err != nil {
		return err
	}
	for _, r := range rels {
		if r.kind != "notesSlide" || !pptxNotesPart.MatchString(strings.ToLower(r.target)) || !p.has(r.target) {
			continue
		}
		notes, err := x.pptxShapes(p, r.target)
		if err != nil || len(notes.lines) == 0 {
			return err
		}
		for _, line := range append([]string{"\nSpeaker notes:"}, notes.lines...) {
			if err := x.out.line(line); err != nil {
				return err
			}
		}
		return nil // a slide has one page of notes
	}
	return nil
}

// pptxText is the text on a slide or a page of notes.
type pptxText struct {
	title  string
	lines  []string
	hidden bool
	cut    bool // there was more than the output has room for
}

func (x *extraction) pptxShapes(p *pkg, part string) (pptxText, error) {
	var (
		out         pptxText
		size        int
		title       strings.Builder
		paragraph   strings.Builder
		row         []string
		cell        strings.Builder
		placeholder string // what the open shape stands in for: "title", "body", ...
		level       int
		inText      bool
		inTable     bool
	)
	err := p.walk(part, visitor{
		start: func(e xml.StartElement) error {
			switch e.Name.Local {
			case "sld":
				if v := attr(e, "show"); v != "" {
					out.hidden = !on(v)
				}
			case "Fallback":
				return errSkip // a second copy of the shape for old versions
			case "sp":
				placeholder = ""
			case "ph":
				placeholder = attr(e, "type")
			case "tbl":
				inTable = true
			case "tr":
				row = nil
			case "tc":
				cell.Reset()
			case "p":
				paragraph.Reset()
				level = 0
			case "pPr":
				level = min(atoi(attr(e, "lvl")), 8)
			case "br":
				paragraph.WriteByte(' ')
			case "t":
				inText = true
			}
			return nil
		},
		text: func(t []byte) {
			if inText {
				x.gather(&paragraph, t)
			}
		},
		end: func(local string) error {
			line := ""
			switch local {
			case "t":
				inText = false
			case "p":
				text := oneLine(paragraph.String())
				paragraph.Reset()
				switch placeholder {
				case "sldNum", "dt", "ftr", "hdr", "sldImg":
					return nil // on every slide
				case "title", "ctrTitle":
					title.WriteString(" " + text)
					size += len(text) + 1
					return nil
				}
				if inTable {
					x.gather(&cell, []byte(" "+text))
					return nil
				}
				if text != "" {
					line = strings.Repeat("  ", level) + text
				}
			case "sp":
				placeholder = ""
			case "tc":
				if text := oneLine(cell.String()); len(row) < maxColumns {
					row = append(row, text)
				} else if text != "" {
					x.out.truncated = true
				}
				cell.Reset()
			case "tr":
				line = tsvRow(row)
			case "tbl":
				inTable = false
			}
			if line != "" {
				out.lines = append(out.lines, line)
				size += len(line) + 1
			}
			if size > x.out.left() {
				out.cut = true
				return errFull
			}
			return nil
		},
	})
	if err == errFull {
		err = nil
	}
	out.title = oneLine(title.String())
	return out, err
}
