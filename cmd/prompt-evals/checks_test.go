package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/evalkit"
)

func TestCheckKinds(t *testing.T) {
	r := reading{Text: "- Lives in Lisk (scope=User)\n- The deadline isn’t fixed (scope=Chat)", Items: 2,
		Groups: []mergeGroup{{Relation: "merge", Members: []string{"a", "b"}}, {Relation: "link", Members: []string{"c", "d"}}}}
	ids := map[string]bool{"a": true, "b": true, "c": true, "d": true}
	for name, c := range map[string]struct {
		check Check
		pass  bool
	}{
		"keep":                     {Check{Kind: "keep", Any: []string{"nowhere", "lisk"}}, true},
		"keep, missing":            {Check{Kind: "keep", Any: []string{"nowhere"}}, false},
		"drop, found":              {Check{Kind: "drop", Any: []string{"lisk"}}, false},
		"keyboard apostrophe":      {Check{Kind: "keep", Any: []string{"isn't"}}, true},
		"end of a line":            {Check{Kind: "keep", Any: []string{`scope=User\)$`}}, true},
		"in the wrong line":        {Check{Kind: "keep", Lines: "scope=Chat", Any: []string{"lisk"}}, false},
		"max items":                {Check{Kind: "max_items", N: 1}, false},
		"min items":                {Check{Kind: "min_items", N: 2}, true},
		"max words":                {Check{Kind: "max_words", N: 5}, false},
		"merged":                   {Check{Kind: "merged", IDs: []string{"b", "a"}}, true},
		"linked is not merged":     {Check{Kind: "merged", IDs: []string{"c", "d"}}, false},
		"linked":                   {Check{Kind: "linked", IDs: []string{"c", "d"}}, true},
		"linked is apart":          {Check{Kind: "apart", IDs: []string{"c", "d"}}, true},
		"folded together":          {Check{Kind: "apart", IDs: []string{"a", "b", "c"}}, false},
		"apart in separate groups": {Check{Kind: "apart", IDs: []string{"a", "c"}}, true},
	} {
		c.check.ID = name
		require.NoError(t, c.check.validate(ids), name)
		assert.Equal(t, c.pass, c.check.eval(r).Pass, name)
	}
	for _, bad := range []Check{{}, {ID: "x", Kind: "maybe"}, {ID: "x", Kind: "keep"}, {ID: "x", Kind: "keep", Any: []string{"("}},
		{ID: "x", Kind: "merged", IDs: []string{"a", "z"}}, {ID: "x", Kind: "max_words"}} {
		assert.Error(t, bad.validate(ids))
	}
}

// renderedCase is a real case of a rig, by fixture name.
func renderedCase(t *testing.T, key string) (*rig, *Case) {
	t.Helper()
	fixtures, err := loadFixtures("fixtures", rigs, false)
	require.NoError(t, err)
	file := renderRequests(rigs, fixtures, evalkit.APIResponses, "m", "")
	for i := range file.Cases {
		if file.Cases[i].key() == key {
			require.Empty(t, file.Cases[i].Error)
			return rigNamed(file.Cases[i].Rig), &file.Cases[i]
		}
	}
	t.Fatalf("no case %s", key)
	return nil, nil
}

func passed(checks []CheckResult) map[string]bool {
	out := map[string]bool{}
	for _, c := range checks {
		out[c.ID] = c.Pass
	}
	return out
}

// An output nothing could use fails everything, the checks an empty answer would pass included.
func TestScoreOutput_Unusable(t *testing.T) {
	r, c := renderedCase(t, "memory-extraction/nothing-worth-saving")
	for name, text := range map[string]string{
		"empty": "", "not JSON": `{"memories": [`, "wrong shape": `{"memories": [{"content": "x"}]}`,
		"wrong value": `{"memories": [{"content": "x", "scope": "Galaxy", "confidence": "high", "about": []}]}`,
	} {
		_, checks, score := scoreOutput(r, c, Output{Text: text})
		assert.Zero(t, score, name)
		assert.False(t, passed(checks)["no memories"], name)
	}
	rd, checks, score := scoreOutput(r, c, Output{Text: `{"memories": []}`})
	assert.Equal(t, 1.0, score)
	assert.Equal(t, "(no memories)", rd.Text)
	assert.True(t, passed(checks)["no memories"])

	_, checks, score = scoreOutput(r, c, Output{Text: `{"memories": []}`, Truncated: true})
	assert.False(t, passed(checks)[checkComplete])
	assert.Less(t, score, 1.0)
}

func TestReadGroups(t *testing.T) {
	r, c := renderedCase(t, "memory-merge/plain-duplicates")
	good := `{"groups": [
		{"member_indices": [0, 1], "relation": "merge", "canonical_content": "The user has a cat named Tuffet.", "scope": "User", "confidence": "high"},
		{"member_indices": [2], "relation": "merge", "canonical_content": "", "scope": "User", "confidence": "high"}]}`
	rd, checks, score := scoreOutput(r, c, Output{Text: good})
	assert.Equal(t, 1.0, score, "%v", checks)
	assert.Contains(t, rd.Text, "merge cat-a + cat-b: The user has a cat named Tuffet.")
	assert.Contains(t, rd.Text, "alone: piano")

	rd, _, score = scoreOutput(r, c, Output{Text: strings.Replace(good, "[2]", "[2, 1]", 1)})
	assert.Equal(t, 1.0, score, "the second group is dropped, as it is live")
	assert.Contains(t, rd.Text, "dropped, as a member is in an earlier group: piano + cat-b")
	assert.Contains(t, rd.Text, "alone: piano (left out of every group)")

	_, _, score = scoreOutput(r, c, Output{Text: strings.Replace(good, "[2]", "[3]", 1)})
	assert.Zero(t, score, "a memory that is not there")
}

func TestReadLoop(t *testing.T) {
	r, c := renderedCase(t, "memory-extraction-loop/stale-loaded-memory")
	home := Memory{ID: "home"}.uuid().String()
	args, err := json.Marshal(map[string]string{"memory_id": "memory:" + home, "content": "The user lives in Lisk, on the fourth floor."})
	require.NoError(t, err)
	rd, checks, score := scoreOutput(r, c, Output{Text: "Corrected the address.", Calls: []evalkit.ToolCall{{Name: "update_memory", Arguments: string(args)}}})
	assert.Equal(t, 1.0, score, "%v", checks)
	assert.Contains(t, rd.Text, "update_memory: The user lives in Lisk, on the fourth floor. (memory_id=memory:home)")
	assert.Contains(t, c.Source, "home (User, 250 days old)")
	assert.Equal(t, 10, agent.ExtractionLoopEvalMaxRounds)
}

// Every rig renders every fixture, on each API it runs on, and the same way each time.
func TestFixturesRender(t *testing.T) {
	fixtures, err := loadFixtures("fixtures", rigs, false)
	require.NoError(t, err)
	deep := map[string]bool{"memory-extraction": true, "memory-query": true, "scratchpad-update": true, "memory-merge": true}
	for _, r := range rigs {
		want := 5
		if deep[r.Name] {
			want = 10
		}
		assert.GreaterOrEqual(t, len(fixtures[r.Name]), want, r.Name)
		assert.NotEmpty(t, r.Rubric, r.Name)
		for _, f := range fixtures[r.Name] {
			assert.NotEmpty(t, f.Description, "%s/%s", r.Name, f.Name)
			assert.NotEmpty(t, f.Checks, "%s/%s", r.Name, f.Name)
		}
	}
	for _, api := range []evalkit.API{evalkit.APIResponses, evalkit.APIChat, evalkit.APIAnthropic} {
		first := renderRequests(rigs, fixtures, api, "m", "")
		again := renderRequests(rigs, fixtures, api, "m", "")
		for i, c := range first.Cases {
			if api != evalkit.APIResponses && c.Rig == loopRig {
				assert.Contains(t, c.Error, "Responses API only")
				continue
			}
			assert.Empty(t, c.Error, "%s %s", api, c.key())
			assert.Equal(t, c.Hash, again.Cases[i].Hash)
			assert.NotEmpty(t, c.Source, c.key())
		}
	}
}

func TestLoadFixtures_Strictness(t *testing.T) {
	dir := t.TempDir()
	write := func(text string) { require.NoError(t, writeFile(dir+"/chat-name.json", []byte(text))) }
	write(`[{"name": "a", "message": "hi", "from_the_future": 1, "checks": [{"id": "x", "kind": "also new"}]}]`)
	_, err := loadFixtures(dir, rigs, false)
	assert.ErrorContains(t, err, "from_the_future")
	got, err := loadFixtures(dir, rigs, true)
	require.NoError(t, err)
	assert.Equal(t, "hi", got["chat-name"][0].Message)
	write(`[{"name": "a", "message": "hi", "checks": []}, {"name": "a", "message": "ho", "checks": []}]`)
	_, err = loadFixtures(dir, rigs, false)
	assert.ErrorContains(t, err, "two fixtures named a")
	_, err = loadFixtures(t.TempDir(), rigs, false)
	assert.ErrorContains(t, err, "no fixtures")
}
