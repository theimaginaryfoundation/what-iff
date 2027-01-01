package docextract

import (
	"encoding/xml"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var (
	xlsxMainPart  = regexp.MustCompile(`^xl/[^/]+\.xml$`)
	xlsxSheetPart = regexp.MustCompile(`^xl/worksheets/[^/]+\.xml$`)
)

const (
	// xlsxMaxBlankRows is the longest run of empty rows written as empty lines.
	xlsxMaxBlankRows = 3
)

type xlsxSheet struct {
	name, relID string
	hidden      bool
}

type xlsxReader struct {
	x       *extraction
	p       *pkg
	shared  []string
	formats []numberFormat // by cell style
	date    dateSystem
}

// xlsx writes each sheet of a workbook under a heading, one line per row with tabs between cells.
// Values are the ones the file was saved with: formulas are never worked out, and one saved
// without a result is written as the formula.
func (x *extraction) xlsx(data []byte) error {
	p, err := x.openPkg(data)
	if err != nil {
		return err
	}
	main, err := p.mainPart(xlsxMainPart, "xl/workbook.xml")
	if err != nil {
		return err
	}
	r := &xlsxReader{x: x, p: p}
	sheets, err := r.readWorkbook(main)
	if err != nil {
		return err
	}
	rels, err := p.rels(main)
	if err != nil {
		return err
	}
	if err := optional(r.readStyles()); err != nil {
		return err
	}
	if err := optional(r.readShared()); err != nil {
		return err
	}
	for i, s := range sheets {
		part := rels[s.relID].target
		if !xlsxSheetPart.MatchString(part) || !p.has(part) {
			continue // a chart sheet, or a sheet the file does not hold
		}
		title := "## " + oneLine(s.name)
		if s.hidden {
			title += " (hidden sheet)"
		}
		if i > 0 {
			title = "\n" + title
		}
		if err := x.out.line(title); err != nil {
			return err
		}
		// Each sheet gets an equal share of the room that is left, so that a long first sheet does
		// not hide the others.
		if err := r.sheet(part, x.out.left()/(len(sheets)-i)); err != nil {
			return err
		}
	}
	return nil
}

func (r *xlsxReader) readWorkbook(part string) ([]xlsxSheet, error) {
	var sheets []xlsxSheet
	err := r.p.walk(part, visitor{start: func(e xml.StartElement) error {
		switch e.Name.Local {
		case "workbookPr":
			if v := attr(e, "date1904"); v != "" && on(v) {
				r.date = date1904
			}
		case "sheet":
			if err := r.x.room(len(sheets)); err != nil {
				return err
			}
			state := attr(e, "state")
			sheets = append(sheets, xlsxSheet{name: attr(e, "name"), relID: relID(e), hidden: state != "" && state != "visible"})
		}
		return nil
	}})
	return sheets, err
}

// readStyles finds how each cell style shows a number, to tell dates from other numbers.
func (r *xlsxReader) readStyles() error {
	custom := map[string]numberFormat{}
	inCells := false
	return r.p.walk("xl/styles.xml", visitor{
		start: func(e xml.StartElement) error {
			switch e.Name.Local {
			case "numFmt":
				if err := r.x.room(len(custom)); err != nil {
					return err
				}
				custom[attr(e, "numFmtId")] = parseNumberFormat(attr(e, "formatCode"))
			case "cellXfs":
				inCells = true
			case "xf":
				if inCells {
					if err := r.x.room(len(r.formats)); err != nil {
						return err
					}
					id := attr(e, "numFmtId")
					f, ok := custom[id]
					if !ok {
						f = builtinNumberFormat(id)
					}
					r.formats = append(r.formats, f)
				}
			}
			return nil
		},
		end: func(local string) error {
			if local == "cellXfs" {
				inCells = false
			}
			return nil
		},
	})
}

// readShared reads the table of texts that cells refer to by number.
func (r *xlsxReader) readShared() error {
	var b strings.Builder
	inText, size := false, 0
	err := r.p.walk("xl/sharedStrings.xml", visitor{
		start: func(e xml.StartElement) error {
			switch e.Name.Local {
			case "si":
				b.Reset()
			case "rPh":
				return errSkip // how to pronounce the text
			case "t":
				inText = true
			}
			return nil
		},
		text: func(t []byte) {
			if inText {
				r.x.gather(&b, t)
			}
		},
		end: func(local string) error {
			switch local {
			case "t":
				inText = false
			case "si":
				s := oneLine(b.String())
				if size += len(s) + 16; size > r.x.lim.retained {
					return errFull
				}
				r.shared = append(r.shared, s)
			}
			return nil
		},
	})
	if errors.Is(err, errFull) {
		// The sheets can still be read; cells whose text is past the limit are empty.
		r.x.out.truncated = true
		return nil
	}
	return err
}

// errSheetFull ends a sheet that used up its share of the output.
var errSheetFull = errors.New("sheet limit reached")

// sheet writes one sheet's rows, up to room bytes.
func (r *xlsxReader) sheet(part string, room int) error {
	var (
		row               []string
		rowBytes          int // of the texts in row
		rowNumber, column int
		lastWritten       int
		kind, style       string
		value, formula    strings.Builder
		into              *strings.Builder
		cut               bool
	)
	stop := r.x.out.b.Len() + room
	err := r.p.walk(part, visitor{
		start: func(e xml.StartElement) error {
			switch e.Name.Local {
			case "row":
				rowNumber++
				if n := atoi(attr(e, "r")); n > rowNumber {
					rowNumber = n
				}
				row, rowBytes, column = row[:0], 0, 0
			case "c":
				if n := columnOf(attr(e, "r")); n > 0 {
					column = n
				} else {
					column++
				}
				kind, style = attr(e, "t"), attr(e, "s")
				value.Reset()
				formula.Reset()
			case "v":
				into = &value
			case "f":
				into = &formula
			case "t":
				into = &value // text kept in the cell itself
			case "rPh":
				return errSkip
			}
			return nil
		},
		text: func(t []byte) {
			if into != nil {
				r.x.gather(into, t)
			}
		},
		end: func(local string) error {
			switch local {
			case "v", "f", "t":
				into = nil
			case "c":
				text := r.cell(kind, style, value.String())
				if text == "" && formula.Len() > 0 {
					text = "=" + oneLine(formula.String())
				}
				if text == "" {
					return nil
				}
				if column > maxColumns {
					cut = true
					return nil
				}
				for len(row) < column {
					row = append(row, "")
				}
				rowBytes += len(text) - len(row[column-1])
				row[column-1] = text
				// Checked before the row is put together: its cells can all be one long shared text.
				if r.x.out.b.Len()+rowBytes > stop {
					return errSheetFull
				}
			case "row":
				text := tsvRow(row)
				if text == "" {
					return nil
				}
				if r.x.out.b.Len()+len(text) > stop {
					return errSheetFull
				}
				if err := r.blankRows(lastWritten, rowNumber); err != nil {
					return err
				}
				lastWritten = rowNumber
				return r.x.out.line(text)
			case "sheetData":
				return errSheetDone
			}
			return nil
		},
	})
	switch {
	case errors.Is(err, errSheetFull):
		r.x.out.truncated = true
		return r.x.out.line(fmt.Sprintf("[There are more rows in this sheet, from row %d on, than can be shown.]", rowNumber))
	case err != nil && !errors.Is(err, errSheetDone):
		return err
	}
	if cut {
		r.x.out.truncated = true
		return r.x.out.line(fmt.Sprintf("[This sheet has more than %d columns; the rest are not shown.]", maxColumns))
	}
	return nil
}

// errSheetDone ends a sheet after its cells: formatting, validation and the like follow them.
var errSheetDone = errors.New("sheet read")

// blankRows accounts for the empty rows between the last row written and the next.
func (r *xlsxReader) blankRows(last, next int) error {
	switch n := next - last - 1; {
	case n <= 0:
		return nil
	case n > xlsxMaxBlankRows:
		return r.x.out.line(fmt.Sprintf("[Rows %d to %d are empty.]", last+1, next-1))
	default:
		return r.x.out.line(strings.Repeat("\n", n-1))
	}
}

// cell is a cell's value as text.
func (r *xlsxReader) cell(kind, style, value string) string {
	switch kind {
	case "s":
		if i := atoi(value); value != "" && i < len(r.shared) {
			return r.shared[i]
		}
		return ""
	case "b":
		if on(value) {
			return "TRUE"
		}
		return "FALSE"
	case "str", "inlineStr", "e", "d":
		return oneLine(value)
	}
	var f numberFormat
	if i := atoi(style); i < len(r.formats) {
		f = r.formats[i]
	}
	return formatNumber(strings.TrimSpace(value), f, r.date)
}

// atoi is a count or index written in digits, 0 for anything else.
func atoi(s string) int {
	n := 0
	for _, c := range []byte(s) {
		if c < '0' || c > '9' || n > 1<<30 {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}

// columnOf is the column number in a cell reference ("C7" is 3), 0 when there is none.
func columnOf(ref string) int {
	n := 0
	for i := 0; i < len(ref) && i < 4; i++ {
		c := ref[i] | 0x20
		if c < 'a' || c > 'z' {
			break
		}
		n = n*26 + int(c-'a') + 1
	}
	return n
}
