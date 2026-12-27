package browser

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"math"
)

// picture is a JPEG of what the tab shows, one image pixel for each page pixel, with secrets
// painted over.
func (p *Page) picture(ctx context.Context) ([]byte, error) {
	var shot struct {
		Data []byte `json:"data"`
	}
	if err := p.call(ctx, "Page.captureScreenshot", map[string]any{"format": "jpeg", "quality": 75}, &shot); err != nil {
		return nil, err
	}
	var secrets [][4]float64
	if err := p.eval(ctx, secretRectsJS, &secrets); err != nil {
		return nil, fmt.Errorf("couldn't check the page for secrets, so no picture was taken: %w", err)
	}
	inside, err := p.framedSecrets(ctx)
	if err != nil {
		return nil, fmt.Errorf("couldn't check the page for secrets, so no picture was taken: %w", err)
	}
	return paintOver(shot.Data, append(secrets, inside...))
}

// framedSecrets is where the secrets are in frames the page's own script can't see into. A frame
// that can't be checked is painted over whole.
func (p *Page) framedSecrets(ctx context.Context) ([][4]float64, error) {
	frames, _, err := p.allFrames(ctx)
	if err != nil {
		return nil, err
	}
	var out [][4]float64
	for _, f := range frames[1:] {
		if !f.apart() && origin(f.URL) == origin(f.parent.URL) {
			continue
		}
		wait, cancel := context.WithTimeout(ctx, frameWait)
		if b, err := p.ownerBox(wait, f); err == nil && b.w >= 1 && b.h >= 1 {
			// Positions count from the outermost frame of the session the frame's element is in.
			around := f.outermost()
			if f.apart() {
				around = f.parent.outermost()
			}
			dx, dy, at := p.frameOffset(wait, around)
			if at == nil && f.apart() {
				_, at = p.apartAt(wait, f)
			}
			var secrets [][4]float64
			err := p.evalIn(wait, f, secretRectsJS, &secrets)
			switch {
			case at != nil && around.parent != nil:
				// It is inside a frame that can't be placed, which is painted over whole itself.
			case at != nil || err != nil:
				out = append(out, [4]float64{b.x + dx, b.y + dy, b.w, b.h})
			default:
				for _, r := range secrets {
					out = append(out, [4]float64{r[0] + b.x + dx, r[1] + b.y + dy, r[2], r[3]})
				}
			}
		}
		cancel()
	}
	return out, ctx.Err()
}

func paintOver(data []byte, rects [][4]float64) ([]byte, error) {
	if len(rects) == 0 {
		return data, nil
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	canvas := image.NewRGBA(img.Bounds())
	draw.Draw(canvas, canvas.Bounds(), img, img.Bounds().Min, draw.Src)
	gray := image.NewUniform(color.RGBA{R: 90, G: 90, B: 90, A: 255})
	for _, r := range rects {
		box := image.Rect(int(math.Floor(r[0])), int(math.Floor(r[1])), int(math.Ceil(r[0]+r[2])), int(math.Ceil(r[1]+r[3])))
		draw.Draw(canvas, box.Intersect(canvas.Bounds()), gray, image.Point{}, draw.Src)
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, canvas, &jpeg.Options{Quality: 75}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
