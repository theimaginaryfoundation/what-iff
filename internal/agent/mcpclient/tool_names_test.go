package mcpclient

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestToolFullNames_DoNotDependOnTheOrder(t *testing.T) {
	long := strings.Repeat("x", 80)
	tools := []mcpToolDefinition{{Name: "issue.get"}, {Name: "issue_get"}, {Name: "list"}, {Name: long + "1"}, {Name: long + "2"}}
	names := toolFullNames("abcd1234", tools)
	reversed := []mcpToolDefinition{tools[4], tools[3], tools[2], tools[1], tools[0]}
	assert.Equal(t, names, toolFullNames("abcd1234", reversed))
	assert.Equal(t, "mcp__abcd1234__list", names["list"], "an ordinary name stays as it is")
	unique := map[string]bool{}
	for _, full := range names {
		unique[full] = true
		assert.LessOrEqual(t, len(full), maxFullToolName)
	}
	assert.Len(t, unique, len(tools))
}

func TestNamedOnce(t *testing.T) {
	got := namedOnce([]mcpToolDefinition{{Name: "a", Description: "first"}, {Name: " "}, {Name: " a "}, {Name: "b"}})
	assert.Equal(t, []mcpToolDefinition{{Name: "a", Description: "first"}, {Name: "b"}}, got)
}
