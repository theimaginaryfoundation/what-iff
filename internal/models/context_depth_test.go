package models

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParseContextDepthUpdate(t *testing.T) {
	str := func(s string) *string { return &s }
	v, set, ok := ParseContextDepthUpdate(nil)
	assert.True(t, ok)
	assert.False(t, set, "omitted leaves it alone")
	assert.Nil(t, v)

	v, set, ok = ParseContextDepthUpdate(str(""))
	assert.True(t, ok && set, "empty clears")
	assert.Nil(t, v)

	v, set, ok = ParseContextDepthUpdate(str("extended"))
	assert.True(t, ok && set)
	assert.Equal(t, ContextDepthExtended, *v)

	_, _, ok = ParseContextDepthUpdate(str("deep"))
	assert.False(t, ok)
}

func TestValidateAndNormalizeContextDepth(t *testing.T) {
	bad, empty := ContextDepth("deep"), ContextDepth("")
	assert.NoError(t, ValidateContextDepth(nil))
	assert.NoError(t, ValidateContextDepth(&empty))
	assert.Error(t, ValidateContextDepth(&bad))
	assert.Nil(t, NormalizedContextDepth(&empty))
	assert.Nil(t, NormalizedContextDepth(&bad))

	p := &Personality{Name: "n", SystemPrompt: "s", ContextDepth: &empty}
	assert.NoError(t, NormalizeAndValidatePersonality(p))
	assert.Nil(t, p.ContextDepth, "empty is not set")
	p.ContextDepth = &bad
	assert.Error(t, NormalizeAndValidatePersonality(p))
}

func TestContextDepthSent(t *testing.T) {
	assert.True(t, ContextDepthSent([]byte(`{"context_depth":null}`)))
	assert.False(t, ContextDepthSent([]byte(`{"name":"x"}`)))
	assert.False(t, ContextDepthSent([]byte(`not json`)))
}
