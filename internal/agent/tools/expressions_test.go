package tools

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestExpressionKeyFromName(t *testing.T) {
	cases := map[string]string{
		"happy":                 "happy",
		"  In Love! ":           "in-love",
		"very   smug":           "very-smug",
		"--weird--":             "weird",
		"_x":                    "x",
		"!!!":                   "",
		"":                      "",
		"Déjà vu":               "dj-vu",
		strings.Repeat("a", 80): strings.Repeat("a", 64),
	}
	for in, want := range cases {
		require.Equal(t, want, ExpressionKeyFromName(in), in)
	}
}

func TestParseGenerateExpressionsArgs(t *testing.T) {
	args, err := ParseGenerateExpressionsArgs([]byte(`{"expressions":["Happy","in love"]}`))
	require.NoError(t, err)
	require.Equal(t, []string{"happy", "in-love"}, args.Keys)
	require.Nil(t, args.ReferenceImageID)

	ref := uuid.New()
	args, err = ParseGenerateExpressionsArgs([]byte(`{"expressions":["happy"],"reference_image_id":"` + ref.String() + `"}`))
	require.NoError(t, err)
	require.Equal(t, ref, *args.ReferenceImageID)

	for name, raw := range map[string]string{
		"empty":     `{"expressions":[]}`,
		"missing":   `{}`,
		"too many":  `{"expressions":["a","b","c","d","e","f","g","h","i","j"]}`,
		"duplicate": `{"expressions":["Happy","happy"]}`,
		"unusable":  `{"expressions":["!!!"]}`,
		"bad ref":   `{"expressions":["happy"],"reference_image_id":"cover"}`,
		"not json":  `nope`,
	} {
		_, err := ParseGenerateExpressionsArgs([]byte(raw))
		require.Error(t, err, name)
	}
}

func TestParseKeepExpressionsArgs(t *testing.T) {
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	args, err := ParseKeepExpressionsArgs([]byte(`{"keep":[{"candidate_id":"` + a.String() + `"},{"candidate_id":"` + b.String() + `","expression":"Very Smug"}],"discard":["` + c.String() + `"]}`))
	require.NoError(t, err)
	require.Equal(t, []KeepExpressionItem{{CandidateID: a}, {CandidateID: b, Key: "very-smug"}}, args.Keep)
	require.Equal(t, []uuid.UUID{c}, args.Discard)

	args, err = ParseKeepExpressionsArgs([]byte(`{"discard":["` + c.String() + `"]}`))
	require.NoError(t, err)
	require.Empty(t, args.Keep)

	for name, raw := range map[string]string{
		"nothing":            `{}`,
		"bad id":             `{"keep":[{"candidate_id":"x"}]}`,
		"kept twice":         `{"keep":[{"candidate_id":"` + a.String() + `"},{"candidate_id":"` + a.String() + `"}]}`,
		"kept and discarded": `{"keep":[{"candidate_id":"` + a.String() + `"}],"discard":["` + a.String() + `"]}`,
		"same name twice":    `{"keep":[{"candidate_id":"` + a.String() + `","expression":"x"},{"candidate_id":"` + b.String() + `","expression":"X"}]}`,
		"bad name":           `{"keep":[{"candidate_id":"` + a.String() + `","expression":"!!"}]}`,
	} {
		_, err := ParseKeepExpressionsArgs([]byte(raw))
		require.Error(t, err, name)
	}
}
