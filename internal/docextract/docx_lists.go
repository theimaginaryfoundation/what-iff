package docextract

import (
	"encoding/xml"
	"strconv"
	"strings"
)

// docxListLevels is how many levels a Word list has.
const docxListLevels = 9

// docxLists works out the number or bullet in front of a list item, which the document leaves to
// the reader: it only says which list a paragraph is in, and people refer to "clause 4.2".
type docxLists struct {
	definitions map[string]*docxListDef
	lists       map[string]*docxList
}

type docxListDef struct {
	levels [docxListLevels]docxListLevel
	counts [docxListLevels]int // how far the numbering has come
}

type docxListLevel struct {
	format string // "decimal", "bullet", ...
	text   string // what is shown, "%1.%2" for the numbers of levels 1 and 2
	start  int
}

type docxList struct {
	def     *docxListDef
	restart map[int]int // levels this list starts again, and where from
}

func newDocxLists() *docxLists {
	return &docxLists{definitions: map[string]*docxListDef{}, lists: map[string]*docxList{}}
}

func listLevel(val string) int {
	n, _ := strconv.Atoi(val)
	return max(0, min(n, docxListLevels-1))
}

func (l *docxLists) read(p *pkg) error {
	var def *docxListDef
	var list *docxList
	level := 0
	return p.walk("word/numbering.xml", visitor{start: func(e xml.StartElement) error {
		val := attr(e, "val")
		switch e.Name.Local {
		case "abstractNum":
			if err := p.x.room(len(l.definitions)); err != nil {
				return err
			}
			def, list = &docxListDef{}, nil
			for i := range def.levels {
				def.levels[i].start = 1
			}
			l.definitions[attr(e, "abstractNumId")] = def
		case "lvl":
			if list != nil {
				return errSkip // a list that changes a level's look: rare, and only looks
			}
			level = listLevel(attr(e, "ilvl"))
		case "num":
			if err := p.x.room(len(l.lists)); err != nil {
				return err
			}
			list = &docxList{}
			l.lists[attr(e, "numId")] = list
		case "abstractNumId":
			if list != nil {
				list.def = l.definitions[val]
			}
		case "lvlOverride":
			level = listLevel(attr(e, "ilvl"))
		case "startOverride":
			if n, err := strconv.Atoi(val); err == nil && list != nil {
				if list.restart == nil {
					list.restart = map[int]int{}
				}
				list.restart[level] = n
			}
		}
		if def != nil && list == nil {
			switch e.Name.Local {
			case "numFmt":
				def.levels[level].format = val
			case "lvlText":
				def.levels[level].text = val
			case "start":
				if n, err := strconv.Atoi(val); err == nil {
					def.levels[level].start = n
				}
			}
		}
		return nil
	}})
}

// label is what goes in front of the next item of a list at level ("- ", "2. ", "4.2 "), and
// counts the item. It is "" for a paragraph that is in no list.
func (l *docxLists) label(id string, level int) string {
	list := l.lists[id]
	if id == "" || id == "0" || list == nil || list.def == nil {
		return ""
	}
	def := list.def
	if len(list.restart) > 0 {
		for lvl, n := range list.restart {
			def.counts[lvl] = n - def.levels[lvl].start
		}
		list.restart = nil
	}
	def.counts[level]++
	for i := level + 1; i < docxListLevels; i++ {
		def.counts[i] = 0
	}
	switch def.levels[level].format {
	case "bullet", "":
		return "- "
	case "none":
		return ""
	}
	text := def.levels[level].text
	for i := 0; i <= level; i++ {
		n := def.levels[i].start + max(def.counts[i], 1) - 1
		text = strings.ReplaceAll(text, "%"+strconv.Itoa(i+1), listNumber(n, def.levels[i].format))
	}
	if text = oneLine(text); text == "" || len(text) > 64 {
		return ""
	}
	return text + " "
}

// listNumber writes n in a list's number format; formats this does not know are written in digits.
func listNumber(n int, format string) string {
	if n < 1 || n > 3999 {
		return strconv.Itoa(n)
	}
	switch format {
	case "lowerLetter", "upperLetter": // a to z, then aa, bb
		s := strings.Repeat(string(rune('a'+(n-1)%26)), min((n-1)/26+1, 8))
		if format == "upperLetter" {
			return strings.ToUpper(s)
		}
		return s
	case "lowerRoman":
		return strings.ToLower(roman(n))
	case "upperRoman":
		return roman(n)
	}
	return strconv.Itoa(n)
}

func roman(n int) string {
	var b strings.Builder
	for _, d := range []struct {
		value int
		text  string
	}{{1000, "M"}, {900, "CM"}, {500, "D"}, {400, "CD"}, {100, "C"}, {90, "XC"}, {50, "L"}, {40, "XL"}, {10, "X"}, {9, "IX"}, {5, "V"}, {4, "IV"}, {1, "I"}} {
		for ; n >= d.value; n -= d.value {
			b.WriteString(d.text)
		}
	}
	return b.String()
}
