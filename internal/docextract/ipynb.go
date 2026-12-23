package docextract

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// ipynbMaxOutput is the most text kept from one cell output, such as a long training log.
const ipynbMaxOutput = 20_000

type ipynbFile struct {
	Cells    []ipynbCell `json:"cells"`
	Metadata struct {
		LanguageInfo struct {
			Name string `json:"name"`
		} `json:"language_info"`
	} `json:"metadata"`
}

type ipynbCell struct {
	Type    string        `json:"cell_type"`
	Source  ipynbText     `json:"source"`
	Outputs []ipynbOutput `json:"outputs"`
}

type ipynbOutput struct {
	Type      string                     `json:"output_type"`
	Text      ipynbText                  `json:"text"`
	Data      map[string]json.RawMessage `json:"data"`
	Name      string                     `json:"ename"`
	Value     string                     `json:"evalue"`
	Traceback []string                   `json:"traceback"`
}

// ipynbText is text the format stores either whole or as a list of lines.
type ipynbText string

func (t *ipynbText) UnmarshalJSON(b []byte) error {
	var lines []string
	if err := json.Unmarshal(b, &lines); err == nil {
		*t = ipynbText(strings.Join(lines, ""))
		return nil
	}
	return json.Unmarshal(b, (*string)(t))
}

// ansiCodes are the terminal colours tracebacks are printed in.
var ansiCodes = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

var codeLanguage = regexp.MustCompile(`^[A-Za-z0-9+#_.-]{1,20}$`)

// ipynb writes a notebook's cells in order under numbered headings: text cells as they are, code
// in a code block, and what the code printed or returned when that is text. Nothing is run.
func (x *extraction) ipynb(data []byte) error {
	var nb ipynbFile
	if err := json.Unmarshal(data, &nb); err != nil || nb.Cells == nil {
		return ErrMalformed
	}
	language := nb.Metadata.LanguageInfo.Name
	if !codeLanguage.MatchString(language) {
		language = ""
	}
	for i, c := range nb.Cells {
		if x.ctx.Err() != nil {
			return contextError(x.ctx)
		}
		heading := fmt.Sprintf("## Cell %d", i+1)
		if c.Type != "" {
			heading += " (" + oneLine(c.Type) + ")"
		}
		if i > 0 {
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
		for _, o := range c.Outputs {
			text := o.text()
			if text == "" {
				continue
			}
			if len(text) > ipynbMaxOutput {
				text = text[:runeCut(text, ipynbMaxOutput)] + "\n[The rest of this output is not shown.]"
				x.out.truncated = true
			}
			if err := x.out.line("\nOutput:\n" + fenced(text, "")); err != nil {
				return err
			}
		}
	}
	return nil
}

// text is an output's text, or a word on what it is when it has none.
func (o ipynbOutput) text() string {
	if o.Type == "error" {
		text := o.Name + ": " + o.Value
		if len(o.Traceback) > 0 {
			text = strings.Join(o.Traceback, "\n")
		}
		return strings.TrimSpace(ansiCodes.ReplaceAllString(text, ""))
	}
	if text := strings.TrimRight(string(o.Text), "\n"); text != "" {
		return ansiCodes.ReplaceAllString(text, "")
	}
	for _, kind := range []string{"text/plain", "text/markdown", "text/latex"} {
		var text ipynbText
		if raw, ok := o.Data[kind]; ok && json.Unmarshal(raw, &text) == nil && text != "" {
			return ansiCodes.ReplaceAllString(string(text), "")
		}
	}
	for kind := range o.Data {
		if strings.HasPrefix(kind, "image/") {
			return "[a picture]"
		}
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
