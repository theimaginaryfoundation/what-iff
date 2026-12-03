package models

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestCompletionRequestValidate(t *testing.T) {
	t.Parallel()
	ok := CompletionRequest{UserID: uuid.New(), ModelID: uuid.New(), Messages: []CompletionMessage{
		{Role: CompletionRoleSystem, Text: "s"}, {Role: CompletionRoleUser, Text: "u"},
	}}
	require.NoError(t, ok.Validate())

	for name, mutate := range map[string]func(*CompletionRequest){
		"no user":        func(r *CompletionRequest) { r.UserID = uuid.Nil },
		"no model":       func(r *CompletionRequest) { r.ModelID = uuid.Nil },
		"negative cap":   func(r *CompletionRequest) { r.MaxOutputTokens = -1 },
		"too many stops": func(r *CompletionRequest) { r.Stop = strings.Split("a,b,c,d,e", ",") },
		"empty stop":     func(r *CompletionRequest) { r.Stop = []string{""} },
		"bad role":       func(r *CompletionRequest) { r.Messages = append(r.Messages, CompletionMessage{Role: "tool"}) },
		"ends on assistant": func(r *CompletionRequest) {
			r.Messages = append(r.Messages, CompletionMessage{Role: CompletionRoleAssistant, Text: "a"})
		},
		"only system": func(r *CompletionRequest) { r.Messages = r.Messages[:1] },
	} {
		r := ok
		r.Messages = append([]CompletionMessage(nil), ok.Messages...)
		mutate(&r)
		require.ErrorIs(t, r.Validate(), ErrInvalidCompletionRequest, name)
	}
}
