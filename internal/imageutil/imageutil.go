// Package imageutil provides image processing and gallery upload helpers that
// are shared between the agent layer and the HTTP handler layer without
// creating import cycles.
package imageutil

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	_ "image/gif" // register GIF decoder
	"image/jpeg"
	"io"
	"path/filepath"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
	"go.uber.org/zap"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // register WebP decoder: some image vendors return WebP
)

const (
	DefaultThumbnailMaxPx   = 256
	DefaultUploadImageMaxPx = 2048
	// UploadJPEGQuality is the quality a JPEG upload is re-encoded at: high enough
	// that the second generation of loss does not show.
	UploadJPEGQuality = 90
)

// NormalizeForUpload decodes an accepted image from input, scales it down when
// its longest edge exceeds maxPx, and re-encodes it to output. It returns the
// renamed filename and its content type. Images that already fit keep their
// original dimensions; normalization never upscales. Re-encoding also drops
// metadata such as EXIF, after applying a JPEG's orientation to its pixels.
//
// The format follows the input (ADR 0x047 §9):
//   - a JPEG stays a JPEG (quality UploadJPEGQuality): it is already lossy, and
//     storing its pixels as PNG would only make it several times larger;
//   - everything else (PNG, GIF, WebP) becomes a compact PNG; see CompactPNG.
//
// An image with too many pixels to decode safely is ErrTooLarge. input is read from its start; one
// that cannot seek is read into memory first.
func NormalizeForUpload(input io.Reader, output io.Writer, fileName string, maxPx int) (string, string, error) {
	if maxPx <= 0 {
		maxPx = DefaultUploadImageMaxPx
	}

	file, ok := input.(io.ReadSeeker)
	if !ok {
		data, err := io.ReadAll(input)
		if err != nil {
			return "", "", fmt.Errorf("read image for upload: %w", err)
		}
		file = bytes.NewReader(data)
	}
	// Only a JPEG's EXIF header is needed as bytes, and it sits at the start of the
	// file, so the head is kept and the rest is decoded as it streams.
	head := make([]byte, exifHeadBytes)
	n, err := io.ReadFull(file, head)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return "", "", fmt.Errorf("read image for upload: %w", err)
	}
	head = head[:n]
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", "", fmt.Errorf("read image for upload: %w", err)
	}
	src, format, done, err := decode(file, maxDecodedBytes)
	if err != nil {
		return "", "", fmt.Errorf("decode image for upload: %w", err)
	}
	defer done()

	bounds := src.Bounds()
	srcW, srcH := bounds.Dx(), bounds.Dy()
	if srcW == 0 || srcH == 0 {
		return "", "", fmt.Errorf("image has zero dimension (%dx%d)", srcW, srcH)
	}

	dst := src
	if srcW > maxPx || srcH > maxPx {
		dst = scale(src, maxPx)
	}
	if format == "jpeg" {
		// Turned once scaled down, which gives the same picture for far less memory.
		dst = applyOrientation(dst, jpegOrientation(head))
	}

	base := fileName[:len(fileName)-len(filepath.Ext(fileName))]
	if format == "jpeg" {
		if err := jpeg.Encode(output, dst, &jpeg.Options{Quality: UploadJPEGQuality}); err != nil {
			return "", "", fmt.Errorf("encode upload image as JPEG: %w", err)
		}
		return base + ".jpg", "image/jpeg", nil
	}
	if err := encodeCompactPNG(output, dst); err != nil {
		return "", "", fmt.Errorf("encode upload image as PNG: %w", err)
	}
	return base + ".png", "image/png", nil
}

// scaleBand is how many rows or columns are scaled at a time.
const scaleBand = 64

// scale is src with its longest edge scaled to maxPx. The width and then the height are scaled, each
// a band at a time: the scaler's own working memory, 32 bytes for each source row and scaled column,
// would otherwise be several times the size of a large photo.
func scale(src image.Image, maxPx int) *image.RGBA {
	b := src.Bounds()
	w, h := scaledDimensions(b.Dx(), b.Dy(), maxPx)
	// A scaler keeps its working memory between bands; it takes a last, smaller band too.
	rows := xdraw.BiLinear.NewScaler(w, min(scaleBand, b.Dy()), b.Dx(), min(scaleBand, b.Dy()))
	narrow := image.NewRGBA(image.Rect(0, 0, w, b.Dy()))
	for y := 0; y < b.Dy(); y += scaleBand {
		band := image.Rect(0, y, w, min(y+scaleBand, b.Dy()))
		from := image.Rect(b.Min.X, b.Min.Y+band.Min.Y, b.Max.X, b.Min.Y+band.Max.Y)
		rows.Scale(narrow, band, src, from, xdraw.Src, nil)
	}
	columns := xdraw.BiLinear.NewScaler(min(scaleBand, w), h, min(scaleBand, w), b.Dy())
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x += scaleBand {
		right := min(x+scaleBand, w)
		columns.Scale(dst, image.Rect(x, 0, right, h), narrow, image.Rect(x, 0, right, b.Dy()), xdraw.Src, nil)
	}
	return dst
}

func scaledDimensions(srcW, srcH, maxPx int) (int, int) {
	if srcW >= srcH {
		return maxPx, max(1, srcH*maxPx/srcW)
	}
	return max(1, srcW*maxPx/srcH), maxPx
}

// thumbnailBackground is what shows through the transparent parts of an image in its thumbnail.
// JPEG has no transparency, and a mid-light gray keeps both dark and light artwork visible.
var thumbnailBackground = color.Gray{Y: 0xB4}

// GenerateThumbnail decodes data as an image, scales it so the longest edge is
// at most maxPx pixels (aspect ratio preserved), and returns JPEG-encoded bytes.
// Transparent parts are drawn over thumbnailBackground.
// An image with too many pixels to decode safely is ErrTooLarge.
func GenerateThumbnail(data []byte, maxPx int) ([]byte, error) {
	if maxPx <= 0 {
		maxPx = DefaultThumbnailMaxPx
	}

	src, _, done, err := decode(bytes.NewReader(data), maxDecodedBytes)
	if err != nil {
		return nil, fmt.Errorf("decode image for thumbnail: %w", err)
	}
	defer done()

	bounds := src.Bounds()
	srcW, srcH := bounds.Dx(), bounds.Dy()
	if srcW == 0 || srcH == 0 {
		return nil, fmt.Errorf("image has zero dimension (%dx%d)", srcW, srcH)
	}

	dst := src
	if srcW > maxPx || srcH > maxPx {
		dst = scale(src, maxPx)
	}

	// Drawn once scaled, so the background needs only the thumbnail's own memory.
	thumb := image.NewRGBA(image.Rect(0, 0, dst.Bounds().Dx(), dst.Bounds().Dy()))
	xdraw.Draw(thumb, thumb.Bounds(), image.NewUniform(thumbnailBackground), image.Point{}, xdraw.Src)
	xdraw.Draw(thumb, thumb.Bounds(), dst, dst.Bounds().Min, xdraw.Over)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, thumb, &jpeg.Options{Quality: 80}); err != nil {
		return nil, fmt.Errorf("encode thumbnail as JPEG: %w", err)
	}
	return buf.Bytes(), nil
}

// UploadThumbnail stores an image attachment's thumbnail: thumb when the caller already made one,
// otherwise one generated from the image in data. Best-effort: a failure is logged, and the image
// is shown full size instead.
func UploadThumbnail(ctx context.Context, fileStore storage.FileStore, logger *zap.Logger, userID, attachmentID uuid.UUID, data, thumb []byte) {
	if fileStore == nil {
		return
	}
	if len(thumb) == 0 {
		var err error
		if thumb, err = GenerateThumbnail(data, DefaultThumbnailMaxPx); err != nil {
			logger.Warn("imageutil: failed to generate thumbnail",
				zap.String("attachment_id", attachmentID.String()),
				zap.Error(err))
			return
		}
	}
	thumbKey := storage.FileKeyForImageThumbnail(userID, attachmentID)
	if err := fileStore.UploadFile(ctx, thumbKey, thumb, "image/jpeg"); err != nil {
		logger.Warn("imageutil: failed to upload thumbnail",
			zap.String("attachment_id", attachmentID.String()),
			zap.Error(err))
	}
}
