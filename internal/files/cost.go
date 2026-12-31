package files

import (
	"encoding/binary"
	"image"
	"image/color"
	"io"
)

// mostMemory is what reading one picture may take. One is read at a time.
const mostMemory = 320 << 20

// readable says whether a picture is small enough to be read, and how its camera was held.
// It reads only the start of the file.
func readable(src io.ReadSeeker, cfg image.Config, kind string) (turned int, ok bool) {
	turned = 1
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxPixels/cfg.Height {
		return turned, false
	}
	pixels := int64(cfg.Width) * int64(cfg.Height)
	var memory int64
	switch kind {
	case "jpeg":
		// Not knowing means the most: progressive, and four full parts.
		h := jpegHead{turned: 1, progressive: true, parts: 4, samples: 4 * pixels}
		if _, err := src.Seek(0, io.SeekStart); err != nil {
			return turned, false
		}
		h.read(src, pixels)
		turned, memory = h.turned, h.samples
		if h.progressive {
			memory += 4 * h.samples // all coefficients are kept until the end
		}
		if h.parts == 4 {
			memory += 4 * pixels
		}
	case "png":
		size := int64(4)
		switch cfg.ColorModel {
		case color.GrayModel:
			size = 1
		case color.Gray16Model:
			size = 2
		case color.RGBA64Model, color.NRGBA64Model:
			size = 8
		}
		if _, paletted := cfg.ColorModel.(color.Palette); paletted {
			size = 1
		}
		memory = size * (pixels + 2*int64(cfg.Width)) // two lines are kept besides
		interlaced := make([]byte, 1)
		if _, err := src.Seek(28, io.SeekStart); err != nil {
			return turned, false
		}
		if _, err := io.ReadFull(src, interlaced); err != nil {
			return turned, false
		}
		if interlaced[0] != 0 {
			memory += size * pixels / 2 // the largest of the passes
		}
	case "gif":
		memory = 5 * pixels
	default:
		memory = 8 * pixels
	}
	return turned, memory <= mostMemory
}

// jpegHead is what the start of a JPEG says.
type jpegHead struct {
	turned      int
	progressive bool
	parts       int
	samples     int64 // in all parts, some of which can have fewer than the picture has pixels
}

func (h *jpegHead) read(src io.Reader, pixels int64) {
	head := make([]byte, 4)
	if _, err := io.ReadFull(src, head[:2]); err != nil || head[0] != 0xff || head[1] != 0xd8 {
		return
	}
	for range 300 { // a color profile alone can have 255 pieces
		if _, err := io.ReadFull(src, head); err != nil || head[0] != 0xff || head[1] == 0xda {
			return
		}
		size := int(binary.BigEndian.Uint16(head[2:])) - 2
		if size < 0 {
			return
		}
		part := make([]byte, size)
		if _, err := io.ReadFull(src, part); err != nil {
			return
		}
		switch {
		case head[1] == 0xe1 && size > 6 && string(part[:6]) == "Exif\x00\x00" && h.turned == 1:
			h.turned = exifOrientation(part[6:])
		case head[1] >= 0xc0 && head[1] <= 0xc2:
			if size < 6 || size != 6+3*int(part[5]) || part[5] == 0 {
				return
			}
			var most, all int64
			for i := 7; i < size; i += 3 {
				n := int64(part[i]>>4) * int64(part[i]&15)
				most, all = max(most, n), all+n
			}
			if most == 0 {
				return
			}
			h.progressive, h.parts, h.samples = head[1] == 0xc2, int(part[5]), (pixels*all+most-1)/most
			return
		}
	}
}
