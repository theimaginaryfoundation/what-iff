package main

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/openai/openai-go/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
)

func TestShippedFixturesLoad(t *testing.T) {
	fixtures, err := loadFixtures("fixtures")
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(fixtures), 5)
	for _, f := range fixtures {
		assert.NotEmpty(t, f.Checks, f.Name)
	}
}

func TestShippedVariantsLoad(t *testing.T) {
	v, err := parseVariant("vix=prompts/vix-v1.txt")
	require.NoError(t, err)
	assert.Contains(t, v.Instructions, "roll it forward")
	cur, err := parseVariant("current=builtin")
	require.NoError(t, err)
	assert.Equal(t, agent.CheckpointSummaryInstructions(), cur.Instructions)
	// results.json leaves the prompt text out but names it by hash.
	assert.Len(t, v.InstructionsSHA256, 64)
	assert.NotEqual(t, v.InstructionsSHA256, cur.InstructionsSHA256)
}

// recorder captures each request and answers with a canned summary per checkpoint.
type recorder struct {
	reqs    []provider.UtilityRequest
	answers []string
}

func (r *recorder) Name() string { return "recorder" }
func (r *recorder) Summarize(_ context.Context, req provider.UtilityRequest) (reply, error) {
	r.reqs = append(r.reqs, req)
	return reply{Text: r.answers[len(r.reqs)-1], OutputTokens: 10}, nil
}

func TestRunChainRollsForwardAndChecks(t *testing.T) {
	f := &Fixture{
		Name:              "t",
		PersonalityPrompt: "You are Test.",
		Eras: []Era{
			{Turns: []Turn{{"user", "u1"}, {"tool", "tool out"}, {"assistant", "a1"}}},
			{Turns: []Turn{{"user", "u2"}, {"assistant", "a2"}}},
		},
		Checks: []Check{
			{ID: "keep-goal", Dimension: "retention", Kind: "keep", Any: []string{"goal"}, At: []int{1, 2}},
			{ID: "drop-old", Dimension: "eviction", Kind: "drop", Any: []string{"old detail"}},
		},
	}
	require.NoError(t, f.validate())
	rec := &recorder{answers: []string{"the GOAL and old detail", "the goal only"}}
	res := runChain(context.Background(), rec, f, Variant{Name: "v", Instructions: "INSTR"}, 1)

	require.Len(t, res.Checkpoints, 2)
	require.Len(t, rec.reqs, 2)
	// The second checkpoint updates the first one's summary.
	assert.NotContains(t, rec.reqs[0].Input, "EXISTING SUMMARY")
	assert.Contains(t, rec.reqs[1].Input, "the GOAL and old detail")
	assert.Equal(t, "INSTR", rec.reqs[1].Instructions)
	// The triggering reply is appended last; the tool result rides as a carried-forward result.
	segs := rec.reqs[0].Context.Segments
	assert.Equal(t, "a1", segs[len(segs)-1].Content)
	var sawTool bool
	for _, s := range segs {
		sawTool = sawTool || (s.Kind == provider.SegmentKindToolResult && s.Content == "tool out")
	}
	assert.True(t, sawTool)
	// Checkpoint 2 carries over checkpoint 1's last turn pair.
	var carried bool
	for _, s := range rec.reqs[1].Context.Segments {
		carried = carried || s.Content == "u1"
	}
	assert.True(t, carried)

	// keep-goal passes at both; drop-old applies only to the last checkpoint, where it passes.
	assert.Equal(t, []CheckResult{{ID: "keep-goal", Dimension: "retention", Kind: "keep", Pass: true, Match: "GOAL"}}, res.Checkpoints[0].Checks)
	assert.Len(t, res.Checkpoints[1].Checks, 2)
	for _, c := range res.Checkpoints[1].Checks {
		assert.True(t, c.Pass, c.ID)
	}

	var buf bytes.Buffer
	writeReport(&buf, reportMeta{Model: "recorder", Runs: 1, Variants: []Variant{{Name: "v"}}, Fixtures: []*Fixture{f}, ShowAllCP: true}, []ChainResult{res})
	assert.Contains(t, buf.String(), "| v | 3/3 (100%) |")
}

func TestCutErasFollowsCheckpointCadence(t *testing.T) {
	var turns []Turn
	for i := 0; i < 30; i++ {
		turns = append(turns, Turn{"user", "u"}, Turn{"assistant", "a"})
	}
	eras := cutEras(turns, 5, 20)
	require.Len(t, eras, 2) // after 5 and 25 assistant messages; the last 5 are not yet summarised
	assert.Len(t, eras[0].Turns, 10)
	assert.Len(t, eras[1].Turns, 40)
}

func TestLoadHistory(t *testing.T) {
	var b strings.Builder
	b.WriteString(`[{"uuid":"c1","name":"Long chat","chat_messages":[`)
	for i := 0; i < 26; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`{"sender":"human","text":"q"},{"sender":"assistant","text":"a"}`)
	}
	b.WriteString(`]},{"uuid":"c2","name":"Short","chat_messages":[{"sender":"human","text":"hi"},{"sender":"assistant","text":"yo"}]}]`)
	path := filepath.Join(t.TempDir(), "conversations.json")
	require.NoError(t, os.WriteFile(path, []byte(b.String()), 0o644))

	fixtures, err := loadHistory(path, historyOptions{MinAssistant: 10, FirstEvery: 5, Every: 20, Order: "longest"})
	require.NoError(t, err)
	require.Len(t, fixtures, 1)
	assert.Equal(t, "Long chat", fixtures[0].Name)
	assert.Len(t, fixtures[0].Eras, 2)
}

func TestLoadHistoryFromZip(t *testing.T) {
	var b strings.Builder
	b.WriteString(`[{"uuid":"z1","name":"Zipped","chat_messages":[`)
	for i := 0; i < 6; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`{"sender":"human","text":"q"},{"sender":"assistant","text":"a"}`)
	}
	b.WriteString(`]}]`)
	path := filepath.Join(t.TempDir(), "account-export.zip")
	f, err := os.Create(path)
	require.NoError(t, err)
	zw := zip.NewWriter(f)
	w, err := zw.Create("export/conversations.json")
	require.NoError(t, err)
	_, err = w.Write([]byte(b.String()))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	require.NoError(t, f.Close())

	fixtures, err := loadHistory(path, historyOptions{MinAssistant: 5, FirstEvery: 5, Every: 20, Order: "first"})
	require.NoError(t, err)
	require.Len(t, fixtures, 1)
	assert.Equal(t, "Zipped", fixtures[0].Name)
	assert.Len(t, fixtures[0].Eras, 1)
}

func TestLoadEnvFileDoesNotOverride(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	require.NoError(t, os.WriteFile(path, []byte("# comment\nSUMEVAL_TEST_A=\"one\"\nexport SUMEVAL_TEST_B=two\n"), 0o600))
	t.Setenv("SUMEVAL_TEST_B", "kept")
	require.NoError(t, loadEnvFile(path))
	t.Cleanup(func() { os.Unsetenv("SUMEVAL_TEST_A") })
	assert.Equal(t, "one", os.Getenv("SUMEVAL_TEST_A"))
	assert.Equal(t, "kept", os.Getenv("SUMEVAL_TEST_B"))
}

func TestParsePrices(t *testing.T) {
	p, err := parsePrices([]string{"gpt-6-luna=0.1/0.8"})
	require.NoError(t, err)
	assert.Equal(t, [2]float64{0.1, 0.8}, p["gpt-6-luna"])
	_, err = parsePrices([]string{"bad"})
	assert.Error(t, err)
}

func TestLoadHistorySkipLongest(t *testing.T) {
	chat := func(id string, n int) string {
		var b strings.Builder
		fmt.Fprintf(&b, `{"uuid":%q,"name":%q,"chat_messages":[`, id, id)
		for i := 0; i < n; i++ {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString(`{"sender":"human","text":"q"},{"sender":"assistant","text":"a"}`)
		}
		b.WriteString("]}")
		return b.String()
	}
	path := filepath.Join(t.TempDir(), "conversations.json")
	require.NoError(t, os.WriteFile(path, []byte("["+chat("long", 30)+","+chat("mid", 20)+","+chat("short", 10)+"]"), 0o644))

	fixtures, err := loadHistory(path, historyOptions{MinAssistant: 5, FirstEvery: 5, Every: 20, Order: "longest", SkipLongest: 1})
	require.NoError(t, err)
	require.Len(t, fixtures, 2)
	assert.Equal(t, "mid", fixtures[0].Name)
	assert.Equal(t, "short", fixtures[1].Name)
}

func TestRetryable(t *testing.T) {
	wrap := func(err error) error { return fmt.Errorf("call: %w", err) }
	assert.False(t, retryable(wrap(&openai.Error{StatusCode: 401})), "bad key")
	assert.False(t, retryable(wrap(&openai.Error{StatusCode: 400})), "bad request")
	assert.False(t, retryable(wrap(&anthropic.Error{StatusCode: 404})), "unknown model")
	assert.True(t, retryable(wrap(&openai.Error{StatusCode: 429})), "rate limit")
	assert.True(t, retryable(wrap(&anthropic.Error{StatusCode: 529})), "overloaded")
	assert.True(t, retryable(wrap(&openai.Error{StatusCode: 408})), "timeout")
	assert.True(t, retryable(context.DeadlineExceeded), "network/timeout")
}

func TestLoadHistoryRejectsBadOptions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conversations.json")
	require.NoError(t, os.WriteFile(path, []byte("[]"), 0o644))
	_, err := loadHistory(path, historyOptions{FirstEvery: 5, Every: 20, Order: "longets"})
	assert.ErrorContains(t, err, "history order")
	_, err = loadHistory(path, historyOptions{FirstEvery: 5, Every: 0, Order: "longest"})
	assert.ErrorContains(t, err, "cadence")
}
