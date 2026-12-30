package docextract

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// ipynbMaxOutput is the most text kept from one cell output, such as a long training log.
const ipynbMaxOutput = 20_000

// ipynbFile is a notebook with its cells still as JSON, as are a cell's outputs below. A small JSON
// value takes many times its size once decoded, so the lists that can be long are read item by item.
type ipynbFile struct {
	Cells    json.RawMessage `json:"cells"`
	Metadata struct {
		LanguageInfo struct {
			Name string `json:"name"`
		} `json:"language_info"`
	} `json:"metadata"`
}

type ipynbCell struct {
	Type    string          `json:"cell_type"`
	Source  ipynbText       `json:"source"`
	Outputs json.RawMessage `json:"outputs"`
}

type ipynbOutput struct {
	Type      string         `json:"output_type"`
	Text      ipynbText      `json:"text"`
	Data      ipynbData      `json:"data"`
	Name      string         `json:"ename"`
	Value     string         `json:"evalue"`
	Traceback ipynbTraceback `json:"traceback"`
}

// ipynbText is text the format stores either whole or as a list of lines.
type ipynbText string

func (t *ipynbText) UnmarshalJSON(b []byte) error {
	if b[0] != '[' {
		return json.Unmarshal(b, (*string)(t))
	}
	text, err := joinLines(b, "")
	*t = ipynbText(text)
	return err
}

// ipynbTraceback is a list of strings, one or more lines each.
type ipynbTraceback string

func (t *ipynbTraceback) UnmarshalJSON(b []byte) error {
	text, err := joinLines(b, "\n")
	*t = ipynbTraceback(text)
	return err
}

func joinLines(b []byte, separator string) (string, error) {
	var text strings.Builder
	first := true
	err := eachItem(b, func(item *json.Decoder) error {
		var line string
		if err := item.Decode(&line); err != nil {
			return err
		}
		if !first {
			text.WriteString(separator)
		}
		first = false
		text.WriteString(line)
		return nil
	})
	return text.String(), err
}

// ipynbTextKinds are the kinds of result whose text is shown, the first one there is.
var ipynbTextKinds = [...]string{"text/plain", "text/markdown", "text/latex"}

// ipynbData is a result in the forms a notebook keeps it in, by media type.
type ipynbData struct {
	texts   [len(ipynbTextKinds)]json.RawMessage
	picture bool
}

func (d *ipynbData) UnmarshalJSON(b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	switch tok, err := dec.Token(); {
	case err != nil:
		return err
	case tok == nil: // null
		return nil
	case tok != json.Delim('{'):
		return ErrMalformed
	}
	for dec.More() {
		kind, err := dec.Token()
		if err != nil {
			return err
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return err
		}
		name, _ := kind.(string)
		d.picture = d.picture || strings.HasPrefix(name, "image/")
		if i := slices.Index(ipynbTextKinds[:], name); i >= 0 {
			d.texts[i] = value
		}
	}
	return nil
}

// eachItem calls read for each item of a JSON list, which it decodes. null is an empty list.
func eachItem(list []byte, read func(item *json.Decoder) error) error {
	dec := json.NewDecoder(bytes.NewReader(list))
	switch tok, err := dec.Token(); {
	case err != nil:
		return err
	case tok == nil:
		return nil
	case tok != json.Delim('['):
		return ErrMalformed
	}
	for dec.More() {
		if err := read(dec); err != nil {
			return err
		}
	}
	return nil
}

// ansiCodes are the terminal colours tracebacks are printed in.
var ansiCodes = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

var codeLanguage = regexp.MustCompile(`^[A-Za-z0-9+#_.-]{1,20}$`)

// ipynb writes a notebook's cells in order under numbered headings: text cells as they are, code
// in a code block, and what the code printed or returned when that is text. Nothing is run.
func (x *extraction) ipynb(data []byte) error {
	var nb ipynbFile
	if err := json.Unmarshal(data, &nb); err != nil || len(nb.Cells) == 0 || nb.Cells[0] != '[' {
		return ErrMalformed
	}
	language := nb.Metadata.LanguageInfo.Name
	if !codeLanguage.MatchString(language) {
		language = ""
	}
	number := 0
	return eachItem(nb.Cells, func(item *json.Decoder) error {
		if x.ctx.Err() != nil {
			return contextError(x.ctx)
		}
		var c ipynbCell
		if err := item.Decode(&c); err != nil {
			return ErrMalformed
		}
		number++
		return x.ipynbCell(number, c, language)
	})
}

func (x *extraction) ipynbCell(number int, c ipynbCell, language string) error {
	heading := fmt.Sprintf("## Cell %d", number)
	if c.Type != "" {
		heading += " (" + oneLine(c.Type) + ")"
	}
	if number > 1 {
		heading = "\n" + heading
	}
	if err := x.out.line(heading); err != nil {
		return err
	}
	source := string(c.Source)
	if c.Type == "code" && source != "" {
		source = fenced(source, language)
	}
	if source != "" {
		if err := x.out.line(source); err != nil {
			return err
		}
	}
	if len(c.Outputs) == 0 {
		return nil
	}
	return eachItem(c.Outputs, func(item *json.Decoder) error {
		if x.ctx.Err() != nil {
			return contextError(x.ctx)
		}
		var o ipynbOutput
		if err := item.Decode(&o); err != nil {
			return ErrMalformed
		}
		text := o.text()
		if text == "" {
			return nil
		}
		if len(text) > ipynbMaxOutput {
			text = text[:runeCut(text, ipynbMaxOutput)] + "\n[The rest of this output is not shown.]"
			x.out.truncated = true
		}
		return x.out.line("\nOutput:\n" + fenced(text, ""))
	})
}

// text is an output's text, or a word on what it is when it has none.
func (o ipynbOutput) text() string {
	if o.Type == "error" {
		text := o.Name + ": " + o.Value
		if o.Traceback != "" {
			text = string(o.Traceback)
		}
		return strings.TrimSpace(ansiCodes.ReplaceAllString(text, ""))
	}
	if text := strings.TrimRight(string(o.Text), "\n"); text != "" {
		return ansiCodes.ReplaceAllString(text, "")
	}
	for _, raw := range o.Data.texts {
		var text ipynbText
		if len(raw) > 0 && json.Unmarshal(raw, &text) == nil && text != "" {
			return ansiCodes.ReplaceAllString(string(text), "")
		}
	}
	if o.Data.picture {
		return "[a picture]"
	}
	return ""
}

// fenced is text in a Markdown code block whose fence is longer than any in the text.
func fenced(text, language string) string {
	run, longest := 0, 2
	for _, c := range []byte(text) {
		if c != '`' {
			run = 0
			continue
		}
		run++
		longest = max(longest, run)
	}
	fence := strings.Repeat("`", longest+1)
	return fence + language + "\n" + strings.TrimRight(text, "\n") + "\n" + fence
}
