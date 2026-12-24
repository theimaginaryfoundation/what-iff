package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/internal/evalkit"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// RequestFile is one revision's rendered requests: what `requests` writes, and what `diff` and
// `run` compare.
type RequestFile struct {
	// Missing says why this revision has no requests to compare with. Then there are no Cases.
	Missing string `json:"missing,omitempty"`
	// Revision and Note say what was rendered and how, for the report.
	Revision string      `json:"revision,omitempty"`
	Note     string      `json:"note,omitempty"`
	API      evalkit.API `json:"api"`
	// Model is the model the bodies name.
	Model string `json:"model"`
	// DefaultModel is this revision's default background model.
	DefaultModel string `json:"default_model"`
	Cases        []Case `json:"cases"`
}

// Case is one fixture's request on one prompt, with everything needed to read its output.
type Case struct {
	Rig         string          `json:"rig"`
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Body        json.RawMessage `json:"body,omitempty"`
	Hash        string          `json:"hash,omitempty"`
	// Error is why the request could not be built.
	Error string `json:"error,omitempty"`

	Source string       `json:"source,omitempty"`
	Script []ScriptStep `json:"script,omitempty"`
	Checks []Check      `json:"checks,omitempty"`
	// Labels are the memories' labels by UUID, Order the labels in the order the request lists them.
	Labels map[string]string `json:"labels,omitempty"`
	Order  []string          `json:"order,omitempty"`
}

func (c *Case) key() string { return c.Rig + "/" + c.Name }

// labelled puts memory labels in place of UUIDs, which mean nothing to a reader.
func (c *Case) labelled(text string) string {
	for _, id := range sortedKeys(c.Labels) {
		text = strings.ReplaceAll(text, id, c.Labels[id])
	}
	return text
}

// scriptMemoryID is how a scripted tool result names a memory by its label.
var scriptMemoryID = regexp.MustCompile(`\{\{id:([^}]+)\}\}`)

// renderRequests builds every fixture's request. A fixture that cannot be rendered is a case with an
// Error, so one broken prompt does not hide the others.
func renderRequests(selected []*rig, fixtures map[string][]*Fixture, api evalkit.API, model string, effort models.ReasoningEffort) RequestFile {
	file := RequestFile{API: api, Model: model, DefaultModel: models.UtilityModelName}
	for _, r := range selected {
		for _, f := range fixtures[r.Name] {
			c := Case{Rig: r.Name, Name: f.Name, Description: f.Description, Source: r.Source(f), Checks: f.Checks, Labels: map[string]string{}}
			for _, m := range f.Memories {
				c.Labels[m.uuid().String()] = m.ID
				c.Order = append(c.Order, m.ID)
			}
			for _, s := range f.Script {
				s.Output = scriptMemoryID.ReplaceAllStringFunc(s.Output, func(ref string) string {
					m := Memory{ID: scriptMemoryID.FindStringSubmatch(ref)[1]}
					c.Labels[m.uuid().String()] = m.ID
					return m.uuid().String()
				})
				c.Script = append(c.Script, s)
			}
			body, err := renderCase(r, f, api, model, effort)
			if err != nil {
				c.Error = err.Error()
			} else {
				c.Body, c.Hash = body, evalkit.SHA256Hex(string(body))
			}
			file.Cases = append(file.Cases, c)
		}
	}
	return file
}

func renderCase(r *rig, f *Fixture, api evalkit.API, model string, effort models.ReasoningEffort) (json.RawMessage, error) {
	built, err := r.Build(f)
	if err != nil {
		return nil, err
	}
	return built.body(api, model, effort)
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	return writeFile(path, b)
}

func writeFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

// readRequests loads a request file. Its bodies are compacted back to the bytes that were hashed,
// which are the bytes `run` sends.
func readRequests(path string) (*RequestFile, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var file RequestFile
	if err := json.Unmarshal(b, &file); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for i := range file.Cases {
		c := &file.Cases[i]
		if c.Error != "" {
			continue
		}
		var buf bytes.Buffer
		if err := json.Compact(&buf, c.Body); err != nil {
			return nil, fmt.Errorf("%s: %s: %w", path, c.key(), err)
		}
		if c.Body = buf.Bytes(); evalkit.SHA256Hex(buf.String()) != c.Hash {
			return nil, fmt.Errorf("%s: %s: the body does not match its hash", path, c.key())
		}
		ids := map[string]bool{}
		for _, id := range c.Order {
			ids[id] = true
		}
		for j := range c.Checks {
			if err := c.Checks[j].validate(ids); err != nil {
				return nil, fmt.Errorf("%s: %s: %w", path, c.key(), err)
			}
		}
	}
	return &file, nil
}

// withModel names another model in a rendered body.
func withModel(body json.RawMessage, from, to string) (json.RawMessage, error) {
	if from == to {
		return body, nil
	}
	name := func(m string) []byte {
		b, _ := json.Marshal(m)
		return append([]byte(`"model":`), b...)
	}
	// Quotes inside a prompt are escaped, so only the real field matches.
	if n := bytes.Count(body, name(from)); n != 1 {
		return nil, fmt.Errorf("the request names its model %d times", n)
	}
	return bytes.Replace(body, name(from), name(to), 1), nil
}
