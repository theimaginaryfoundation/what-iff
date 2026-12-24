package user

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidEmail(t *testing.T) {
	for _, s := range []string{"ada@example.com", "ada+notes@example.com", "ADA@Example.com"} {
		require.True(t, validEmail(s), s)
	}
	for _, s := range []string{
		"", " ", "ada", "ada@", "@example.com", " ada@example.com", "Ada <ada@example.com>", "<ada@example.com>",
		"ada@example.com, bob@example.com", "ada@example.com\r\nBcc: bob@example.com",
		"ada@" + strings.Repeat("x", maxEmailLength) + ".com",
	} {
		require.False(t, validEmail(s), s)
	}
}
