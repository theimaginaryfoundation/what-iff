package handlerutils

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry/telemetrytest"
	"go.uber.org/zap"
)

func TestTransferTime(t *testing.T) {
	const mib = 1 << 20
	for name, tc := range map[string]struct {
		size int64
		want time.Duration
	}{
		"nothing to send":             {0, transferMargin},
		"an attachment at its limit":  {30 * mib, 5 * time.Minute},
		"an account import":           {100 * mib, 800*time.Second + time.Minute},
		"an export of many gigabytes": {1 << 40, maxTransferTime},
	} {
		t.Run(name, func(t *testing.T) { require.Equal(t, tc.want, transferTime(tc.size)) })
	}
}

// uploadServer runs UploadFileAttachment behind a server with short timeouts.
func uploadServer(t *testing.T) *httptest.Server {
	t.Helper()
	telemetrytest.UseGlobal(t)
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attachment, tempPath, err := UploadFileAttachment(w, r, zap.NewNop(), uuid.New())
		if err != nil {
			return // already answered
		}
		AbandonFileAttachmentUpload(r.Context(), attachment, tempPath)
		RespondWithJSON(w, zap.NewNop(), http.StatusCreated, attachment.Name)
	}))
	ts.Config.ReadTimeout, ts.Config.WriteTimeout = 200*time.Millisecond, 200*time.Millisecond
	ts.Start()
	t.Cleanup(ts.Close)
	return ts
}

func TestUploadFileAttachment_ASlowUploadIsAccepted(t *testing.T) {
	ts := uploadServer(t)
	upload := multipartUploadRequest(t, "notes.txt", []byte("hello from a slow connection"))
	body, err := io.ReadAll(upload.Body)
	require.NoError(t, err)
	pr, pw := io.Pipe()
	go func() {
		_, _ = pw.Write(body[:len(body)/2])
		time.Sleep(500 * time.Millisecond)
		_, _ = pw.Write(body[len(body)/2:])
		_ = pw.Close()
	}()

	resp, err := http.Post(ts.URL, upload.Header.Get("Content-Type"), pr)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusCreated, resp.StatusCode)
}

func TestUploadFileAttachment_SaysTooLargeOnlyWhenItIs(t *testing.T) {
	post := func(body io.Reader) string {
		telemetrytest.UseGlobal(t)
		req := httptest.NewRequest(http.MethodPost, "/attachments", body)
		req.Header.Set("Content-Type", "multipart/form-data; boundary=xyz")
		rec := httptest.NewRecorder()
		_, _, err := UploadFileAttachment(rec, req, zap.NewNop(), uuid.New())
		require.Error(t, err)
		require.Equal(t, http.StatusBadRequest, rec.Code)
		return rec.Body.String()
	}
	const head = "--xyz\r\nContent-Disposition: form-data; name=\"attachment\"; filename=\"a.txt\"\r\n\r\n"

	require.Contains(t, post(strings.NewReader(head+strings.Repeat("a", MaxUploadBytes+1))), "File too large (max 30MB)")

	cutOff := post(strings.NewReader(head + "the connection dropped he"))
	require.NotContains(t, cutOff, "too large")
	require.Contains(t, cutOff, "could not be read")
}
