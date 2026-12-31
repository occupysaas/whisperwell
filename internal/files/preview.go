// Adapted from Zulip: zerver/lib/thumbnail.py and zerver/views/thumbnail.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: Go's decoders, one size, made while the file is uploaded.

package files

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/markup"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
	_ "golang.org/x/image/webp" // image.Decode reads it
)

const (
	previewWidth, previewHeight = 840, 560
	// mostPNG is how large a preview can be before it becomes a JPEG. Screenshots are
	// sharper as PNG, and photos much larger.
	mostPNG = 300 << 10
)

// PreviewFormats is what programs hear about our previews.
func PreviewFormats() any {
	return []map[string]any{{"name": markup.PreviewName, "max_width": previewWidth, "max_height": previewHeight, "format": "jpg", "animated": false}}
}

// preview is a smaller copy of a picture. The size is that of the picture itself.
type preview struct {
	width, height int
	kind          string
	data          []byte
}

// picture is one that was read. Turned says how its camera was held.
type picture struct {
	image  image.Image
	kind   string
	turned int
}

var errUnreadable = errors.New("the picture can't be read")

// withPicture reads a picture and uses it. Only one is in memory at a time. The error is
// errUnreadable if it isn't a picture, or too large.
func withPicture(ctx context.Context, src io.ReadSeeker, use func(*picture) error) (err error) {
	select {
	case decoding <- struct{}{}:
		defer func() { <-decoding }()
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() {
		// A decoder that fails on a hostile picture must not end the request.
		if recover() != nil {
			err = errUnreadable
		}
		if errors.Is(err, errUnreadable) && ctx.Err() != nil {
			err = ctx.Err()
		}
	}()
	cfg, kind, err := image.DecodeConfig(src)
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxPixels/cfg.Height {
		return errUnreadable
	}
	p := &picture{kind: kind, turned: 1}
	if kind == "jpeg" {
		if _, err := src.Seek(0, io.SeekStart); err != nil {
			return errUnreadable
		}
		p.turned = orientation(src)
	}
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return errUnreadable
	}
	if p.image, _, err = image.Decode(src); err != nil {
		return errUnreadable
	}
	if kind == "gif" {
		// The first frame can be smaller than the picture.
		whole := image.NewRGBA(image.Rect(0, 0, cfg.Width, cfg.Height))
		draw.Draw(whole, p.image.Bounds(), p.image, p.image.Bounds().Min, draw.Src)
		p.image = whole
	}
	return use(p)
}

// makePreview reads a picture. It returns nil if that isn't possible: then the file is
// only a file. An error means that ctx ended.
func makePreview(ctx context.Context, src io.ReadSeeker) (*preview, error) {
	made := &preview{}
	err := withPicture(ctx, src, func(p *picture) error {
		size := p.image.Bounds().Size()
		made.width, made.height = size.X, size.Y
		most := image.Pt(previewWidth, previewHeight)
		if p.turned >= 5 {
			made.width, made.height = size.Y, size.X
			most = image.Pt(previewHeight, previewWidth)
		}
		small := turn(shrink(p.image, p.image.Bounds(), fit(size.X, size.Y, most)), p.turned)
		var b bytes.Buffer
		if p.kind != "jpeg" {
			if err := png.Encode(&b, small); err != nil {
				return err
			}
			if b.Len() <= mostPNG || !small.Opaque() {
				made.kind, made.data = "image/png", b.Bytes()
				return nil
			}
			b.Reset()
		}
		if err := jpeg.Encode(&b, small, &jpeg.Options{Quality: 85}); err != nil {
			return err
		}
		made.kind, made.data = "image/jpeg", b.Bytes()
		return nil
	})
	if errors.Is(err, errUnreadable) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return made, nil
}

// shrink makes a part of a picture smaller. Each pixel is the average of all that it
// stands for. It needs no memory besides the result, whatever the proportions. The size
// must not be larger than the part.
func shrink(src image.Image, from image.Rectangle, size image.Point) *image.RGBA {
	dst := image.NewRGBA(image.Rectangle{Max: size})
	at, fast := src.(image.RGBA64Image)
	if !fast {
		at = plain{src}
	}
	// In 64 bits, as the products can be large.
	column := func(x int) int { return from.Min.X + int(int64(x)*int64(from.Dx())/int64(size.X)) }
	row := func(y int) int { return from.Min.Y + int(int64(y)*int64(from.Dy())/int64(size.Y)) }
	for y := range size.Y {
		top, bottom := row(y), row(y+1)
		for x := range size.X {
			left, right := column(x), column(x+1)
			var r, g, b, a uint64
			for j := top; j < bottom; j++ {
				for i := left; i < right; i++ {
					c := at.RGBA64At(i, j)
					r, g, b, a = r+uint64(c.R), g+uint64(c.G), b+uint64(c.B), a+uint64(c.A)
				}
			}
			n := uint64(bottom-top) * uint64(right-left)
			dst.SetRGBA(x, y, color.RGBA{R: uint8(r / n >> 8), G: uint8(g / n >> 8), B: uint8(b / n >> 8), A: uint8(a / n >> 8)})
		}
	}
	return dst
}

// plain is a picture without a quick way to its colors, such as CMYK.
type plain struct{ image.Image }

func (p plain) RGBA64At(x, y int) color.RGBA64 {
	r, g, b, a := p.At(x, y).RGBA()
	return color.RGBA64{R: uint16(r), G: uint16(g), B: uint16(b), A: uint16(a)}
}

// fit is the largest size of these proportions in most, and never more than it was.
func fit(w, h int, most image.Point) image.Point {
	if w <= most.X && h <= most.Y {
		return image.Pt(w, h)
	}
	part := func(a, b, c int) int { return max(1, int(int64(a)*int64(b)/int64(c))) }
	if int64(w)*int64(most.Y) > int64(h)*int64(most.X) {
		return image.Pt(most.X, part(h, most.X, w))
	}
	return image.Pt(part(w, most.Y, h), most.Y)
}

// turn holds a picture as its camera was held. The numbers are those of Exif.
func turn(src *image.RGBA, how int) *image.RGBA {
	if how <= 1 || how > 8 {
		return src
	}
	w, h := src.Rect.Dx(), src.Rect.Dy()
	size := image.Pt(w, h)
	if how >= 5 {
		size = image.Pt(h, w)
	}
	dst := image.NewRGBA(image.Rectangle{Max: size})
	for y := range size.Y {
		for x := range size.X {
			from := [...]image.Point{2: {w - 1 - x, y}, 3: {w - 1 - x, h - 1 - y}, 4: {x, h - 1 - y}, 5: {y, x}, 6: {y, h - 1 - x}, 7: {w - 1 - y, h - 1 - x}, 8: {w - 1 - y, x}}[how]
			dst.SetRGBA(x, y, src.RGBAAt(from.X, from.Y))
		}
	}
	return dst
}

// orientation reads how a camera was held from the start of a JPEG, or is 1.
func orientation(src io.Reader) int {
	head := make([]byte, 4)
	if _, err := io.ReadFull(src, head[:2]); err != nil || head[0] != 0xff || head[1] != 0xd8 {
		return 1
	}
	for range 32 {
		if _, err := io.ReadFull(src, head); err != nil || head[0] != 0xff || head[1] == 0xda {
			return 1
		}
		size := int(binary.BigEndian.Uint16(head[2:])) - 2
		if size < 0 {
			return 1
		}
		part := make([]byte, size)
		if _, err := io.ReadFull(src, part); err != nil {
			return 1
		}
		if data, ok := bytes.CutPrefix(part, []byte("Exif\x00\x00")); head[1] == 0xe1 && ok {
			return exifOrientation(data)
		}
	}
	return 1
}

func exifOrientation(data []byte) int {
	if len(data) < 8 {
		return 1
	}
	var order binary.ByteOrder = binary.LittleEndian
	if string(data[:2]) == "MM" {
		order = binary.BigEndian
	}
	at := int64(order.Uint32(data[4:]))
	if at+2 > int64(len(data)) {
		return 1
	}
	entries := data[at+2:]
	for range order.Uint16(data[at:]) {
		if len(entries) < 12 {
			return 1
		}
		if order.Uint16(entries) == 0x0112 {
			if n := int(order.Uint16(entries[8:])); n >= 1 && n <= 8 {
				return n
			}
			return 1
		}
		entries = entries[12:]
	}
	return 1
}

// addPreview makes the preview of an upload that isn't finished yet, if it's a picture.
func (s *Service) addPreview(ctx context.Context, f *arrived) error {
	if !slices.Contains(images, f.kind) {
		return nil
	}
	made, err := makePreview(ctx, &File{ctx: ctx, s: s, id: f.id, Size: f.size, held: -1})
	if err != nil || made == nil {
		return err
	}
	_, err = s.DB.Exec(ctx, "INSERT INTO file_previews (file_id, width, height, mime_type, picture) VALUES ($1, $2, $3, $4, $5)", f.id, made.width, made.height, made.kind, made.data)
	return err
}

// writePreview answers with the preview of a file that the reader may open.
func (s *Service) writePreview(w http.ResponseWriter, r *http.Request, id int64) {
	var kind string
	var data []byte
	err := s.DB.QueryRow(r.Context(), "SELECT mime_type, picture FROM file_previews WHERE file_id = $1", id).Scan(&kind, &data)
	if errors.Is(err, pgx.ErrNoRows) {
		writeMissing(w, r)
		return
	}
	if err != nil {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	fileHeaders(w)
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Content-Disposition", "inline")
	w.Header().Set("ETag", fmt.Sprintf(`"p%d"`, id))
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}

func (s *Service) previewStatus(c *zulipapi.Call) (any, error) {
	ctx := c.Request.Context()
	id, err := s.lookup(ctx, c.User.ID, c.Path("realm_id_str")+"/"+c.Path("filename"))
	if errors.Is(err, ErrMissing) {
		return nil, errInvalid
	}
	if err != nil {
		return nil, err
	}
	var has bool
	if err := s.DB.QueryRow(ctx, "SELECT EXISTS (SELECT FROM file_previews WHERE file_id = $1)", id).Scan(&has); err != nil {
		return nil, err
	}
	if !has {
		return nil, errInvalid
	}
	return map[string]any{"has_thumbnail": true}, nil
}

// previewPath splits the address of a preview into that of its file and the format.
func previewPath(path string) (file string, ok bool) {
	i := strings.LastIndex(path, "/")
	return path[:max(i, 0)], i > 0 && path[i+1:] == markup.PreviewName
}
