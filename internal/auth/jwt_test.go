package auth

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// Each token is accepted only for its own use, even when both secrets have the same value.
func TestTokensAreNotInterchangeable(t *testing.T) {
	t.Setenv("JWT_SECRET", "one-secret-for-both")
	t.Setenv("JWT_REFRESH_SECRET", "one-secret-for-both")
	userID := uuid.New()
	pair, tokenID, err := GenerateTokenPair(userID)
	require.NoError(t, err)

	access, err := ValidateAccessToken(pair.AccessToken)
	require.NoError(t, err)
	require.Equal(t, userID, access.UserID)
	refresh, err := ValidateRefreshToken(pair.RefreshToken)
	require.NoError(t, err)
	require.Equal(t, tokenID, refresh.TokenID)

	_, err = ValidateAccessToken(pair.RefreshToken)
	require.Error(t, err)
	_, err = ValidateRefreshToken(pair.AccessToken)
	require.Error(t, err)
}
