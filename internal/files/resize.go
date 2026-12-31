package files

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	_ "image/jpeg"
	"image/png"

	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

const emojiSize = 64
const maxPixels = 40_000_000

var decoding = make(chan struct{}, 1)

func resizeEmoji(ctx context.Context, data []byte) (picture, still []byte, err error) {
	invalid := zulipapi.Fail("Invalid image format")
	select {
	case decoding <- struct{}{}:
		defer func() { <-decoding }()
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || kind == "webp" {
		return nil, nil, invalid
	}
	if _, ok := readable(bytes.NewReader(data), cfg, kind); !ok {
		return nil, nil, invalid
	}
	var src image.Image
	if kind == "gif" {
		if !boundedGIF(data, cfg.Width*cfg.Height) {
			return nil, nil, invalid
		}
		g, err := gif.DecodeAll(bytes.NewReader(data))
		if err != nil {
			return nil, nil, invalid
		}
		if g.Image[0].Bounds().Empty() {
			return nil, nil, invalid
		}
		if len(g.Image) > 1 {
			return resizeGIF(g)
		}
		src = g.Image[0]
	} else {
		src, _, err = image.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, nil, invalid
		}
	}
	// Crop the middle square.
	dst := image.NewRGBA(image.Rect(0, 0, emojiSize, emojiSize))
	side := min(cfg.Width, cfg.Height)
	for y := range emojiSize {
		for x := range emojiSize {
			dst.Set(x, y, average(src, image.Pt((cfg.Width-side)/2, (cfg.Height-side)/2), side, x, y))
		}
	}
	var b bytes.Buffer
	err = png.Encode(&b, dst)
	return b.Bytes(), nil, err
}

// average is the color of the part of src that becomes one pixel, from at most
// 8 by 8 of its pixels.
func average(src image.Image, from image.Point, side, x, y int) color.Color {
	const most = 8
	var r, g, b, a uint32
	for j := range most {
		for i := range most {
			// At is relative to the picture's own corner.
			at := src.Bounds().Min.Add(from).Add(image.Pt((x*most+i)*side/(emojiSize*most), (y*most+j)*side/(emojiSize*most)))
			pr, pg, pb, pa := src.At(at.X, at.Y).RGBA()
			r, g, b, a = r+pr, g+pg, b+pb, a+pa
		}
	}
	const n = most * most
	return color.RGBA64{R: uint16(r / n), G: uint16(g / n), B: uint16(b / n), A: uint16(a / n)}
}

// DecodeAll keeps every frame. Walk the blocks first, counting each frame
// at the size of the full canvas, including frames with their own palette.
func boundedGIF(data []byte, pixels int) bool {
	if len(data) < 13 {
		return false
	}
	palette := func(flags byte) int {
		if flags&128 == 0 {
			return 0
		}
		return 6 << int(flags&7)
	}
	frames := 0
	for i := 13 + palette(data[10]); i < len(data); {
		switch data[i] {
		case 0x3b:
			return frames > 0
		case 0x21:
			if len(data)-i < 3 {
				return false
			}
			// Fixed headers must agree with the decoder about where blocks begin.
			switch data[i+1] {
			case 0xf9:
				if data[i+2] != 4 {
					return false
				}
			case 0x01:
				if data[i+2] != 12 {
					return false
				}
			case 0xff:
				if data[i+2] != 11 {
					return false
				}
			case 0xfe: // comment
			default:
				return false
			}
			i += 2
		case 0x2c:
			frames++
			if frames > 512 || frames > maxPixels/pixels || len(data)-i < 11 {
				return false
			}
			i += 11 + palette(data[i+9]) // descriptor, local palette and code size
		default:
			return false
		}
		for {
			if i >= len(data) {
				return false
			}
			n := int(data[i])
			i += 1 + n
			if n == 0 {
				break
			}
		}
	}
	return false
}

// Scale each frame's rectangle with the canvas. Keep its palette, timing
// and disposal method, so a partial frame still overlays the previous one.
func resizeGIF(g *gif.GIF) ([]byte, []byte, error) {
	w, h := g.Config.Width, g.Config.Height
	side := max(w, h)
	scale := func(n int) int { return n * emojiSize / side }
	offset := image.Pt((emojiSize-scale(w))/2, (emojiSize-scale(h))/2)
	for i, frame := range g.Image {
		r := frame.Bounds()
		if r.Empty() {
			return nil, nil, zulipapi.Fail("Invalid image format")
		}
		x, y := min(emojiSize-1, scale(r.Min.X)), min(emojiSize-1, scale(r.Min.Y))
		rect := image.Rect(x, y, max(x+1, scale(r.Max.X)), max(y+1, scale(r.Max.Y))).Add(offset)
		dst := image.NewPaletted(rect, frame.Palette)
		for p := range rect.Dy() {
			for q := range rect.Dx() {
				dst.SetColorIndex(rect.Min.X+q, rect.Min.Y+p, frame.ColorIndexAt(r.Min.X+q*r.Dx()/rect.Dx(), r.Min.Y+p*r.Dy()/rect.Dy()))
			}
		}
		g.Image[i] = dst
	}
	g.Config.Width, g.Config.Height = emojiSize, emojiSize
	var b, still bytes.Buffer
	if err := gif.EncodeAll(&b, g); err != nil || b.Len() > 128<<10 {
		return nil, nil, zulipapi.Fail("Animated emoji is too large.")
	}
	first := image.NewRGBA(image.Rect(0, 0, emojiSize, emojiSize))
	draw.Draw(first, g.Image[0].Bounds(), g.Image[0], g.Image[0].Bounds().Min, draw.Src)
	err := png.Encode(&still, first)
	return b.Bytes(), still.Bytes(), err
}
