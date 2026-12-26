package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// newNoRetryTestOpenAIProvider builds a provider whose client never retries, so
// per-request success/failure sequencing in tests is deterministic.
func newNoRetryTestOpenAIProvider(baseURL string) *provider.OpenAIProvider {
	client := openai.NewClient(option.WithAPIKey("test-key"), option.WithBaseURL(baseURL), option.WithMaxRetries(0))
	return provider.NewOpenAIProvider(nil, &client, nil, nil)
}

// --- marshalGenerateImageToolResult ---

func TestMarshalGenerateImageToolResult_RoundTrips(t *testing.T) {
	t.Parallel()
	out, err := marshalGenerateImageToolResult(generateImageToolResult{Success: true, Prompt: "a cat"})
	require.NoError(t, err)
	var got generateImageToolResult
	require.NoError(t, json.Unmarshal([]byte(out), &got))
	require.True(t, got.Success)
	require.Equal(t, "a cat", got.Prompt)
}

// --- clampGenerateImageCount ---

func TestClampGenerateImageCount(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in, want int
	}{
		{-1, 1},
		{0, 1},
		{1, 1},
		{4, 4},
		{5, 4},
		{100, 4},
	}
	for _, tc := range cases {
		require.Equal(t, tc.want, clampGenerateImageCount(tc.in))
	}
}

// --- parseGenerateImageQuality ---

func TestParseGenerateImageQuality(t *testing.T) {
	t.Parallel()
	low := "low"
	medium := "MEDIUM"
	high := " high "
	empty := ""
	bogus := "ultra"

	cases := []struct {
		name    string
		in      *string
		want    provider.ImageQuality
		wantErr bool
	}{
		{"nil defaults to low", nil, provider.ImageQualityLow, false},
		{"empty defaults to low", &empty, provider.ImageQualityLow, false},
		{"low", &low, provider.ImageQualityLow, false},
		{"medium case-insensitive", &medium, provider.ImageQualityMedium, false},
		{"high trimmed", &high, provider.ImageQualityHigh, false},
		{"invalid", &bogus, provider.ImageQualityLow, true},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := parseGenerateImageQuality(tc.in)
			require.Equal(t, tc.want, got)
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

// --- parseGenerateImageAspectRatio ---

func TestParseGenerateImageAspectRatio(t *testing.T) {
	t.Parallel()
	square := "square"
	landscape := "LANDSCAPE"
	portrait := " portrait "
	empty := ""
	bogus := "wide"

	cases := []struct {
		name    string
		in      *string
		want    provider.ImageAspectRatio
		wantErr bool
	}{
		{"nil defaults to square", nil, provider.ImageAspectRatioSquare, false},
		{"empty defaults to square", &empty, provider.ImageAspectRatioSquare, false},
		{"square", &square, provider.ImageAspectRatioSquare, false},
		{"landscape case-insensitive", &landscape, provider.ImageAspectRatioLandscape, false},
		{"portrait trimmed", &portrait, provider.ImageAspectRatioPortrait, false},
		{"invalid", &bogus, provider.ImageAspectRatioSquare, true},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := parseGenerateImageAspectRatio(tc.in)
			require.Equal(t, tc.want, got)
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

// --- generateImageTool ---

func imagesGenerateJSONServer(handler http.HandlerFunc) *httptest.Server {
	return httptest.NewServer(handler)
}

func imagesSuccessBody(b64 string) string {
	return `{"created":1,"data":[{"b64_json":"` + b64 + `"}]}`
}

func TestGenerateImageTool_InvalidArgsJSONReturnsErrorResult(t *testing.T) {
	t.Parallel()
	a := &Agent{logger: zap.NewNop()}
	out, atts, err := a.generateImageTool(context.Background(), &models.Chat{}, []byte("not json"))
	require.NoError(t, err)
	require.Nil(t, atts)
	var result generateImageToolResult
	require.NoError(t, json.Unmarshal([]byte(out), &result))
	require.False(t, result.Success)
	require.Contains(t, result.Error, "invalid arguments")
}

func TestGenerateImageTool_EmptyPromptReturnsErrorResult(t *testing.T) {
	t.Parallel()
	a := &Agent{logger: zap.NewNop()}
	args, err := json.Marshal(generateImageToolArgs{Prompt: "   "})
	require.NoError(t, err)
	out, atts, err := a.generateImageTool(context.Background(), &models.Chat{}, args)
	require.NoError(t, err)
	require.Nil(t, atts)
	var result generateImageToolResult
	require.NoError(t, json.Unmarshal([]byte(out), &result))
	require.False(t, result.Success)
	require.Equal(t, "prompt is required", result.Error)
}

func TestGenerateImageTool_InvalidQualityReturnsErrorResult(t *testing.T) {
	t.Parallel()
	a := &Agent{logger: zap.NewNop()}
	badQuality := "ultra"
	args, err := json.Marshal(generateImageToolArgs{Prompt: "a cat", Quality: &badQuality})
	require.NoError(t, err)
	out, atts, err := a.generateImageTool(context.Background(), &models.Chat{}, args)
	require.NoError(t, err)
	require.Nil(t, atts)
	var result generateImageToolResult
	require.NoError(t, json.Unmarshal([]byte(out), &result))
	require.False(t, result.Success)
	require.Contains(t, result.Error, "invalid quality")
}

func TestGenerateImageTool_SuccessSingleImage(t *testing.T) {
	t.Parallel()
	srv := imagesGenerateJSONServer(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(imagesSuccessBody("aGVsbG8=")))
	})
	defer srv.Close()

	a := &Agent{logger: zap.NewNop(), OpenAIProvider: newHTTPTestOpenAIProvider(srv.URL)}
	prefix := "my prefix/weird\\name"
	args, err := json.Marshal(generateImageToolArgs{Prompt: "a cat", FilenamePrefix: &prefix})
	require.NoError(t, err)

	out, atts, err := a.generateImageTool(context.Background(), &models.Chat{UserID: uuid.New(), ID: uuid.New()}, args)
	require.NoError(t, err)
	require.Len(t, atts, 1)
	require.Equal(t, "image/png", atts[0].FileType)
	require.Contains(t, atts[0].Name, "my_prefix_weird_name")

	var result generateImageToolResult
	require.NoError(t, json.Unmarshal([]byte(out), &result))
	require.True(t, result.Success)
	require.Equal(t, 1, result.Count)
	require.Len(t, result.Images, 1)
}

func TestGenerateImageTool_AllRequestsFailReturnsToolError(t *testing.T) {
	t.Parallel()
	srv := imagesGenerateJSONServer(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	defer srv.Close()

	a := &Agent{logger: zap.NewNop(), OpenAIProvider: newNoRetryTestOpenAIProvider(srv.URL)}
	args, err := json.Marshal(generateImageToolArgs{Prompt: "a cat"})
	require.NoError(t, err)

	out, atts, err := a.generateImageTool(context.Background(), &models.Chat{UserID: uuid.New(), ID: uuid.New()}, args)
	require.Error(t, err)
	require.Empty(t, out)
	require.Nil(t, atts)
	require.Contains(t, err.Error(), "failed to generate image")
}

func TestGenerateImageTool_SafetyViolationPersistsEventAndReturnsAssistantMessage(t *testing.T) {
	t.Parallel()
	srv := imagesGenerateJSONServer(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"code":"moderation_blocked","message":"rejected by the safety system"}}`))
	})
	defer srv.Close()

	ds, mock, cleanup := newTestDatastore(t)
	defer cleanup()
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO .*safety_violation_events.*").
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	a := &Agent{logger: zap.NewNop(), OpenAIProvider: newHTTPTestOpenAIProvider(srv.URL), ds: ds}
	args, err := json.Marshal(generateImageToolArgs{Prompt: "a cat"})
	require.NoError(t, err)

	chat := &models.Chat{UserID: uuid.New(), ID: uuid.New(), Name: "chat name"}
	out, atts, err := a.generateImageTool(context.Background(), chat, args)
	require.NoError(t, err)
	require.Nil(t, atts)

	var result generateImageToolResult
	require.NoError(t, json.Unmarshal([]byte(out), &result))
	require.False(t, result.Success)
	require.Equal(t, safetyViolationAssistantMessage, result.Error)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestGenerateImageTool_PartialFailureReportsCountsInResult(t *testing.T) {
	t.Parallel()
	var calls int32
	srv := imagesGenerateJSONServer(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		if n == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(imagesSuccessBody("aGVsbG8=")))
	})
	defer srv.Close()

	a := &Agent{logger: zap.NewNop(), OpenAIProvider: newNoRetryTestOpenAIProvider(srv.URL)}
	count := 2
	args, err := json.Marshal(generateImageToolArgs{Prompt: "a cat", Count: &count})
	require.NoError(t, err)

	out, atts, err := a.generateImageTool(context.Background(), &models.Chat{UserID: uuid.New(), ID: uuid.New()}, args)
	require.NoError(t, err)
	require.Len(t, atts, 1)

	var result generateImageToolResult
	require.NoError(t, json.Unmarshal([]byte(out), &result))
	require.True(t, result.Success)
	require.Equal(t, 2, result.Count)
	require.Contains(t, result.Error, "some requests failed")
}

func TestParseGenerateImageFolder(t *testing.T) {
	t.Parallel()
	mixed := "  Charts / Oura "
	empty := ""
	bad := "../up"

	got, err := parseGenerateImageFolder(nil)
	require.NoError(t, err)
	require.Equal(t, "", got, "nil leaves the image at the top level")

	got, err = parseGenerateImageFolder(&empty)
	require.NoError(t, err)
	require.Equal(t, "", got)

	got, err = parseGenerateImageFolder(&mixed)
	require.NoError(t, err)
	require.Equal(t, "charts/oura", got)

	_, err = parseGenerateImageFolder(&bad)
	require.ErrorIs(t, err, models.ErrInvalidFolder)

	reserved := "skills/pdf-forms/assets"
	_, err = parseGenerateImageFolder(&reserved)
	require.ErrorIs(t, err, models.ErrReservedFolder, "refused before an image is generated")
}

func TestGenerateImageTool_InvalidFolderReturnsErrorResult(t *testing.T) {
	t.Parallel()
	a := &Agent{logger: zap.NewNop()}
	badFolder := "a/../b"
	args, err := json.Marshal(generateImageToolArgs{Prompt: "a cat", Folder: &badFolder})
	require.NoError(t, err)
	out, atts, err := a.generateImageTool(context.Background(), &models.Chat{}, args)
	require.NoError(t, err)
	require.Nil(t, atts, "no image is generated (or paid for) with a folder the gallery would refuse")
	var result generateImageToolResult
	require.NoError(t, json.Unmarshal([]byte(out), &result))
	require.False(t, result.Success)
	require.Contains(t, result.Error, "invalid folder")
}

func TestGenerateImageTool_FilesTheImagesInTheRequestedFolder(t *testing.T) {
	t.Parallel()
	srv := imagesGenerateJSONServer(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(imagesSuccessBody("aGVsbG8=")))
	})
	defer srv.Close()

	a := &Agent{logger: zap.NewNop(), OpenAIProvider: newHTTPTestOpenAIProvider(srv.URL)}
	folder := "Daily Graphs/Oura"
	args, err := json.Marshal(generateImageToolArgs{Prompt: "a chart", Folder: &folder})
	require.NoError(t, err)

	out, atts, err := a.generateImageTool(context.Background(), &models.Chat{UserID: uuid.New(), ID: uuid.New()}, args)
	require.NoError(t, err)
	require.Len(t, atts, 1)
	require.Equal(t, "daily graphs/oura", atts[0].Folder, "the attachment carries the folder to be saved with")

	var result generateImageToolResult
	require.NoError(t, json.Unmarshal([]byte(out), &result))
	require.Equal(t, "daily graphs/oura", result.Folder, "the model is told where the images went")
}

// --- metering ---

// recordingMeter captures what the tool asks of the meter.
type recordingMeter struct {
	allow bool
	// onCheck and onRecord, when set, run inside the call.
	onCheck  func()
	onRecord func(metering.Usage)

	mu      sync.Mutex
	checks  []string
	records []metering.Usage
}

func (m *recordingMeter) Check(_ context.Context, _ uuid.UUID, _, actionType string) metering.Decision {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.checks = append(m.checks, actionType)
	if m.onCheck != nil {
		m.onCheck()
	}
	return metering.Decision{Allowed: m.allow}
}

func (m *recordingMeter) Record(_ context.Context, _ metering.Decision, u metering.Usage) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.records = append(m.records, u)
	if m.onRecord != nil {
		m.onRecord(u)
	}
}

func (m *recordingMeter) recorded() []metering.Usage {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]metering.Usage(nil), m.records...)
}

func TestGenerateImageTool_BillsEachImageThroughTheMeter(t *testing.T) {
	t.Parallel()
	srv := imagesGenerateJSONServer(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(imagesSuccessBody("aGVsbG8=")))
	})
	defer srv.Close()

	meter := &recordingMeter{allow: true}
	a := &Agent{logger: zap.NewNop(), OpenAIProvider: newHTTPTestOpenAIProvider(srv.URL), meter: meter}
	count, quality := 2, "medium"
	args, err := json.Marshal(generateImageToolArgs{Prompt: "a cat", Count: &count, Quality: &quality})
	require.NoError(t, err)

	userID, chatID := uuid.New(), uuid.New()
	_, atts, err := a.generateImageTool(context.Background(), &models.Chat{UserID: userID, ID: chatID}, args)
	require.NoError(t, err)
	require.Len(t, atts, 2)

	require.Equal(t, []string{models.ActionTypeImageGeneration}, meter.checks, "gated once, before generating")
	require.Len(t, meter.records, 2, "one billable event per image")
	for i, u := range meter.records {
		require.Equal(t, userID, u.UserID)
		require.Equal(t, models.ActionTypeImageGeneration, u.ActionType)
		require.Equal(t, "medium", u.ImageQuality)
		require.Equal(t, "openai", u.ImageProvider)
		require.Equal(t, chatID.String(), u.ChatID)
		require.Equal(t, "tool", u.Metadata["path"])
		require.Equal(t, i+1, u.Metadata["image_index"])
	}
}

func TestGenerateImageTool_RejectedByMeterGeneratesNothing(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	srv := imagesGenerateJSONServer(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(imagesSuccessBody("aGVsbG8=")))
	})
	defer srv.Close()

	meter := &recordingMeter{allow: false}
	a := &Agent{logger: zap.NewNop(), OpenAIProvider: newHTTPTestOpenAIProvider(srv.URL), meter: meter}
	args, err := json.Marshal(generateImageToolArgs{Prompt: "a cat"})
	require.NoError(t, err)

	out, atts, err := a.generateImageTool(context.Background(), &models.Chat{UserID: uuid.New(), ID: uuid.New()}, args)
	require.NoError(t, err)
	require.Empty(t, atts)
	require.EqualValues(t, 0, hits.Load(), "no provider call without credits")
	require.Empty(t, meter.records)

	var result generateImageToolResult
	require.NoError(t, json.Unmarshal([]byte(out), &result))
	require.False(t, result.Success)
	require.Contains(t, result.Error, "credits")
}

// Each generated image carries its thumbnail, so the tool loop shows the model that instead of
// the full image and the save stores it (what-iff#419). An undecodable payload has none.
func TestGenerateImageTool_AttachesAThumbnailOfEachImage(t *testing.T) {
	t.Parallel()
	var pic bytes.Buffer
	require.NoError(t, png.Encode(&pic, image.NewNRGBA(image.Rect(0, 0, 1024, 1536))))
	srv := imagesGenerateJSONServer(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(imagesSuccessBody(base64.StdEncoding.EncodeToString(pic.Bytes()))))
	})
	defer srv.Close()

	a := &Agent{logger: zap.NewNop(), OpenAIProvider: newHTTPTestOpenAIProvider(srv.URL)}
	args, err := json.Marshal(generateImageToolArgs{Prompt: "a cat"})
	require.NoError(t, err)
	_, atts, err := a.generateImageTool(context.Background(), &models.Chat{UserID: uuid.New(), ID: uuid.New()}, args)
	require.NoError(t, err)
	require.Len(t, atts, 1)
	thumb, format, err := image.Decode(bytes.NewReader(atts[0].Thumbnail))
	require.NoError(t, err)
	require.Equal(t, "jpeg", format)
	require.Equal(t, image.Pt(170, 256), thumb.Bounds().Size())

	require.Nil(t, a.generatedImageThumbnail("aGVsbG8="), "not an image")
}
