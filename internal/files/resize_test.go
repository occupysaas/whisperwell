package files

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"testing"
)

func TestEmojiImages(t *testing.T) {
	frame := image.NewPaletted(image.Rect(0, 0, 128, 80), color.Palette{color.Black, color.White})
	g := gif.GIF{Image: []*image.Paletted{frame, frame}, Delay: []int{3, 4}}
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, &g); err != nil {
		t.Fatal(err)
	}
	data, still, err := resizeEmoji(t.Context(), b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	got, err := gif.DecodeAll(bytes.NewReader(data))
	if err != nil || len(got.Image) != 2 || got.Delay[1] != 4 || got.Config.Width != 64 || got.Config.Height != 64 {
		t.Fatalf("animation: %v, %v", got, err)
	}
	if _, err := png.Decode(bytes.NewReader(still)); err != nil {
		t.Fatal(err)
	}
	bad := bytes.Clone(b.Bytes())
	copy(bad[6:10], []byte{255, 255, 255, 255})
	for _, src := range [][]byte{bad, b.Bytes()[:b.Len()-1], []byte("<svg/>")} {
		if _, _, err := resizeEmoji(t.Context(), src); err == nil {
			t.Fatal("accepted bad image")
		}
	}
	for len(g.Image) < 600 {
		g.Image = append(g.Image, frame)
		g.Delay = append(g.Delay, 1)
	}
	b.Reset()
	if err := gif.EncodeAll(&b, &g); err != nil {
		t.Fatal(err)
	}
	if _, _, err := resizeEmoji(t.Context(), b.Bytes()); err == nil {
		t.Fatal("accepted too many frames")
	}
}

func FuzzEmojiImage(f *testing.F) {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		f.Fatal(err)
	}
	f.Add(b.Bytes())
	f.Add([]byte("GIF89a"))
	f.Fuzz(func(t *testing.T, data []byte) { _, _, _ = resizeEmoji(t.Context(), data) })
}
