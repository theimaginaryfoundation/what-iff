package models

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFindEntityMentions(t *testing.T) {
	keys := []string{"alex", "alex rivera", "Project  Orchard", "al", "sam", "café luna"}
	tests := []struct {
		name string
		text string
		want []string
	}{
		{"empty", "", nil},
		{"whole word and case", "Did ALEX call?", []string{"alex"}},
		{"possessive", "That's Alex's bike", []string{"alex"}},
		{"not inside a longer word", "Alexandra and Samantha came", []string{}},
		{"longest wins", "Alex Rivera said hi", []string{"alex rivera"}},
		{"both when apart", "Alex Rivera met alex", []string{"alex rivera", "alex"}},
		{"order of appearance", "Sam then project orchard", []string{"sam", "project orchard"}},
		{"extra spaces", "how is   project\norchard going", []string{"project orchard"}},
		{"short keys skipped", "al is here", []string{}},
		{"unicode", "Meet me at Café Luna.", []string{"café luna"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FindEntityMentions(tt.text, keys)
			if tt.want == nil {
				assert.Nil(t, got)
				return
			}
			assert.Equal(t, tt.want, got)
		})
	}
}
