package provider

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
)

// MetaImageModel is the Muse Image model the image tool uses.
const MetaImageModel = "muse-image-2.0"

// metaMaxRetryAfter is the wait Meta asks for when traffic to a model grows too fast. Retrying sooner
// only gets another 429.
const metaMaxRetryAfter = time.Minute

// MetaImageGenerator calls the Meta Model API's images/generations. Muse Image 2 is not
// on Chat Completions, so it cannot go through MetaAdapter; it answers with base64 only.
//
// The credential is set by the transport's Meta host rule (Bearer).
type MetaImageGenerator struct {
	imageHTTPClient
	baseURL string
	model   string
	tel     *telemetry.Telemetry
}

// NewMetaImageGenerator builds a generator for Meta's API root baseURL ("" is DefaultMetaBaseURL).
func NewMetaImageGenerator(client *http.Client, baseURL string, tel *telemetry.Telemetry) *MetaImageGenerator {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultMetaBaseURL
	}
	return &MetaImageGenerator{imageHTTPClient: imageHTTPClient{client: client, maxRetryAfter: metaMaxRetryAfter}, baseURL: baseURL, model: MetaImageModel, tel: tel}
}

func (g *MetaImageGenerator) Provider() models.ModelProvider { return models.ModelProviderMeta }
func (g *MetaImageGenerator) Model() string                  { return g.model }

type metaImageRequest struct {
	Model          string `json:"model"`
	Prompt         string `json:"prompt"`
	Size           string `json:"size"`
	N              int    `json:"n"`
	ResponseFormat string `json:"response_format"`
	OutputFormat   string `json:"output_format"`
}

type metaImageResponse struct {
	Data []struct {
		B64JSON string `json:"b64_json"`
	} `json:"data"`
}

// metaContentPolicyCode is Meta's error code for a prompt or image it refused.
const metaContentPolicyCode = "content_policy_violation"

func buildMetaImageRequest(model, prompt string, quality ImageQuality, aspectRatio ImageAspectRatio) metaImageRequest {
	// Muse Image has no quality knob and bills a flat rate per image, so quality only picks the
	// size: the OpenAI shapes, doubled on each side for high. Sizes are any WxH from 512x512 to
	// about 4.6M pixels; sides count in multiples of 16, so 1360 rather than 1365.
	w, h := 1024, 1024
	switch aspectRatio {
	case ImageAspectRatioLandscape:
		w, h = 1536, 1024
	case ImageAspectRatioPortrait:
		w, h = 1024, 1536
	}
	if quality == ImageQualityHigh {
		switch {
		case w == h:
			w, h = 2048, 2048
		case w > h:
			w, h = 2048, 1360
		default:
			w, h = 1360, 2048
		}
	}
	// Muse answers webp by default; the rest of the app expects what OpenAI sends.
	return metaImageRequest{Model: model, Prompt: prompt, Size: fmt.Sprintf("%dx%d", w, h), N: 1, ResponseFormat: "b64_json", OutputFormat: "png"}
}

func (g *MetaImageGenerator) GenerateImage(ctx context.Context, prompt string, quality ImageQuality, aspectRatio ImageAspectRatio) (GeneratedImage, error) {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return GeneratedImage{}, fmt.Errorf("prompt is required")
	}
	call := startGenAICall(ctx, g.tel, telemetry.DependencyMeta, g.model, genAIOpGenerateImage)
	var resp metaImageResponse
	err := g.postJSON(ctx, joinURL(g.baseURL, "images/generations"), nil, buildMetaImageRequest(g.model, prompt, quality, aspectRatio), &resp)
	call.end(err)
	if err != nil {
		return GeneratedImage{}, metaImageError(err)
	}
	if len(resp.Data) == 0 || strings.TrimSpace(resp.Data[0].B64JSON) == "" {
		return GeneratedImage{}, fmt.Errorf("meta returned no image")
	}
	data, err := base64.StdEncoding.DecodeString(resp.Data[0].B64JSON)
	if err != nil {
		return GeneratedImage{}, fmt.Errorf("meta image: %w", err)
	}
	return imageFromBytes(data)
}

// metaImageError turns Meta's content-policy refusal into a safety violation.
func metaImageError(err error) error {
	var apiErr *imageAPIError
	if !errors.As(err, &apiErr) {
		return err
	}
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal([]byte(apiErr.Body), &body) == nil && body.Error.Code == metaContentPolicyCode {
		return imageSafetyViolation(models.SafetyViolationProviderMeta, body.Error.Code, body.Error.Message, apiErr.Body)
	}
	return err
}
