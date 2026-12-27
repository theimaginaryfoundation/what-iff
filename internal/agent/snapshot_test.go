package agent

import (
	"cmp"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider/modeltest"
)

var updateContexts = flag.Bool("update-contexts", false, "rewrite the context snapshots in testdata/contexts")

// publicSnapshots is where this repository's snapshots are: contexts and turns.
const publicSnapshots = "testdata"

var (
	// snapshotDir is where this build's snapshots are. A build that adds to the agent (an overlay)
	// sets it in an init of its own tests, and keeps there only what differs from publicSnapshots.
	// SNAPSHOT_DIR overrides both, to write into a source tree the build was copied from.
	snapshotDir = publicSnapshots
	// overlayContexts, when an overlay sets it, names the context cases it runs: a few that show all
	// it changes, rather than a second copy of every case.
	overlayContexts []string
	// prepareSnapWorld, when an overlay sets it, adds what its accounts have to a new world.
	prepareSnapWorld func(w *snapWorld)
	// chargedAfter, when an overlay sets it, says what its ledger gained in a turn.
	chargedAfter func(w *snapWorld) []string
)

// snapCase is a conversation whose requests are kept.
type snapCase struct {
	name  string
	about string
	// everyAPI also takes the case through the other vendors' formats.
	everyAPI bool
	run      func(w *snapWorld)
}

// apiFiles is what each API is called in a file name.
var apiFiles = map[string]string{
	modeltest.OpenAI.Name: "openai", modeltest.Claude.Name: "claude", modeltest.Gemini.Name: "gemini", modeltest.Mistral.Name: "chat-completions",
}

// TestContextSnapshots runs each conversation in contextCases through the real agent and compares
// every request the model would have received with the one kept in testdata/contexts, byte for
// byte. A change to what a model is shown is a change to those files: read the diff, and if it is
// what you meant, `make contexts` accepts it. See docs/context-snapshots.md.
func TestContextSnapshots(t *testing.T) {
	type run struct {
		snapCase
		api modeltest.Vendor
		w   *snapWorld
	}
	var runs []*run
	for _, name := range overlayContexts {
		require.True(t, slices.ContainsFunc(contextCases, func(c snapCase) bool { return c.name == name }), "there is no case %q", name)
	}
	for _, c := range contextCases {
		if overlayContexts != nil && !slices.Contains(overlayContexts, c.name) {
			continue
		}
		apis := []modeltest.Vendor{modeltest.OpenAI}
		if c.everyAPI {
			apis = modeltest.Vendors
		}
		for _, api := range apis {
			runs = append(runs, &run{snapCase: c, api: api})
		}
	}
	// The conversations run side by side; their files are then compared in the listed order, since
	// shared text is numbered in the order it is met.
	t.Run("run", func(t *testing.T) {
		for _, r := range runs {
			t.Run(r.name+"/"+apiFiles[r.api.Name], func(t *testing.T) {
				t.Parallel()
				// A case that stores something invalid fails alone rather than ending the test binary.
				defer func() {
					if p := recover(); p != nil {
						t.Fatalf("the case is wrong: %v", p)
					}
				}()
				w := newSnapWorld(t, r.api)
				r.run(w)
				require.NotEmpty(t, w.sent, "the case sent nothing")
				checkPromptCache(t, w)
				r.w = w
			})
		}
	})
	if t.Failed() {
		return
	}
	if len(runs) == 0 || slices.ContainsFunc(runs, func(r *run) bool { return r.w == nil }) {
		t.Skip(onlySomeRan)
	}

	shared := &snapShared{files: map[string]*snapSharedFile{}, tools: map[string][]string{}}
	files := map[string]string{}
	var sizes strings.Builder
	sizes.WriteString("Tokens in each request (counted as OpenAI's cl100k_base, images left out), and how many of them the\n" +
		"request before it already sent in the same place, which is what a prompt cache can reuse.\n\n")
	fmt.Fprintf(&sizes, "%-44s %-17s %7s %7s %7s\n", "case", "format", "request", "tokens", "reused")
	for _, r := range runs {
		files[r.name+"."+apiFiles[r.api.Name]+".txt"] = renderCase(t, r.snapCase, r.w, shared, &sizes)
	}
	files["sizes.txt"] = sizes.String()
	for name, f := range shared.files {
		var b strings.Builder
		names := slices.Clone(f.names)
		slices.Sort(names)
		for _, n := range names {
			fmt.Fprintf(&b, "=== %s ===\n%s\n\n", n, strings.TrimRight(f.texts[n], "\n"))
		}
		files["shared/"+name] = b.String()
	}
	compareSnapshots(t, "contexts", files)
}

// renderCase lays out a case's requests. Each leaves out what the one before it already sent in
// the same place.
func renderCase(t testing.TB, c snapCase, w *snapWorld, shared *snapShared, sizes *strings.Builder) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n%s (%s)\n", c.about, w.api.Name, w.api.Model)
	var newIDs []string
	var before snapBlocks
	for i, req := range w.sent {
		blocks := blocksOf(t, req.body)
		same := before.shares(blocks)
		body := parseSnap(t, req.body)
		shared.tidy(w, body, &newIDs)

		title := fmt.Sprintf("request %d: turn %d", i+1, req.turn)
		if req.call > 1 {
			title += fmt.Sprintf(", call %d", req.call)
		}
		fmt.Fprintf(&b, "\n======== %s ========\n", title)
		if req.startsOver != "" {
			fmt.Fprintf(&b, "(the prompt cache starts over: %s)\n", req.startsOver)
		}
		b.WriteString(renderRequest(shared, apiFiles[w.api.Name], body, blocks.tools, same, i))

		counter := provider.NewTokenCounter()
		count := func(blocks []string) int {
			n := 0
			for _, raw := range blocks {
				got, err := counter.CountTokens(withoutImages(raw))
				require.NoError(t, err)
				n += got
			}
			return n
		}
		fmt.Fprintf(sizes, "%-44s %-17s %7d %7d %7d\n", c.name, apiFiles[w.api.Name], i+1, count(blocks.raw), count(blocks.raw[:same]))
		before = blocks
	}
	return b.String()
}

func renderRequest(shared *snapShared, api string, body *snapNode, tools, same, before int) string {
	var b strings.Builder
	lists := []string{"tools", "system", "instructions", "messages", "input"}
	b.WriteString(body.without(lists...).String())

	if defs := body.get("tools"); defs != nil {
		names := make([]string, len(defs.items))
		for i, def := range defs.items {
			names[i] = shared.keep("tools-"+api+".txt", toolNameOf(def), def.String())
		}
		b.WriteString("tools:")
		if same >= tools {
			fmt.Fprintf(&b, " the same as request %d\n", before)
		} else {
			b.WriteString(shared.toolList(api, names))
		}
	}
	at := tools
	for _, field := range lists[1:] {
		v := body.get(field)
		if v == nil {
			continue
		}
		if v.kind != '[' {
			if at < same {
				fmt.Fprintf(&b, "%s: the same as request %d\n", field, before)
			} else {
				b.WriteString(field + ":")
				v.write(&b, "  ")
			}
			at++
			continue
		}
		skip := min(max(same-at, 0), len(v.items))
		at += len(v.items)
		b.WriteString(field + ":")
		if skip == len(v.items) && skip > 0 {
			fmt.Fprintf(&b, " the same as request %d\n", before)
			continue
		}
		if skip > 0 {
			fmt.Fprintf(&b, " the first %d the same as request %d, then", skip, before)
		}
		(&snapNode{kind: '[', items: v.items[skip:]}).write(&b, "  ")
	}
	return b.String()
}

func toolNameOf(def *snapNode) string {
	if fn := def.get("function"); fn != nil {
		def = fn
	}
	for _, field := range []string{"name", "type"} {
		if v := def.get(field); v != nil {
			return v.text
		}
	}
	return "unnamed"
}

func withoutImages(raw string) string {
	return imageData.ReplaceAllString(raw, "")
}

// checkPromptCache fails when a request drops something a prompt cache would have reused.
//
// Vendors reuse the longest start of a request they have seen before: tools, then the system
// prompt, then messages. So a turn's later calls must begin with everything the earlier ones sent,
// and the next turn must begin with the tools, the system prompt and the whole history of the one
// before it. What is only for the moment (memories, moods, the time) belongs after the history. A
// case that has a reason to start over says so with startsOver.
func checkPromptCache(t testing.TB, w *snapWorld) {
	t.Helper()
	for i := 1; i < len(w.sent); i++ {
		prev, req := w.sent[i-1], w.sent[i]
		was, now := blocksOf(t, prev.body), blocksOf(t, req.body)
		same := was.shares(now)
		keep := len(was.raw)
		switch {
		case req.turn == prev.turn && w.api.Name == modeltest.OpenAI.Name:
			// The rest is the vendor's, behind previous_response_id.
			keep = was.tools + 1
		case req.turn != prev.turn:
			keep = was.tools + 1
			if prev.said != "" {
				said, err := json.Marshal(prev.said)
				require.NoError(t, err)
				for j, raw := range was.raw[keep:] {
					if strings.Contains(raw, strings.Trim(string(said), `"`)) {
						keep = was.tools + 1 + j + 1
						break
					}
				}
			}
			for j, raw := range markedBlocks(t, prev.body) {
				if raw && req.startsOver == "" {
					assert.Less(t, j, same, "request %d put a cache breakpoint on something request %d does not start with, so it is written and never read:\n%s", i, i+1, was.raw[j])
				}
			}
		}
		if req.startsOver != "" {
			assert.Less(t, same, keep, "request %d reuses everything it could: drop startsOver (%s)", i+1, req.startsOver)
			continue
		}
		if same < keep {
			var now1 string
			if same < len(now.raw) {
				now1 = now.raw[same]
			}
			assert.Failf(t, "the prompt cache starts over", "request %d should begin with the first %d parts of request %d, but part %d changed.\nwas: %s\nnow: %s",
				i+1, keep, i, same+1, was.raw[same], now1)
		}
	}
}

// markedBlocks is which of the request's blocks carry a cache breakpoint.
func markedBlocks(t testing.TB, raw string) []bool {
	t.Helper()
	var out []bool
	var body map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(raw), &body))
	for _, field := range []string{"tools", "system", "messages"} {
		var items []json.RawMessage
		if json.Unmarshal(body[field], &items) != nil {
			continue
		}
		for _, it := range items {
			out = append(out, strings.Contains(string(it), `"cache_control"`))
		}
	}
	return out
}

// onlySomeRan is why a run narrowed with -run compares nothing: the files are one set.
const onlySomeRan = "only some of the cases ran, so the files were not compared (or updated); run the whole test for that"

// compareSnapshots compares files with the ones kept for this build in set, or, with
// -update-contexts, makes them so.
func compareSnapshots(t *testing.T, set string, files map[string]string) {
	dir := filepath.Join(cmp.Or(os.Getenv("SNAPSHOT_DIR"), snapshotDir), set)
	if snapshotDir != publicSnapshots {
		public := readSnapshots(t, filepath.Join(publicSnapshots, set))
		require.NotEmpty(t, public, "the public snapshots are missing")
		maps.DeleteFunc(files, func(name, text string) bool { return public[name] == text })
	}
	kept := readSnapshots(t, dir)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if *updateContexts {
			if kept[name] != files[name] {
				path := filepath.Join(dir, filepath.FromSlash(name))
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
				require.NoError(t, os.WriteFile(path, []byte(files[name]), 0o644))
			}
			continue
		}
		t.Run(strings.TrimSuffix(name, ".txt"), func(t *testing.T) {
			want, ok := kept[name]
			require.True(t, ok, "%s is not in %s yet. `make contexts` adds it.", name, dir)
			if want != files[name] {
				assert.Equal(t, want, files[name], "what the model is shown changed. If you meant it, `make contexts` accepts it.")
			}
		})
	}
	for _, name := range slices.Sorted(maps.Keys(kept)) {
		if _, ok := files[name]; ok {
			continue
		}
		if *updateContexts {
			require.NoError(t, os.Remove(filepath.Join(dir, filepath.FromSlash(name))))
			continue
		}
		t.Errorf("%s is no longer what a case gives. `make contexts` removes it.", name)
	}
}

// readSnapshots returns the text files under dir by their path in it.
func readSnapshots(t *testing.T, dir string) map[string]string {
	kept := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".txt" {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		kept[filepath.ToSlash(rel)] = strings.ReplaceAll(string(raw), "\r\n", "\n")
		return err
	})
	if !os.IsNotExist(err) {
		require.NoError(t, err)
	}
	return kept
}
