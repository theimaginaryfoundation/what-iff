package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/theimaginaryfoundation/what-iff/internal/evalkit"
)

// cache keeps every paid output on disk, so a run after a push pays only for what changed. An
// output is found by the exact request, model and run number; checks are not part of the key, so
// changing one scores the kept outputs again for free. dir "" keeps nothing.
type cache struct{ dir string }

// cacheKey identifies one output. script is part of it because a tool loop's later requests depend
// on the scripted results.
func cacheKey(api evalkit.API, model, bodyHash string, script []ScriptStep, run int) string {
	s, _ := json.Marshal(script)
	return evalkit.SHA256Hex(fmt.Sprintf("v1\n%s\n%s\n%s\n%s\n%d", api, model, bodyHash, s, run))
}

func (c cache) path(key string) string { return filepath.Join(c.dir, key[:2], key+".json") }

func (c cache) get(key string) (Output, bool) {
	if c.dir == "" {
		return Output{}, false
	}
	b, err := os.ReadFile(c.path(key))
	if err != nil {
		return Output{}, false
	}
	var out Output
	if json.Unmarshal(b, &out) != nil {
		return Output{}, false // half written, say
	}
	out.Cached = true
	return out, true
}

func (c cache) put(key string, out Output) error {
	if c.dir == "" {
		return nil
	}
	b, err := json.Marshal(out)
	if err != nil {
		return err
	}
	tmp := c.path(key) + ".tmp"
	if err := writeFile(tmp, b); err != nil {
		return err
	}
	return os.Rename(tmp, c.path(key))
}
