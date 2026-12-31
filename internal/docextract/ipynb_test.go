package docextract

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Small JSON values take many times their size once decoded, so cells and outputs are read one by
// one.
func TestANotebookIsReadCellByCell(t *testing.T) {
	const n = 500_000
	empties := strings.TrimSuffix(strings.Repeat("{},", n), ",")
	got, err := readWithin(t, KindIPYNB, []byte(`{"cells":[`+empties+`]}`), 120<<20)
	require.NoError(t, err)
	require.True(t, got.Truncated)

	for name, tc := range map[string]struct{ outputs, want string }{
		"outputs":   {`[` + empties + `,{"text":"end"}]`, "\n\nOutput:\n```\nend\n```"},
		"lines":     {`[{"text":[` + strings.Repeat(`"",`, n) + `"end"]}]`, "\n\nOutput:\n```\nend\n```"},
		"traceback": {`[{"output_type":"error","traceback":[` + strings.Repeat(`"",`, n) + `"end"]}]`, "\n\nOutput:\n```\nend\n```"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := readWithin(t, KindIPYNB, []byte(`{"cells":[{"cell_type":"code","outputs":`+tc.outputs+`}]}`), 200<<20)
			require.NoError(t, err)
			require.Equal(t, Text{Text: "## Cell 1 (code)" + tc.want}, got)
		})
	}

	var kinds strings.Builder
	for i := range n {
		fmt.Fprintf(&kinds, `"%x":0,`, i)
	}
	got, err = readWithin(t, KindIPYNB, []byte(`{"cells":[{"outputs":[{"data":{`+kinds.String()+`"text/plain":"end"}}]}]}`), 200<<20)
	require.NoError(t, err)
	require.Equal(t, "## Cell 1\n\nOutput:\n```\nend\n```", got.Text)
}

func TestANotebookWithADamagedCellIsRefused(t *testing.T) {
	for _, cells := range []string{`null`, `{}`, `7`, `[7]`, `[{},{"source":7}]`, `[{"outputs":7}]`, `[{"outputs":[7]}]`, `[{"outputs":[{"text":[7]}]}]`} {
		_, err := extract(context.Background(), KindIPYNB, []byte(`{"cells":`+cells+`}`), defaultLimits)
		require.ErrorIs(t, err, ErrMalformed, cells)
	}
	got, err := extract(context.Background(), KindIPYNB, []byte(`{"cells":[null,{"outputs":null},{"outputs":[null]}]}`), defaultLimits)
	require.NoError(t, err)
	require.Equal(t, "## Cell 1\n\n## Cell 2\n\n## Cell 3", got.Text)
}
