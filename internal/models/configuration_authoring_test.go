package models

import (
	"reflect"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// Exact field names and types are intentional. Any new field, embedding or type
// change must be reviewed before expanding the agent's persistent write surface.
func TestAgentConfigurationPatchFieldAllowlist(t *testing.T) {
	// A typed nil pointer supplies its type without allocating a value.
	// The same idiom below describes the pointer-to-UUID-slice patch field.
	stringPointer := reflect.TypeOf((*string)(nil))
	for _, tc := range []struct {
		name string
		typ  reflect.Type
		want map[string]reflect.Type
	}{
		{
			name: "mode",
			typ:  reflect.TypeOf(AgentModePatch{}),
			want: map[string]reflect.Type{
				"Name":                     stringPointer,
				"ExpectedName":             stringPointer,
				"Description":              stringPointer,
				"ExpectedDescription":      stringPointer,
				"PromptSnippet":            stringPointer,
				"ExpectedPromptSnippet":    stringPointer,
				"RecommendedModel":         stringPointer,
				"ExpectedRecommendedModel": stringPointer,
				"RitualIDs":                reflect.TypeOf((*[]uuid.UUID)(nil)),
				"ExpectedRitualIDs":        reflect.TypeOf((*[]uuid.UUID)(nil)),
			},
		},
		{
			name: "skill",
			typ:  reflect.TypeOf(AgentSkillPatch{}),
			want: map[string]reflect.Type{
				"Name":                stringPointer,
				"ExpectedName":        stringPointer,
				"Description":         stringPointer,
				"ExpectedDescription": stringPointer,
				"Content":             stringPointer,
				"ExpectedContent":     stringPointer,
				"License":             stringPointer,
				"Compatibility":       stringPointer,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := make(map[string]reflect.Type, tc.typ.NumField())
			for i := 0; i < tc.typ.NumField(); i++ {
				field := tc.typ.Field(i)
				require.False(t, field.Anonymous, "embedded fields are not allowed")
				require.True(t, field.IsExported())
				got[field.Name] = field.Type
			}
			require.Equal(t, tc.want, got)
		})
	}
}
