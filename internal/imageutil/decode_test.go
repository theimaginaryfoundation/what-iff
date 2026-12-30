package imageutil

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"io"
	"os"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

// pngOf is a PNG with the given header and, when whole, its rows of zeroes; otherwise no pixels.
func pngOf(t *testing.T, w, h, depth int, colorType byte, whole bool) []byte {
	t.Helper()
	var rows [][2]int
	if whole {
		rows = [][2]int{{w, h}}
	}
	return pngFile(t, w, h, depth, colorType, 0, rows)
}

// interlacedPNG is a whole interlaced PNG of zeroes: seven small pictures, one after the other.
func interlacedPNG(t *testing.T, w, h, depth int, colorType byte) []byte {
	t.Helper()
	var passes [][2]int
	for _, p := range [][4]int{{8, 8, 0, 0}, {8, 8, 4, 0}, {4, 8, 0, 4}, {4, 4, 2, 0}, {2, 4, 0, 2}, {2, 2, 1, 0}, {1, 2, 0, 1}} {
		passes = append(passes, [2]int{(w - p[2] + p[0] - 1) / p[0], (h - p[3] + p[1] - 1) / p[1]})
	}
	data := pngFile(t, w, h, depth, colorType, 1, passes)
	_, _, err := image.Decode(bytes.NewReader(data))
	require.NoError(t, err)
	return data
}

// pngFile is a PNG with the given header, whose pixels are zeroes for pictures of the given sizes.
func pngFile(t *testing.T, w, h, depth int, colorType, interlace byte, pictures [][2]int) []byte {
	t.Helper()
	var out bytes.Buffer
	chunk := func(name string, data []byte) {
		_ = binary.Write(&out, binary.BigEndian, uint32(len(data)))
		body := append([]byte(name), data...)
		out.Write(body)
		_ = binary.Write(&out, binary.BigEndian, crc32.ChecksumIEEE(body))
	}
	out.WriteString(pngSignature)
	head := binary.BigEndian.AppendUint32(nil, uint32(w))
	head = binary.BigEndian.AppendUint32(head, uint32(h))
	chunk("IHDR", append(head, byte(depth), colorType, 0, 0, interlace))
	if colorType == 3 {
		chunk("PLTE", make([]byte, 6))
	}
	var pixels bytes.Buffer
	z := zlib.NewWriter(&pixels)
	channels := map[byte]int{0: 1, 2: 3, 3: 1, 4: 2, 6: 4}[colorType]
	for _, size := range pictures {
		row := make([]byte, 1+(size[0]*depth*channels+7)/8)
		for range size[1] {
			_, err := z.Write(row)
			require.NoError(t, err)
		}
	}
	require.NoError(t, z.Close())
	chunk("IDAT", pixels.Bytes())
	chunk("IEND", nil)
	return out.Bytes()
}

// allocated is how many bytes f allocates, whether or not they are freed.
func allocated(f func()) int64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return int64(after.TotalAlloc - before.TotalAlloc)
}

// These tests measure memory, so none of them runs next to another.

func TestAnImageWithTooManyPixelsIsRefusedUndecoded(t *testing.T) {
	const grey, rgba = 0, 6
	for name, data := range map[string][]byte{
		"a valid black and white image": pngOf(t, 20000, 20000, 1, grey, true),
		"16 bits a channel":             pngOf(t, 6000, 6000, 16, rgba, false),
		"only a header":                 pngOf(t, 1<<16-1, 1<<16-1, 8, rgba, false),
		"an interlaced image":           interlacedPNG(t, 4000, 4000, 16, rgba),
		"a strip":                       pngOf(t, 1, 1<<20, 8, rgba, false),
	} {
		t.Run(name, func(t *testing.T) {
			require.Less(t, len(data), 1<<20)
			for step, f := range map[string]func() error{
				"upload": func() error {
					_, _, err := NormalizeForUpload(bytes.NewReader(data), io.Discard, "a.png", DefaultUploadImageMaxPx)
					return err
				},
				"thumbnail": func() error { _, err := GenerateThumbnail(data, DefaultThumbnailMaxPx); return err },
				"compact":   func() error { _, err := CompactPNG(data); return err },
				"decode":    func() error { _, _, _, err := Decode(data); return err },
			} {
				var err error
				used := allocated(func() { err = f() })
				require.ErrorIs(t, err, ErrTooLarge, step)
				require.Less(t, used, int64(4<<20), step)
			}
			require.Equal(t, data, CompactPNGForStorage(data), "it is stored as it is")
		})
	}
}

func TestALargePhotoIsAccepted(t *testing.T) {
	photo := image.NewYCbCr(image.Rect(0, 0, 8000, 6000), image.YCbCrSubsampleRatio420) // 48 megapixels
	var jpg bytes.Buffer
	require.NoError(t, jpeg.Encode(&jpg, photo, nil))
	turned := withOrientation(t, jpg.Bytes(), 6, binary.LittleEndian)

	var out bytes.Buffer
	var err error
	used := allocated(func() {
		_, _, err = NormalizeForUpload(bytes.NewReader(turned), &out, "a.jpg", DefaultUploadImageMaxPx)
	})
	require.NoError(t, err)
	if !raceEnabled {
		// The race detector makes sync.Pool drop the scaler's working memory at random.
		require.Less(t, used, int64(maxDecodedBytes))
	}
	cfg, _, err := image.DecodeConfig(&out)
	require.NoError(t, err)
	require.Equal(t, []int{1536, 2048}, []int{cfg.Width, cfg.Height}, "scaled, and turned upright")
}

// webpWithAlpha is testdata/lossy.webp, 150 by 100 pixels, with an opaque transparency plane of the
// given size.
func webpWithAlpha(t *testing.T, w, h int) []byte {
	t.Helper()
	lossy, err := os.ReadFile("testdata/lossy.webp")
	require.NoError(t, err)
	var body bytes.Buffer
	chunk := func(name string, data []byte) {
		body.WriteString(name)
		_ = binary.Write(&body, binary.LittleEndian, uint32(len(data)))
		body.Write(data)
		if len(data)%2 == 1 {
			body.WriteByte(0)
		}
	}
	body.WriteString("WEBP")
	chunk("VP8X", []byte{1 << 4, 0, 0, 0, byte(w - 1), byte((w - 1) >> 8), 0, byte(h - 1), byte((h - 1) >> 8), 0})
	chunk("ALPH", append([]byte{0}, bytes.Repeat([]byte{0xFF}, w*h)...))
	body.Write(lossy[12:])
	return append(binary.LittleEndian.AppendUint32([]byte("RIFF"), uint32(body.Len())), body.Bytes()...)
}

// The transparency of a WebP has to be the size of its picture: the decoder does not check, and the
// pixels could then not be read.
func TestAWebPWhoseTransparencyIsAnotherSizeIsRefused(t *testing.T) {
	uses := func(data []byte) map[string]error {
		_, _, upload := NormalizeForUpload(bytes.NewReader(data), io.Discard, "a.webp", 64)
		_, thumbnail := GenerateThumbnail(data, 64)
		_, _, done, plain := Decode(data)
		if plain == nil {
			done()
		}
		return map[string]error{"upload": upload, "thumbnail": thumbnail, "decode": plain}
	}
	for use, err := range uses(webpWithAlpha(t, 150, 100)) {
		require.NoError(t, err, use)
	}
	for _, size := range [][2]int{{2, 2}, {150, 99}, {149, 100}, {300, 50}, {151, 101}} {
		for use, err := range uses(webpWithAlpha(t, size[0], size[1])) {
			require.ErrorIs(t, err, image.ErrFormat, "%s, %v", use, size)
		}
	}
	require.True(t, decodeMemory.TryAcquire(maxDecodedBytes), "nothing is still held")
	decodeMemory.Release(maxDecodedBytes)
}

// A decoder that panics is a file that cannot be read, and leaves the memory to other images.
func TestADecoderThatPanicsIsAnError(t *testing.T) {
	const magic = "a format whose decoder panics"
	image.RegisterFormat("panics", magic,
		func(io.Reader) (image.Image, error) { panic("index out of range") },
		func(io.Reader) (image.Config, error) {
			return image.Config{ColorModel: color.RGBAModel, Width: 8, Height: 8}, nil
		})
	_, _, _, err := Decode([]byte(magic))
	require.ErrorIs(t, err, image.ErrFormat)
	require.True(t, decodeMemory.TryAcquire(maxDecodedBytes), "nothing is still held")
	decodeMemory.Release(maxDecodedBytes)
}

// The size worked out from the headers covers what the decoder takes, in every format.
func TestDecodedBytesCoversTheDecoder(t *testing.T) {
	const side = 1500
	bounds := image.Rect(0, 0, side, side)
	encodePNGOf := func(img image.Image) []byte { return encodePNG(t, img) }
	encodeJPEGOf := func(img image.Image) []byte {
		var b bytes.Buffer
		require.NoError(t, jpeg.Encode(&b, img, nil))
		return b.Bytes()
	}
	clear := image.NewNRGBA(bounds)
	clear64 := image.NewNRGBA64(bounds)
	opaque := image.NewRGBA(bounds)
	draw.Draw(opaque, bounds, image.White, image.Point{}, draw.Src)
	var animated bytes.Buffer
	require.NoError(t, gif.Encode(&animated, image.NewPaletted(bounds, color.Palette{color.Black, color.White}), nil))
	webp, err := os.ReadFile("testdata/lossy.webp")
	require.NoError(t, err)

	yuv := encodeJPEGOf(opaque)
	for name, data := range map[string][]byte{
		"PNG, transparent":             encodePNGOf(clear),
		"PNG, transparent, 16 bits":    encodePNGOf(clear64),
		"PNG, opaque":                  encodePNGOf(opaque),
		"PNG, grey":                    encodePNGOf(image.NewGray(bounds)),
		"PNG, palette":                 encodePNGOf(image.NewPaletted(bounds, color.Palette{color.Black, color.White})),
		"PNG, interlaced":              interlacedPNG(t, side, side, 8, 6),
		"PNG, interlaced, 16 bits":     interlacedPNG(t, side, side, 16, 6),
		"PNG, interlaced, palette":     interlacedPNG(t, side, side, 8, 3),
		"GIF":                          animated.Bytes(),
		"JPEG, grey":                   encodeJPEGOf(image.NewGray(bounds)),
		"JPEG, colour":                 yuv,
		"JPEG, RGB, said at the end":   withAdobeRGB(t, yuv),
		"JPEG, progressive, cut short": asProgressive(t, yuv),
		"WebP":                         webp,
	} {
		t.Run(name, func(t *testing.T) {
			size, _, err := decodedBytes(bytes.NewReader(data), 0)
			require.NoError(t, err)
			used := allocated(func() { _, _, _ = image.Decode(bytes.NewReader(data)) })
			require.LessOrEqual(t, used, size+size/20+256<<10)
			require.LessOrEqual(t, size, 5*used, "and is not far more than it takes")
		})
	}
}

// What re-encoding a PNG takes is counted too: a palette holds a byte a pixel, its copies five more.
func TestCompactingAPNGStaysWithinItsShare(t *testing.T) {
	const side = 1500
	bounds := image.Rect(0, 0, side, side)
	for name, data := range map[string][]byte{
		"palette":                 pngOf(t, side, side, 8, 3, true),
		"grey, 1 bit":             pngOf(t, side, side, 1, 0, true),
		"grey":                    pngOf(t, side, side, 8, 0, true),
		"opaque":                  pngOf(t, side, side, 8, 2, true),
		"opaque, many colours":    encodePNG(t, manyColours(bounds)),
		"transparent":             pngOf(t, side, side, 8, 6, true),
		"transparent, 16 bits":    pngOf(t, side, side, 16, 6, true),
		"transparent, interlaced": interlacedPNG(t, side, side, 8, 6),
		"palette, interlaced":     interlacedPNG(t, side, side, 8, 3),
	} {
		t.Run(name, func(t *testing.T) {
			share, _, err := decodedBytes(bytes.NewReader(data), 2*4)
			require.NoError(t, err)
			used := allocated(func() { _, err = CompactPNG(data) })
			require.NoError(t, err)
			files := 5 * int64(len(data)) // the compact file as it grows
			require.LessOrEqual(t, used, share+share/20+files+2<<20)
		})
	}

	// Small enough to decode, but not to copy.
	flat := pngOf(t, 8160, 8160, 8, 3, true)
	_, _, done, err := Decode(flat)
	require.NoError(t, err)
	done()
	used := allocated(func() { _, err = CompactPNG(flat) })
	require.ErrorIs(t, err, ErrTooLarge)
	require.Less(t, used, int64(4<<20))
	require.Equal(t, flat, CompactPNGForStorage(flat), "it is stored as it is")
}

// manyColours is an opaque picture with more colours than a palette holds.
func manyColours(bounds image.Rectangle) image.Image {
	img := image.NewRGBA(bounds)
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x / 8), G: uint8(y / 8), A: 255})
		}
	}
	return img
}

// withAdobeRGB adds the segment that says a JPEG holds RGB, after its pixels.
func withAdobeRGB(t *testing.T, jpg []byte) []byte {
	t.Helper()
	end := len(jpg) - 2 // the end-of-image marker
	out := append(bytes.Clone(jpg[:end]), 0xFF, 0xEE, 0, 14)
	out = append(out, "Adobe\x00\x64\x00\x00\x00\x00\x00"...)
	return append(out, jpg[end:]...)
}

// asProgressive marks a JPEG's frame as progressive. Its pixels no longer decode, but the decoder
// sets aside the memory for them before it finds out.
func asProgressive(t *testing.T, jpg []byte) []byte {
	t.Helper()
	at := bytes.Index(jpg, []byte{0xFF, 0xC0})
	require.Positive(t, at)
	out := bytes.Clone(jpg)
	out[at+1] = 0xC2
	scan := bytes.Index(out, []byte{0xFF, 0xDA})
	require.Positive(t, scan)
	out[scan+4+1+2*3+1] = 0 // a first scan of a progressive file ends at coefficient 0
	return out
}

func TestDecodingReleasesItsMemoryShare(t *testing.T) {
	good, bad := encodePNG(t, image.NewGray(image.Rect(0, 0, 8, 8))), pngOf(t, 64, 64, 8, 6, false)
	for range 3 {
		_, _, done, err := Decode(good)
		require.NoError(t, err)
		require.False(t, decodeMemory.TryAcquire(maxDecodedBytes), "held while the pixels are in use")
		done()
		_, err = GenerateThumbnail(good, 0)
		require.NoError(t, err)
		_, err = CompactPNG(good)
		require.NoError(t, err)
		_, _, err = NormalizeForUpload(bytes.NewBuffer(good), io.Discard, "a.png", 0)
		require.NoError(t, err)
		_, _, _, err = Decode(bad)
		require.Error(t, err)
	}
	require.True(t, decodeMemory.TryAcquire(maxDecodedBytes), "nothing is still held")
	decodeMemory.Release(maxDecodedBytes)
}
