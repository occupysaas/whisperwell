package files

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"
)

func encoded(t testing.TB, kind string, m image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	var err error
	switch kind {
	case "png":
		err = png.Encode(&b, m)
	case "jpeg":
		err = jpeg.Encode(&b, m, nil)
	case "gif":
		err = gif.Encode(&b, m, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// held is a JPEG that says how its camera was held.
func held(t testing.TB, m image.Image, how byte) []byte {
	data := encoded(t, "jpeg", m)
	exif := "\xff\xe1\x00\x22Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00" + string(how) + "\x00\x00\x00\x00\x00\x00"
	return append(append([]byte("\xff\xd8"), exif...), data[2:]...)
}

func TestPreviewSizes(t *testing.T) {
	noise := image.NewRGBA(image.Rect(0, 0, 1200, 900))
	for i := range noise.Pix {
		noise.Pix[i] = byte(rand.Uint32()) | byte(i%4/3*255)
	}
	glass := image.NewNRGBA(image.Rect(0, 0, 900, 300))
	const webp = "UklGRiQAAABXRUJQVlA4IBgAAAAwAQCdASoBAAEAAwA0JaQAA3AA/vuUAAA="
	small, err := base64.StdEncoding.DecodeString(webp)
	if err != nil {
		t.Fatal(err)
	}
	for name, one := range map[string]struct {
		data           []byte
		w, h, toW, toH int
		kind           string
	}{
		"small":      {encoded(t, "png", image.NewRGBA(image.Rect(0, 0, 30, 20))), 30, 20, 30, 20, "image/png"},
		"screenshot": {encoded(t, "png", image.NewGray(image.Rect(0, 0, 1680, 560))), 1680, 560, 840, 280, "image/png"},
		"noise":      {encoded(t, "png", noise), 1200, 900, 746, 560, "image/jpeg"},
		"glass":      {encoded(t, "png", glass), 900, 300, 840, 280, "image/png"},
		"photo":      {encoded(t, "jpeg", noise), 1200, 900, 746, 560, "image/jpeg"},
		"upright":    {held(t, noise, 6), 900, 1200, 420, 560, "image/jpeg"},
		"line":       {encoded(t, "png", image.NewGray(image.Rect(0, 0, 9000, 1))), 9000, 1, 840, 1, "image/png"},
		"gif":        {encoded(t, "gif", image.NewPaletted(image.Rect(0, 0, 10, 10), color.Palette{color.Black, color.White})), 10, 10, 10, 10, "image/png"},
		"webp":       {small, 1, 1, 1, 1, "image/png"},
	} {
		made, err := makePreview(t.Context(), bytes.NewReader(one.data))
		if err != nil || made == nil {
			t.Errorf("%s: no preview, %v", name, err)
			continue
		}
		got, err := decodeConfig(made.data)
		if err != nil || made.width != one.w || made.height != one.h || made.kind != one.kind || got.Width != one.toW || got.Height != one.toH {
			t.Errorf("%s: %dx%d %s, preview %dx%d, %v", name, made.width, made.height, made.kind, got.Width, got.Height, err)
		}
	}
}

func decodeConfig(data []byte) (image.Config, error) {
	c, _, err := image.DecodeConfig(bytes.NewReader(data))
	return c, err
}

// A picture whose left top is red stands the same way, however the camera was held.
func TestOrientation(t *testing.T) {
	want := image.NewRGBA(image.Rect(0, 0, 80, 40))
	for y := range 40 {
		for x := range 80 {
			c := color.RGBA{0, 0, 255, 255}
			if x < 40 && y < 20 {
				c = color.RGBA{255, 0, 0, 255}
			}
			want.SetRGBA(x, y, c)
		}
	}
	back := [...]int{0, 1, 2, 3, 4, 5, 8, 7, 6}
	for how := 1; how <= 8; how++ {
		made, err := makePreview(t.Context(), bytes.NewReader(held(t, turn(want, back[how]), byte(how))))
		if err != nil || made == nil || made.width != 80 || made.height != 40 {
			t.Fatalf("%d: %+v %v", how, made, err)
		}
		got, _, err := image.Decode(bytes.NewReader(made.data))
		if err != nil {
			t.Fatal(err)
		}
		for _, at := range []image.Point{{20, 10}, {60, 10}, {20, 30}, {60, 30}} {
			r, _, b, _ := got.At(at.X, at.Y).RGBA()
			if red := at.X < 40 && at.Y < 20; red != (r > b) {
				t.Errorf("held %d: %v is wrong", how, at)
			}
		}
	}
}

// The smallest files with the most pixels need little memory besides the picture.
func TestThinPictures(t *testing.T) {
	for _, size := range []image.Point{{1, 40_000_000}, {40_000_000, 1}, {6300, 6300}} {
		data := encoded(t, "png", image.NewGray(image.Rectangle{Max: size}))
		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		made, err := makePreview(t.Context(), bytes.NewReader(data))
		runtime.ReadMemStats(&after)
		if err != nil || made == nil || made.width != size.X {
			t.Errorf("%v: %v %v", size, made, err)
		}
		if used := (after.TotalAlloc - before.TotalAlloc) >> 20; used > 200 {
			t.Errorf("%v: %d MiB", size, used)
		}
	}
}

// What a picture needs is known before it's read. Few bytes can stand for a gigabyte.
func TestReadable(t *testing.T) {
	size := func(w, h int) image.Rectangle { return image.Rect(0, 0, w, h) }
	for name, tt := range map[string]struct {
		data []byte
		ok   bool
	}{
		"a line in 16 bits":  {encoded(t, "png", image.NewNRGBA64(size(20_000_000, 1))), false},
		"a square in 8 bits": {encoded(t, "png", image.NewRGBA(size(6300, 6300))), true},
		"a large JPEG":       {encoded(t, "jpeg", image.NewYCbCr(size(6300, 6300), image.YCbCrSubsampleRatio420)), true},
	} {
		made, err := makePreview(t.Context(), bytes.NewReader(tt.data))
		if err != nil || (made != nil) != tt.ok {
			t.Errorf("%s: %v %v", name, made != nil, err)
		}
	}
	// The start of a progressive JPEG with three full parts, and with one in four of the colors.
	for sampling, ok := range map[byte]bool{0x11: false, 0x22: true} {
		head := []byte{0xff, 0xd8, 0xff, 0xc2, 0, 17, 8, 0x18, 0x9c, 0x18, 0x9c, 3, 1, sampling, 0, 2, 0x11, 0, 3, 0x11, 0}
		cfg := image.Config{Width: 6300, Height: 6300, ColorModel: color.YCbCrModel}
		if _, got := readable(bytes.NewReader(head), cfg, "jpeg"); got != ok {
			t.Errorf("sampling %x: %v", sampling, got)
		}
	}
}

// No pixel is left out, however regular the picture is.
func TestShrinkAveragesAll(t *testing.T) {
	stripes := image.NewGray(image.Rect(0, 0, 13_440, 1))
	for x := 1; x < 13_440; x += 2 {
		stripes.SetGray(x, 0, color.Gray{Y: 255})
	}
	small := shrink(stripes, stripes.Bounds(), image.Pt(840, 1))
	for x := range 840 {
		if got := small.RGBAAt(x, 0); got.R != 127 || got.A != 255 {
			t.Fatalf("%d: %v", x, got)
		}
	}
}

func TestNoPreview(t *testing.T) {
	good := encoded(t, "png", image.NewRGBA(image.Rect(0, 0, 30, 20)))
	huge := bytes.Clone(good)
	copy(huge[16:24], []byte{0, 1, 0, 0, 0, 1, 0, 0})
	for name, data := range map[string][]byte{"cut off": good[:len(good)/2], "huge": huge, "text": []byte("hello"), "empty": nil, "a header": []byte("\x89PNG\r\n\x1a\n")} {
		if made, err := makePreview(t.Context(), bytes.NewReader(data)); made != nil || err != nil {
			t.Errorf("%s: %v %v", name, made, err)
		}
	}
	for _, exif := range []string{"", "\xff\xd8", "\xff\xd8\xff\xe1\x00\x01", "\xff\xd8\xff\xe1\x00\x10Exif\x00\x00II\x2a\x00\xff\xff\xff\xff", "\xff\xd8\xff\xe1\x00\x12Exif\x00\x00II\x2a\x00\x08\x00\x00\x00\xff\xff"} {
		h := jpegHead{turned: 1}
		if h.read(strings.NewReader(exif), 1); h.turned != 1 {
			t.Errorf("%q: %d", exif, h.turned)
		}
	}
}

func FuzzPreview(f *testing.F) {
	for _, kind := range []string{"png", "jpeg", "gif"} {
		f.Add(encoded(f, kind, image.NewRGBA(image.Rect(0, 0, 3, 2))))
	}
	f.Add(held(f, image.NewRGBA(image.Rect(0, 0, 3, 2)), 6))
	f.Fuzz(func(t *testing.T, data []byte) {
		if c, err := decodeConfig(data); err == nil && c.Width*c.Height > 1_000_000 {
			return
		}
		if made, err := makePreview(t.Context(), bytes.NewReader(data)); err != nil || made != nil && len(made.data) == 0 {
			t.Fatal(made, err)
		}
	})
}
