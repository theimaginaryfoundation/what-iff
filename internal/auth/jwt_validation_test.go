package auth

import (
	"crypto/rand"
	"crypto/rsa"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	accessSecret  = "test-access-secret-0123456789abcdef"
	refreshSecret = "test-refresh-secret-0123456789abcdef"
)

func setSecrets(t *testing.T) {
	t.Helper()
	t.Setenv("JWT_SECRET", accessSecret)
	t.Setenv("JWT_REFRESH_SECRET", refreshSecret)
}

func TestTokenPairRoundTrip(t *testing.T) {
	setSecrets(t)
	userID := uuid.New()
	pair, tokenID, err := GenerateTokenPair(userID)
	require.NoError(t, err)

	access, err := ValidateAccessToken(pair.AccessToken)
	require.NoError(t, err)
	assert.Equal(t, userID, access.UserID)
	assert.WithinDuration(t, time.Now().Add(AccessTokenExpiration), access.ExpiresAt.Time, time.Minute)

	refresh, err := ValidateRefreshToken(pair.RefreshToken)
	require.NoError(t, err)
	assert.Equal(t, userID, refresh.UserID)
	assert.Equal(t, tokenID, refresh.TokenID)
	assert.WithinDuration(t, time.Now().Add(RefreshTokenExpiration), refresh.ExpiresAt.Time, time.Minute)

	renewed, err := RefreshAccessToken(pair.RefreshToken)
	require.NoError(t, err)
	access, err = ValidateAccessToken(renewed)
	require.NoError(t, err)
	assert.Equal(t, userID, access.UserID)
}

// Each token is signed with the secret its validator uses unless the case says otherwise, so only
// the named fault can be why it is refused.
func TestTokenValidationRefuses(t *testing.T) {
	setSecrets(t)
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	sign := func(method jwt.SigningMethod, key any, c jwt.Claims) string {
		token, err := jwt.NewWithClaims(method, c).SignedString(key)
		require.NoError(t, err)
		return token
	}
	pair, _, err := GenerateTokenPair(uuid.New())
	require.NoError(t, err)

	validators := []struct {
		name, secret, otherKind string
		validate                func(string) error
	}{
		{"access", accessSecret, pair.RefreshToken, func(s string) error { _, err := ValidateAccessToken(s); return err }},
		{"refresh", refreshSecret, pair.AccessToken, func(s string) error { _, err := ValidateRefreshToken(s); return err }},
	}
	for _, v := range validators {
		t.Run(v.name, func(t *testing.T) {
			secret := []byte(v.secret)
			// A refresh token names its token id, and an access token has none.
			claims := func(expires time.Time) jwt.MapClaims {
				c := jwt.MapClaims{"user_id": uuid.NewString(), "exp": expires.Unix(), "iat": time.Now().Unix()}
				if v.name == "refresh" {
					c["token_id"] = uuid.NewString()
				}
				return c
			}
			valid := claims(time.Now().Add(time.Hour))
			require.NoError(t, v.validate(sign(jwt.SigningMethodHS256, secret, valid)), "a well-formed token must pass, or the cases below prove nothing")

			good := sign(jwt.SigningMethodHS256, secret, valid)
			tampered := []byte(good)
			tampered[len(tampered)/2] ^= 1

			for _, c := range []struct {
				name, token string
				want        error
			}{
				{"empty", "", jwt.ErrTokenMalformed},
				{"not a token", "abc", jwt.ErrTokenMalformed},
				{"expired", sign(jwt.SigningMethodHS256, secret, claims(time.Now().Add(-time.Minute))), jwt.ErrTokenExpired},
				{"signed with another key", sign(jwt.SigningMethodHS256, []byte("another-secret-0123456789abcdef0123"), valid), jwt.ErrTokenSignatureInvalid},
				{"signed for the other kind of token", v.otherKind, jwt.ErrTokenSignatureInvalid},
				{"unsigned", sign(jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, valid), jwt.ErrTokenSignatureInvalid},
				{"HS384", sign(jwt.SigningMethodHS384, secret, valid), jwt.ErrTokenSignatureInvalid},
				{"RS256", sign(jwt.SigningMethodRS256, rsaKey, valid), jwt.ErrTokenSignatureInvalid},
				{"changed after signing", string(tampered), nil},
			} {
				t.Run(c.name, func(t *testing.T) {
					err := v.validate(c.token)
					require.Error(t, err)
					if c.want != nil {
						require.ErrorIs(t, err, c.want)
					}
				})
			}
		})
	}
}

func TestRefreshAccessTokenRefusesAnAccessToken(t *testing.T) {
	setSecrets(t)
	pair, _, err := GenerateTokenPair(uuid.New())
	require.NoError(t, err)
	_, err = RefreshAccessToken(pair.AccessToken)
	require.Error(t, err)
}

func TestTokensNeedBothSecrets(t *testing.T) {
	for _, missing := range []string{"JWT_SECRET", "JWT_REFRESH_SECRET"} {
		t.Run(missing, func(t *testing.T) {
			setSecrets(t)
			t.Setenv(missing, "")
			_, _, err := GenerateTokenPair(uuid.New())
			require.ErrorContains(t, err, missing)
		})
	}
}
