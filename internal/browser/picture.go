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
	return paintOver(shot.Data, secrets)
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
