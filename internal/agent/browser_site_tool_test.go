package agent

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBrowserArgs_SiteToolInput(t *testing.T) {
	t.Parallel()
	parse := func(raw string) (map[string]any, error) {
		var args browserArgs
		require.NoError(t, json.Unmarshal([]byte(raw), &args))
		act, err := args.parse()
		return act.Input, err
	}
	want := map[string]any{"q": "bo"}
	for _, raw := range []string{`{"action":"site_tool","tool":"search","input":"{\"q\":\"bo\"}"}`, `{"action":"site_tool","tool":"search","input":{"q":"bo"}}`} {
		got, err := parse(raw)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
	for _, raw := range []string{`{"action":"site_tool","tool":"search"}`, `{"action":"site_tool","tool":"search","input":""}`, `{"action":"site_tool","tool":"search","input":null}`} {
		got, err := parse(raw)
		require.NoError(t, err)
		assert.Empty(t, got)
	}
	for _, raw := range []string{`{"action":"site_tool","input":"{}"}`, `{"action":"site_tool","tool":"search","input":"bo"}`, `{"action":"site_tool","tool":"search","input":"[1]"}`} {
		_, err := parse(raw)
		require.Error(t, err, raw)
	}
}
