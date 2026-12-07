package onboarding

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
)

// builtinFS holds the built-in catalogue: catalogue.json plus the prompts it points at.
//
//go:embed catalogue
var builtinFS embed.FS

const builtinCatalogueFile = "catalogue/catalogue.json"

var (
	builtinOnce sync.Once
	builtinCat  *Catalogue
	builtinErr  error
)

// BuiltinCatalogue returns the catalogue embedded in the binary (internal/onboarding/catalogue).
// Each call returns a fresh copy, so a caller may change it.
func BuiltinCatalogue() (*Catalogue, error) {
	builtinOnce.Do(func() {
		builtinCat, builtinErr = LoadCatalogueFS(builtinFS, builtinCatalogueFile)
	})
	if builtinErr != nil {
		return nil, builtinErr
	}
	return cloneCatalogue(builtinCat)
}

// LoadCatalogueFile reads a catalogue from a JSON file on disk; system_prompt_file paths are
// relative to its directory.
func LoadCatalogueFile(name string) (*Catalogue, error) {
	dir, base := filepath.Split(filepath.Clean(name))
	if dir == "" {
		dir = "."
	}
	return LoadCatalogueFS(os.DirFS(dir), base)
}

// LoadCatalogueFS reads and validates a catalogue at name in fsys, reading each inline
// personality's system_prompt_file (relative to name) into its system_prompt.
func LoadCatalogueFS(fsys fs.FS, name string) (*Catalogue, error) {
	raw, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, fmt.Errorf("read onboarding catalogue: %w", err)
	}
	cat, err := ParseCatalogue(raw)
	if err != nil {
		return nil, err
	}
	dir := path.Dir(name)
	for i := range cat.Categories {
		for j := range cat.Categories[i].Options {
			p := cat.Categories[i].Options[j].Personality
			if p == nil || p.SystemPromptFile == "" {
				continue
			}
			file := path.Clean(path.Join(dir, filepath.ToSlash(p.SystemPromptFile)))
			if !fs.ValidPath(file) {
				return nil, fmt.Errorf("%w: option %q: system_prompt_file %q is outside the catalogue", ErrInvalidCatalogue, cat.Categories[i].Options[j].ID, p.SystemPromptFile)
			}
			prompt, err := fs.ReadFile(fsys, file)
			if err != nil {
				return nil, fmt.Errorf("%w: option %q: %v", ErrInvalidCatalogue, cat.Categories[i].Options[j].ID, err)
			}
			p.SystemPrompt = strings.TrimSpace(string(prompt))
			p.SystemPromptFile = ""
		}
	}
	if err := cat.Validate(); err != nil {
		return nil, err
	}
	return cat, nil
}

// ParseCatalogue decodes catalogue JSON, rejecting unknown fields so a typo is not silently
// ignored. It does not validate; call Validate (prompts may still be in files).
func ParseCatalogue(raw []byte) (*Catalogue, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var cat Catalogue
	if err := dec.Decode(&cat); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidCatalogue, err)
	}
	return &cat, nil
}

func cloneCatalogue(c *Catalogue) (*Catalogue, error) {
	raw, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	var out Catalogue
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
