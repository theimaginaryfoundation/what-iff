package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCompareRequests(t *testing.T) {
	base := testFile("b", testCase(t, "same", "p"), testCase(t, "edited", "old"), testCase(t, "gone", "p"), testCase(t, "breaks", "p"),
		Case{Rig: "chat-name", Name: "fixed", Error: "no"})
	head := testFile("h", testCase(t, "same", "p"), testCase(t, "edited", "new"), testCase(t, "added", "p"),
		Case{Rig: "chat-name", Name: "breaks", Error: "boom"}, testCase(t, "fixed", "p"))
	diffs, removed := compareRequests(base, head)
	got := map[string]Status{}
	for _, d := range diffs {
		got[d.Head.Name] = d.Status
	}
	assert.Equal(t, map[string]Status{"same": StatusUnchanged, "edited": StatusChanged, "added": StatusNew, "breaks": StatusBroken, "fixed": StatusNew}, got)
	assert.Equal(t, []string{"chat-name/gone"}, removed)
	assert.Equal(t, []string{"chat-name"}, changedPrompts(diffs))
}

func TestDiffMarkdown(t *testing.T) {
	base := testFile("b", testCase(t, "a", "Name it.\nBe brief."))
	report := diffMarkdown(base, testFile("h", testCase(t, "a", "Name it.\nBe very brief.")))
	assert.Contains(t, report, "`chat-name`")
	assert.Contains(t, report, "-  Be brief.")
	assert.Contains(t, report, "+  Be very brief.")
	assert.Contains(t, report, "run-evals")

	same := diffMarkdown(base, base)
	assert.Contains(t, same, "No background prompt's request changed")
	assert.NotContains(t, same, "run-evals")

	missing := diffMarkdown(&RequestFile{Missing: "too old"}, base)
	assert.Contains(t, missing, "No baseline: too old")
	assert.NotContains(t, missing, "run-evals")

	other := *base
	other.DefaultModel = "m2"
	assert.Contains(t, diffMarkdown(base, &other), "-models m,m2")
}

func TestDiffLines(t *testing.T) {
	a := []string{"1", "2", "3", "4", "5", "6", "7", "8", "9"}
	b := []string{"1", "two", "3", "4", "5", "6", "7", "8", "9", "10"}
	assert.Equal(t, []string{" 1", "-2", "+two", " 3", "@@", " 9", "+10"}, diffLines(a, b, 1))
	assert.Empty(t, diffLines(a, a, 1))
	assert.Equal(t, []string{"+x"}, diffLines(nil, []string{"x"}, 1))
}

func TestFencedCannotBeClosedFromInside(t *testing.T) {
	assert.Equal(t, "````diff\n+```\n````\n", fenced("diff", "+```"))
}

func TestRequestFileRoundTrip(t *testing.T) {
	path := t.TempDir() + "/r.json"
	want := testFile("r", testCase(t, "a <b> & \"model\":\"m\" \u2028", "p", Check{ID: "c", Kind: "keep", Any: []string{"x"}}))
	require.NoError(t, writeJSON(path, want))
	got, err := readRequests(path)
	require.NoError(t, err)
	assert.Equal(t, string(want.Cases[0].Body), string(got.Cases[0].Body))
	assert.NotNil(t, got.Cases[0].Checks[0].patterns)

	want.Cases[0].Hash = "other"
	require.NoError(t, writeJSON(path, want))
	_, err = readRequests(path)
	assert.ErrorContains(t, err, "does not match its hash")
}

func TestWithModel(t *testing.T) {
	c := testCase(t, `they said "model":"m"`, "p")
	body, err := withModel(c.Body, "m", "m2")
	require.NoError(t, err)
	assert.Contains(t, string(body), `"model":"m2"`)
	assert.Contains(t, string(body), `\"model\":\"m\"`, "text inside the prompt stays")
	_, err = withModel(c.Body, "elsewhere", "m2")
	assert.Error(t, err)
}
