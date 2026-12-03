package openaierr

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/responses"
	"github.com/stretchr/testify/require"
)

// sdkError is the SDK's own error for a request answered with status and body.
func sdkError(t *testing.T, status int, body string) error {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	client := openai.NewClient(option.WithAPIKey("k"), option.WithBaseURL(srv.URL), option.WithMaxRetries(0))
	_, err := client.Responses.New(context.Background(), responses.ResponseNewParams{Model: "test"})
	require.Error(t, err)
	return err
}

func TestWithDetail_AddsProviderFields(t *testing.T) {
	raw := sdkError(t, http.StatusBadRequest,
		`{"error":{"message":"Invalid value for 'temperature'.","type":"invalid_request_error","param":"temperature","code":null}}`)
	// The premise: the SDK's own text is a bare status.
	require.NotContains(t, raw.Error(), "temperature")

	err := WithDetail(fmt.Errorf("call failed: %w", raw))
	require.Equal(t,
		`call failed: OpenAI API error: 400 Bad Request: `+
			`{"error":{"message":"Invalid value for 'temperature'.","param":"temperature","type":"invalid_request_error"}}`,
		err.Error())

	var apiErr *openai.Error
	require.True(t, errors.As(err, &apiErr), "the SDK error stays reachable")
	require.Equal(t, http.StatusBadRequest, apiErr.StatusCode)

	// Idempotent: a second pass adds nothing.
	require.Equal(t, err.Error(), Text(err))
	require.Same(t, err, WithDetail(err))
}

func TestWithDetail_NothingToAdd(t *testing.T) {
	plain := errors.New("boom")
	require.Same(t, plain, WithDetail(plain))
	require.Equal(t, "boom", Text(plain))
	require.Empty(t, Fields(plain))
	require.NoError(t, WithDetail(nil))
	require.Empty(t, Text(nil))

	// An error response without an error object (a proxy's HTML page, say).
	bare := sdkError(t, http.StatusBadGateway, `<html>bad gateway</html>`)
	require.Same(t, bare, WithDetail(bare))
}
