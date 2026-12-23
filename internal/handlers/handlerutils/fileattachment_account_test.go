package handlerutils

import (
	"io"
	"net/http"
	"os"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/filechunker"
	"github.com/theimaginaryfoundation/what-iff/internal/apicontext"
	"github.com/theimaginaryfoundation/what-iff/internal/docextract/docextracttest"
	"github.com/theimaginaryfoundation/what-iff/internal/utils"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// The upload's embeddings run in the background, after the request has ended.
// They must still run as the uploader, so they are made with that account's
// provider key rather than with none.
func TestTriggerAsyncFileChunkingEmbedsAsTheUploader(t *testing.T) {
	owner := uuid.New()
	var seen atomic.Value
	client := openai.NewClient(
		option.WithAPIKey("unused"),
		option.WithMaxRetries(0),
		option.WithHTTPClient(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if id, ok := apicontext.UserIDFrom(r.Context()); ok {
				seen.Store(id)
			}
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: http.NoBody, Request: r}, nil
		})}),
	)
	pipeline := filechunker.NewFileChunkPipeline(&client, nil, zap.NewNop())
	path := tempUpload(t, 4)

	TriggerAsyncFileChunking(zap.NewNop(), owner, pipeline, uuid.New(), path, "notes.txt")

	requireRemoved(t, path)
	require.NotNil(t, seen.Load(), "no embedding request carried an account")
	require.Equal(t, owner, seen.Load(), "the embedding request carries the uploader")
}

// Every document type whose text can be read is indexed on upload, with its text and not its bytes.
func TestTriggerAsyncFileChunkingIndexesDocuments(t *testing.T) {
	bodies := make(chan string, 1)
	client := openai.NewClient(
		option.WithAPIKey("unused"),
		option.WithMaxRetries(0),
		option.WithHTTPClient(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			body, _ := io.ReadAll(r.Body)
			bodies <- string(body)
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: http.NoBody, Request: r}, nil
		})}),
	)
	pipeline := filechunker.NewFileChunkPipeline(&client, nil, zap.NewNop())
	for name, data := range map[string][]byte{
		"lease.docx": docextracttest.DOCX("The rent is 900."),
		"plan.ipynb": []byte(`{"cells":[{"cell_type":"markdown","source":"The rent is 900."}]}`),
	} {
		path := tempUpload(t, 0)
		require.NoError(t, os.WriteFile(path, data, 0o600))
		TriggerAsyncFileChunking(zap.NewNop(), uuid.New(), pipeline, uuid.New(), path, name)
		requireRemoved(t, path)
		select {
		case body := <-bodies:
			require.Contains(t, body, "The rent is 900.", name)
		default:
			t.Fatalf("%s was not indexed", name)
		}
	}
	for _, name := range []string{"a.docx", "a.xlsx", "a.pptx", "a.ipynb"} {
		info, err := utils.GetFileType(name)
		require.NoError(t, err)
		require.True(t, info.VectorSupport && filechunker.Indexable(name, info.ContentType), name)
	}
}
