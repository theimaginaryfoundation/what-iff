package provider

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/responses"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// openai-go's Error() stopped carrying the response body (v3.51), so these use errors the SDK
// itself builds from a real HTTP response. A hand-made error with the wording in its text would
// pass even with the matchers reading only the SDK's bare status summary.

func errorBodyServer(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
}

// rawSDKError returns the SDK's own error for one Responses request, with no wrapping of ours.
func rawSDKError(t *testing.T, status int, body string) error {
	t.Helper()
	srv := errorBodyServer(t, status, body)
	t.Cleanup(srv.Close)
	client := openai.NewClient(option.WithAPIKey("k"), option.WithBaseURL(srv.URL), option.WithMaxRetries(0))
	_, err := client.Responses.New(context.Background(), responses.ResponseNewParams{Model: "test"})
	var apiErr *openai.Error
	require.ErrorAs(t, err, &apiErr)
	return err
}

func TestProviderErrorMatchers_ReadSDKErrorFields(t *testing.T) {
	t.Run("context overflow", func(t *testing.T) {
		err := rawSDKError(t, http.StatusBadRequest,
			`{"error":{"message":"This model's maximum context length is 128000 tokens.","type":"invalid_request_error","code":"context_length_exceeded"}}`)
		require.True(t, IsContextOverflowError(err))
	})
	t.Run("Meta context overflow", func(t *testing.T) {
		err := rawSDKError(t, http.StatusBadRequest,
			`{"error":{"message":"You passed 1200064 input tokens and requested 1 output tokens. However, the model's context length is only 1048576 tokens.","type":"invalid_request_error","param":null,"code":null}}`)
		require.True(t, IsContextOverflowError(err))
	})
	t.Run("Meta content policy", func(t *testing.T) {
		err := rawSDKError(t, http.StatusBadRequest,
			`{"error":{"message":"The image was refused.","type":"invalid_request_error","code":"content_policy_violation"}}`)
		v, ok := ParseSafetyViolationErrorFor(models.SafetyViolationProviderMeta, err)
		require.True(t, ok)
		require.Equal(t, "content_policy_violation", v.ProviderCode)
		_, ok = ParseSafetyViolationErrorFor(models.SafetyViolationProviderMistral, err)
		require.False(t, ok, "the code is read for Meta only")
	})
	t.Run("content policy", func(t *testing.T) {
		err := rawSDKError(t, http.StatusBadRequest,
			`{"error":{"message":"Your request was rejected by the safety system.","type":"image_generation_user_error","code":"moderation_blocked"}}`)
		v, ok := ParseSafetyViolationErrorFor(models.SafetyViolationProviderOpenAI, err)
		require.True(t, ok)
		require.Equal(t, "moderation_blocked", v.ProviderCode)
		require.Equal(t, "Your request was rejected by the safety system.", v.ProviderMessage)
	})
	t.Run("reasoning summary needs a verified organization", func(t *testing.T) {
		err := rawSDKError(t, http.StatusBadRequest,
			`{"error":{"message":"Your organization must be verified to generate reasoning summaries.","type":"invalid_request_error","param":"reasoning.summary","code":"unsupported_value"}}`)
		require.True(t, isOpenAISummaryVerificationError(err))
	})
	t.Run("Moonshot context overflow", func(t *testing.T) {
		err := rawSDKError(t, http.StatusBadRequest,
			`{"error":{"type":"invalid_request_error","message":"Input token length too long"}}`)
		require.True(t, IsContextOverflowError(err))
	})
	t.Run("Moonshot content filter", func(t *testing.T) {
		err := rawSDKError(t, http.StatusBadRequest,
			`{"error":{"type":"content_filter","message":"The request was rejected because it was considered high risk"}}`)
		v, ok := ParseSafetyViolationErrorFor(models.SafetyViolationProviderMoonshot, err)
		require.True(t, ok)
		require.Equal(t, "content_filter", v.ViolationType)
		require.Equal(t, "The request was rejected because it was considered high risk", v.ProviderMessage)
		_, ok = ParseSafetyViolationErrorFor(models.SafetyViolationProviderMistral, err)
		require.False(t, ok, "the wording is read for Moonshot only")
	})
	t.Run("unrelated 400", func(t *testing.T) {
		err := rawSDKError(t, http.StatusBadRequest,
			`{"error":{"message":"Invalid value for 'temperature'.","type":"invalid_request_error","param":"temperature"}}`)
		require.False(t, IsContextOverflowError(err))
		require.False(t, isOpenAISummaryVerificationError(err))
		_, ok := ParseSafetyViolationErrorFor(models.SafetyViolationProviderOpenAI, err)
		require.False(t, ok)
	})
}

// A failed call's error names what the provider said, keeps the SDK error reachable (status
// classification and retries use it), and does not bring back the request URL the SDK dropped.
func TestCallWithRetry_ErrorCarriesProviderFields(t *testing.T) {
	srv := errorBodyServer(t, http.StatusBadRequest,
		`{"error":{"message":"Invalid value for 'temperature'.","type":"invalid_request_error","param":"temperature"}}`)
	defer srv.Close()

	_, err := newTestOpenAIProvider(srv.URL).CallWithRetry(context.Background(), responses.ResponseNewParams{Model: "test"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "400 Bad Request")
	require.Contains(t, err.Error(), "Invalid value for 'temperature'.")
	require.Contains(t, err.Error(), `"param":"temperature"`)
	require.NotContains(t, err.Error(), srv.URL)

	var apiErr *openai.Error
	require.True(t, errors.As(err, &apiErr))
	require.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
}
