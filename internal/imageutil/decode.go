package imageutil

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"

	"golang.org/x/image/riff"
	"golang.org/x/image/vp8"
	"golang.org/x/image/vp8l"
	"golang.org/x/sync/semaphore"
)

// An image file says little about the memory its pixels take: flat areas compress to almost nothing,
// and the decoders set aside room for the whole picture before they read it. So the size is worked
// out from the file's headers first, and a picture that would take too much is refused undecoded.

// maxDecodedBytes is the most memory an image's pixels may take while it is decoded, and also what
// those of all the images being processed at one time may take together. It has room for a
// 100-megapixel phone photo as a standard JPEG, for a progressive JPEG of 27 megapixels (13 with its
// colours in full detail), and for a 50-megapixel PNG (25 when it is interlaced).
const maxDecodedBytes = 200 << 20

// maxDecodedSide is the longest side an image may have, the most JPEG and GIF can hold. Scaling
// takes memory for each row, so a one-pixel strip would otherwise cost more than its pixels.
const maxDecodedSide = 1<<16 - 1

// ErrTooLarge means an image has more pixels than is safe to decode.
var ErrTooLarge = errors.New("the image has too many pixels")

// decodeMemory is shared by every image being processed. Small images run side by side and a very
// large one waits for the others; the work is all CPU, so the wait is short.
var decodeMemory = semaphore.NewWeighted(maxDecodedBytes)

// Decode decodes an image of any format this package registers, or returns ErrTooLarge. The caller
// calls done when it no longer uses the pixels, to let others start. Until then it must not decode
// another image, nor call anything here that does: the second could wait for the first for ever.
func Decode(data []byte) (img image.Image, format string, done func(), err error) {
	return decode(bytes.NewReader(data), 0)
}

// decode decodes the image r holds from its start, or returns ErrTooLarge when that would take more
// than maxDecodedBytes. extra is how many bytes a pixel the caller's own copies take until it calls
// done, which lets others start; they count as the image's.
func decode(r io.ReadSeeker, extra int64) (img image.Image, format string, done func(), err error) {
	release := func() {}
	// The files come from anyone, and some callers run where a panic would end the server: one in a
	// decoder means only that this file cannot be read.
	defer func() {
		if p := recover(); p != nil {
			release()
			img, format, done, err = nil, "", nil, fmt.Errorf("%w: the decoder failed: %v", image.ErrFormat, p)
		}
	}()
	size, alone, err := decodedBytes(r, extra)
	if err != nil {
		return nil, "", nil, err
	}
	if size > maxDecodedBytes {
		return nil, "", nil, ErrTooLarge
	}
	if alone {
		size = maxDecodedBytes
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, "", nil, err
	}
	// Without a deadline this fails only for more than the semaphore holds, which the check above rules out.
	if err := decodeMemory.Acquire(context.Background(), size); err != nil {
		return nil, "", nil, err
	}
	release = func() { decodeMemory.Release(size) }
	img, format, err = image.Decode(r)
	if err != nil {
		release()
		return nil, "", nil, err
	}
	return img, format, release, nil
}

// decodedBytes is about how much memory the decoder of r's format takes for its pixels, from the
// headers, with extra bytes added for each pixel. alone means the decoder's own tables can be as
// large whatever the size of the picture, so no other image should be decoded next to it.
func decodedBytes(r io.ReadSeeker, extra int64) (size int64, alone bool, err error) {
	cfg, format, err := image.DecodeConfig(r)
	if err != nil {
		return 0, false, err
	}
	if cfg.Width > maxDecodedSide || cfg.Height > maxDecodedSide {
		return 0, false, ErrTooLarge
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return 0, false, err
	}
	pixels := int64(cfg.Width) * int64(cfg.Height)
	defer func() { size += pixels * extra }()
	switch format {
	case "jpeg":
		perPixel, err := jpegBytesPerPixel(r)
		return int64(float64(pixels) * perPixel), false, err
	case "webp":
		return webpBytes(r)
	case "gif":
		return pixels, false, nil
	case "png":
		perPixel, err := pngBytesPerPixel(r, cfg.ColorModel)
		return pixels * perPixel, false, err
	}
	return pixels * 8, false, nil
}

// pngBytesPerPixel is what a PNG takes for each pixel. An interlaced one holds seven smaller pictures
// that add up to the whole, and each is decoded into a picture of its own before it is copied.
func pngBytesPerPixel(r io.Reader, model color.Model) (int64, error) {
	perPixel := int64(8)
	switch model {
	case color.GrayModel, color.RGBAModel, color.NRGBAModel: // grey can have a transparent shade
		perPixel = 4
	}
	if _, ok := model.(color.Palette); ok {
		perPixel = 1
	}
	var head [29]byte // the signature and the header chunk, whose last byte is the interlace method
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return 0, err
	}
	if head[28] != 0 {
		perPixel *= 2
	}
	return perPixel, nil
}

// jpegBytesPerPixel is what a JPEG takes for each pixel. Its planes are kept as they are stored; a
// progressive file also needs every coefficient, four bytes each, until its last scan is read; and
// one that holds RGB or CMYK is copied into a picture of four bytes a pixel.
func jpegBytesPerPixel(r io.Reader) (float64, error) {
	in := bufio.NewReader(r)
	if _, err := in.Discard(2); err != nil { // the start-of-image marker
		return 0, err
	}
	var perPixel float64
	copied := false
	// Segments are found the way image/jpeg finds them, to the end of the file: the one that says a
	// file holds RGB can come after its pixels.
	for {
		marker, head, err := nextJPEGSegment(in)
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, err
		}
		switch {
		case marker >= 0xC0 && marker <= 0xC2 && perPixel == 0 && len(head) >= 9: // the frame
			var rgb bool
			perPixel, rgb = jpegPlanes(head)
			copied = copied || rgb
			if marker == 0xC2 {
				perPixel *= 5
			}
		case marker == 0xEE && len(head) >= 12 && string(head[:5]) == "Adobe" && head[11] == 0:
			copied = true
		}
	}
	if perPixel == 0 {
		return 0, fmt.Errorf("%w: a JPEG with no frame", image.ErrFormat)
	}
	if copied {
		perPixel += 4
	}
	return perPixel, nil
}

// nextJPEGSegment skips to the next segment with a length and past it, returning its marker and up
// to its first 18 bytes, which is all a frame or an Adobe segment needs. At the end of the image, or
// of a file cut short, the error is io.EOF.
func nextJPEGSegment(in *bufio.Reader) (marker byte, head []byte, err error) {
	for {
		b, err := in.ReadByte()
		if err != nil {
			return 0, nil, err
		}
		if b != 0xFF {
			continue // pixels
		}
		if marker, err = in.ReadByte(); err != nil {
			return 0, nil, err
		}
		if marker == 0 {
			continue // a 0xFF in the pixels
		}
		for marker == 0xFF {
			if marker, err = in.ReadByte(); err != nil {
				return 0, nil, err
			}
		}
		if marker == 0xD9 {
			return 0, nil, io.EOF
		}
		if marker >= 0xD0 && marker <= 0xD7 {
			continue // a restart marker, which has no length
		}
		length, err := in.Peek(2)
		if err != nil {
			return 0, nil, io.EOF
		}
		size := int(binary.BigEndian.Uint16(length))
		if size < 2 {
			return 0, nil, io.EOF
		}
		segment, _ := in.Peek(min(size, 20))
		head = bytes.Clone(segment[min(2, len(segment)):])
		if _, err := in.Discard(size); err != nil {
			return 0, nil, io.EOF
		}
		return marker, head, nil
	}
}

// jpegPlanes is how many samples a frame has for each pixel, and whether it holds RGB or CMYK. Its
// colour planes are a quarter of the size in the usual 4:2:0 files; any other is taken as full size.
func jpegPlanes(frame []byte) (samples float64, copied bool) {
	components := (len(frame) - 6) / 3
	if components == 1 {
		return 1, false
	}
	if len(frame) < 15 {
		return 3, true
	}
	samples = 3
	if frame[7] == 0x22 && frame[10] == 0x11 && frame[13] == 0x11 {
		samples = 1.5
	}
	if components == 4 {
		return samples + 1, true
	}
	return samples, frame[6] == 'R' && frame[9] == 'G' && frame[12] == 'B'
}

// webpBytes is what a WebP image takes. Its frame has a size of its own, which the decoder goes by
// whatever the size in the file's header, and transparency is decoded as a second picture. The
// lossless decoder, which transparency uses too, keeps tables that a file of any size can fill.
// Transparency has the size in the file's header, and the decoder does not check that the picture has
// it too: reading the pixels of one that does not would panic, so it is refused.
func webpBytes(r io.Reader) (size int64, lossless bool, err error) {
	_, chunks, err := riff.NewReader(r)
	if err != nil {
		return 0, false, err
	}
	var alpha, alphaW, alphaH int64
	for {
		id, length, data, err := chunks.Next()
		if err != nil {
			return 0, false, err
		}
		switch string(id[:]) {
		case "VP8X":
			var head [10]byte
			if _, err := io.ReadFull(data, head[:]); err != nil {
				return 0, false, err
			}
			if head[0]&(1<<4) != 0 {
				alphaW = 1 + (int64(head[4]) | int64(head[5])<<8 | int64(head[6])<<16)
				alphaH = 1 + (int64(head[7]) | int64(head[8])<<8 | int64(head[9])<<16)
				alpha = alphaW * alphaH * 9 // two pictures of four bytes a pixel, and the result
			}
		case "VP8 ":
			frame := vp8.NewDecoder()
			frame.Init(data, int(length))
			head, err := frame.DecodeFrameHeader()
			if err != nil {
				return 0, false, err
			}
			w, h := int64(head.Width), int64(head.Height)
			if alpha > 0 && (w != alphaW || h != alphaH) {
				return 0, false, fmt.Errorf("%w: a WebP whose transparency is not the size of its picture", image.ErrFormat)
			}
			return alpha + w*h*3/2, alpha > 0, nil
		case "VP8L":
			cfg, err := vp8l.DecodeConfig(data)
			return alpha + int64(cfg.Width)*int64(cfg.Height)*8, true, err // decoded into one picture, then another
		}
	}
}
