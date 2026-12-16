package signuprequest

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWith(t *testing.T) {
	_, ok := From(context.Background())
	require.False(t, ok)

	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Add("X-Forwarded-For", "1.1.1.1, 2.2.2.2")
	r.Header.Add("X-Forwarded-For", "3.3.3.3")
	r.Header.Set(DeviceIDHeader, " abc ")
	info, ok := From(With(context.Background(), r, true))
	require.True(t, ok)
	require.Equal(t, []string{"1.1.1.1", "2.2.2.2", "3.3.3.3"}, info.ForwardedFor)
	require.Equal(t, "abc", info.DeviceID)
	require.True(t, info.EmailVerified)
}
