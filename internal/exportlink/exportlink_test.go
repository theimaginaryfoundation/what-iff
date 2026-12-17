package exportlink

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewNeedsSecretAndURL(t *testing.T) {
	assert.Nil(t, New("", "https://app.test/api"))
	assert.Nil(t, New("secret", "  "))
	assert.NotNil(t, New("secret", "https://app.test/api/"))
}

func TestLinkRoundTrips(t *testing.T) {
	s := New("secret", "https://app.test/api/")
	key := "exports/0b3c1e2a-0000-0000-0000-000000000000/files-export-20261203-120000-part-01.zip"

	link, err := s.Link(key, time.Now().Add(time.Hour))
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(link, "https://app.test/api/export-download/"), link)

	got, err := s.Verify(strings.TrimPrefix(link, "https://app.test/api"+RoutePrefix))
	require.NoError(t, err)
	assert.Equal(t, key, got)
}

func TestVerifyRejectsTamperingAndOtherServers(t *testing.T) {
	s := New("secret", "https://app.test/api")
	tok, err := s.Token("exports/u/a.zip", time.Now().Add(time.Hour))
	require.NoError(t, err)

	// Another key's payload under this signature.
	other, err := s.Token("exports/someone-else/b.zip", time.Now().Add(time.Hour))
	require.NoError(t, err)
	body, _, _ := strings.Cut(other, ".")
	_, sig, _ := strings.Cut(tok, ".")
	_, err = s.Verify(body + "." + sig)
	assert.ErrorIs(t, err, ErrInvalid)

	// A token from a server with a different secret.
	_, err = New("other-secret", "https://app.test/api").Verify(tok)
	assert.ErrorIs(t, err, ErrInvalid)

	for _, bad := range []string{"", ".", "abc", "abc.", ".abc", "!!!.###", tok + "x"} {
		_, err := s.Verify(bad)
		assert.ErrorIs(t, err, ErrInvalid, "%q", bad)
	}
}

func TestVerifyExpiry(t *testing.T) {
	s := New("secret", "https://app.test/api")
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	tok, err := s.Token("exports/u/a.zip", now.Add(24*time.Hour))
	require.NoError(t, err)

	_, err = s.Verify(tok)
	require.NoError(t, err)

	s.now = func() time.Time { return now.Add(24 * time.Hour) }
	_, err = s.Verify(tok)
	assert.ErrorIs(t, err, ErrExpired)
}
