package docextract

import (
	"encoding/xml"
	"regexp"
	"strconv"
	"strings"
)

var docxMainPart = regexp.MustCompile(`^word/[^/]+\.xml$`)

// docx writes a Word file's text: headings as Markdown headings, list items with their numbers or
// bullets, tables as tab-separated rows, and foot- and endnotes at the end. Left out: deleted and
// hidden text, headers and footers, comments (the comment tools read those) and pictures.
func (x *extraction) docx(data []byte) error {
	p, err := x.openPkg(data)
	if err != nil {
		return err
	}
	main, err := p.mainPart(docxMainPart, "word/document.xml")
	if err != nil {
		return err
	}
	d := &docxReader{x: x, p: p, styles: map[string]docxStyle{}, lists: newDocxLists()}
	if err := optional(d.readStyles()); err != nil {
		return err
	}
	if err := optional(d.lists.read(p)); err != nil {
		return err
	}
	if err := d.story(main, ""); err != nil {
		return err
	}
	for _, notes := range []struct{ part, element, mark string }{
		{"word/footnotes.xml", "footnote", "^"},
		{"word/endnotes.xml", "endnote", "^e"},
	} {
		d.noteMark = notes.mark
		if err := optional(d.story(notes.part, notes.element)); err != nil {
			return err
		}
	}
	return nil
}

// docxStyle is what a paragraph style says about a paragraph.
type docxStyle struct {
	basedOn string
	heading int // 1 to 9, 0 for none
	numID   string
	level   int
}

type docxReader struct {
	x      *extraction
	p      *pkg
	styles map[string]docxStyle
	lists  *docxLists

	paragraphs []*docxParagraph // open ones: a text box puts paragraphs inside a paragraph
	tables     []*docxTable     // open ones: a cell can hold a table
	inText     bool
	hidden     bool // the open run is hidden text
	inRun      bool
	lastWasRow bool
	lastWasLi  bool
	noteMark   string
	noteLabel  string // goes before a note's first paragraph
}

type docxParagraph struct {
	b       strings.Builder
	style   string
	heading int
	numID   string
	level   int
	hasNum  bool
}

type docxTable struct {
	row  []string
	cell strings.Builder
	span int
}

var headingStyleName = regexp.MustCompile(`(?i)^heading ([1-9])$`)

// readStyles finds the styles that make a paragraph a heading or a list item. Their names are the
// same in every language; their ids are not.
func (d *docxReader) readStyles() error {
	id := ""
	var s docxStyle
	return d.p.walk("word/styles.xml", visitor{
		start: func(e xml.StartElement) error {
			val := attr(e, "val")
			switch e.Name.Local {
			case "style":
				id, s = "", docxStyle{}
				if attr(e, "type") == "paragraph" {
					id = attr(e, "styleId")
				}
			case "name":
				if m := headingStyleName.FindStringSubmatch(val); m != nil {
					s.heading, _ = strconv.Atoi(m[1])
				} else if strings.EqualFold(val, "title") {
					s.heading = 1
				}
			case "basedOn":
				s.basedOn = val
			case "outlineLvl":
				if s.heading == 0 {
					s.heading = outlineHeading(val)
				}
			case "numId":
				s.numID = val
			case "ilvl":
				s.level = listLevel(val)
			}
			return nil
		},
		end: func(local string) error {
			if local == "style" && id != "" {
				if err := d.x.room(len(d.styles)); err != nil {
					return err
				}
				d.styles[id] = s
			}
			return nil
		},
	})
}

// style is a style with what it inherits filled in.
func (d *docxReader) style(id string) docxStyle {
	s := d.styles[id]
	for base, n := s.basedOn, 0; base != "" && n < 10; n++ {
		b := d.styles[base]
		if s.heading == 0 {
			s.heading = b.heading
		}
		if s.numID == "" {
			s.numID, s.level = b.numID, b.level
		}
		base = b.basedOn
	}
	return s
}

// outlineHeading is the heading level of an outline level, which counts from 0; 9 is body text.
func outlineHeading(val string) int {
	if n, err := strconv.Atoi(val); err == nil && n >= 0 && n < 9 {
		return n + 1
	}
	return 0
}

// story writes the text of a part. In a part of notes, note is the element each is in.
func (d *docxReader) story(part, note string) error {
	return d.p.walk(part, visitor{
		start: func(e xml.StartElement) error { return d.start(e, note) },
		end:   d.end,
		text: func(b []byte) {
			if d.inText && !d.hidden && len(d.paragraphs) > 0 {
				d.x.gather(&d.top().b, b)
			}
		},
	})
}

func (d *docxReader) top() *docxParagraph { return d.paragraphs[len(d.paragraphs)-1] }

// add puts s in the open paragraph, for an element of a run that stands for text.
func (d *docxReader) add(s string) {
	if d.inRun && !d.hidden && len(d.paragraphs) > 0 {
		d.top().b.WriteString(s)
	}
}

func (d *docxReader) start(e xml.StartElement, note string) error {
	val := attr(e, "val")
	switch e.Name.Local {
	case note:
		if t := attr(e, "type"); t != "" && t != "normal" {
			return errSkip // the line between the text and the notes
		}
		d.noteLabel = "[" + d.noteMark + attr(e, "id") + "]: "
	case "Fallback", "moveFrom", "del":
		return errSkip // a second copy of a text box, and text a tracked change took away
	case "p":
		d.paragraphs = append(d.paragraphs, &docxParagraph{})
	case "r":
		d.inRun, d.hidden = true, false
	case "vanish":
		if d.inRun {
			d.hidden = on(val)
		}
	case "t":
		d.inText = true
	case "tab":
		d.add("\t") // outside a run this defines a tab stop, which add ignores
	case "br", "cr":
		d.add("\n")
	case "noBreakHyphen":
		d.add("-")
	case "footnoteReference":
		d.add("[^" + attr(e, "id") + "]")
	case "endnoteReference":
		d.add("[^e" + attr(e, "id") + "]")
	case "tbl":
		d.tables = append(d.tables, &docxTable{})
	}
	if len(d.paragraphs) > 0 {
		p := d.top()
		switch e.Name.Local {
		case "pStyle":
			p.style = val
		case "outlineLvl":
			p.heading = outlineHeading(val)
		case "numId":
			p.numID, p.hasNum = val, true
		case "ilvl":
			p.level = listLevel(val)
		}
	}
	if len(d.tables) > 0 {
		t := d.tables[len(d.tables)-1]
		switch e.Name.Local {
		case "tr":
			t.row = nil
		case "tc":
			t.cell.Reset()
			t.span = 1
		case "gridSpan":
			if n, err := strconv.Atoi(val); err == nil && n > 1 {
				t.span = min(n, 64)
			}
		}
	}
	return nil
}

func (d *docxReader) end(local string) error {
	switch local {
	case "t":
		d.inText = false
	case "r":
		d.inRun, d.hidden = false, false
	case "p":
		if len(d.paragraphs) == 0 {
			return nil
		}
		p := d.top()
		d.paragraphs = d.paragraphs[:len(d.paragraphs)-1]
		return d.paragraph(p)
	}
	if len(d.tables) == 0 {
		return nil
	}
	t := d.tables[len(d.tables)-1]
	switch local {
	case "tc":
		if text := oneLine(t.cell.String()); len(t.row) < maxColumns {
			t.row = append(t.row, text)
		} else if text != "" {
			d.x.out.truncated = true
		}
		for ; t.span > 1 && len(t.row) < maxColumns; t.span-- {
			t.row = append(t.row, "")
		}
		t.cell.Reset()
	case "tr":
		row := t.row
		t.row = nil
		if len(d.tables) > 1 { // a table in a cell becomes text of that cell
			d.toCell(d.tables[len(d.tables)-2], strings.Join(row, " "))
			return nil
		}
		if text := tsvRow(row); text != "" {
			if err := d.gap(!d.lastWasRow); err != nil {
				return err
			}
			d.lastWasRow = true
			return d.x.out.line(text)
		}
	case "tbl":
		d.tables = d.tables[:len(d.tables)-1]
	}
	return nil
}

// toCell adds text to a table's open cell, up to what the whole output can hold: text in tables
// inside tables is copied outwards once for each of them.
func (d *docxReader) toCell(t *docxTable, text string) {
	if t.cell.Len()+len(text) > d.x.lim.output {
		d.x.out.truncated = true
		return
	}
	t.cell.WriteString(" " + text)
}

// gap writes a blank line when want and something is above it.
func (d *docxReader) gap(want bool) error {
	d.lastWasRow, d.lastWasLi = false, false
	if !want || d.x.out.empty() {
		return nil
	}
	return d.x.out.line("")
}

func (d *docxReader) paragraph(p *docxParagraph) error {
	text := strings.TrimSpace(p.b.String())
	style := d.style(p.style)
	if !p.hasNum {
		p.numID, p.level = style.numID, max(p.level, style.level)
	}
	label := d.lists.label(p.numID, p.level) // also for an empty item, which Word counts
	if text == "" {
		return nil
	}
	if d.noteLabel != "" {
		text, d.noteLabel = d.noteLabel+text, ""
	}
	if len(d.tables) > 0 {
		d.toCell(d.tables[len(d.tables)-1], label+text)
		return nil
	}
	heading := p.heading
	if heading == 0 {
		heading = style.heading
	}
	switch {
	case heading > 0:
		if label == "- " {
			label = ""
		}
		text = strings.Repeat("#", min(heading, 6)) + " " + label + oneLine(text)
	case label != "":
		wasLi := d.lastWasLi
		if err := d.gap(!wasLi); err != nil {
			return err
		}
		d.lastWasLi = true
		return d.x.out.line(strings.Repeat("  ", p.level) + label + text)
	}
	if err := d.gap(true); err != nil {
		return err
	}
	return d.x.out.line(text)
}
