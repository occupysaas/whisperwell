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
	"image"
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
	xdraw "golang.org/x/image/draw"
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

// makePreview reads a picture. It returns nil if that isn't possible: then the file is
// only a file. An error means that ctx ended.
func makePreview(ctx context.Context, src io.ReadSeeker) (made *preview, err error) {
	select {
	case decoding <- struct{}{}:
		defer func() { <-decoding }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() {
		// A decoder that fails on a hostile picture must not stop the upload.
		if recover() != nil {
			made, err = nil, nil
		}
	}()
	cfg, kind, err := image.DecodeConfig(src)
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxPixels/cfg.Height {
		return nil, ctx.Err()
	}
	turned := 1
	if kind == "jpeg" {
		if _, err := src.Seek(0, io.SeekStart); err != nil {
			return nil, ctx.Err()
		}
		turned = orientation(src)
	}
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return nil, ctx.Err()
	}
	picture, _, err := image.Decode(src)
	if err != nil {
		return nil, ctx.Err()
	}
	if kind == "gif" {
		// The first frame can be smaller than the picture.
		whole := image.NewRGBA(image.Rect(0, 0, cfg.Width, cfg.Height))
		draw.Draw(whole, picture.Bounds(), picture, picture.Bounds().Min, draw.Src)
		picture = whole
	}
	made = &preview{width: cfg.Width, height: cfg.Height}
	most := image.Pt(previewWidth, previewHeight)
	if turned >= 5 {
		made.width, made.height = cfg.Height, cfg.Width
		most = image.Pt(previewHeight, previewWidth)
	}
	small := image.NewRGBA(image.Rectangle{Max: fit(cfg.Width, cfg.Height, most)})
	xdraw.BiLinear.Scale(small, small.Bounds(), picture, picture.Bounds(), xdraw.Src, nil)
	small = turn(small, turned)
	var b bytes.Buffer
	if kind != "jpeg" {
		if err := png.Encode(&b, small); err != nil {
			return nil, err
		}
		if b.Len() <= mostPNG || !small.Opaque() {
			made.kind, made.data = "image/png", b.Bytes()
			return made, nil
		}
		b.Reset()
	}
	if err := jpeg.Encode(&b, small, &jpeg.Options{Quality: 85}); err != nil {
		return nil, err
	}
	made.kind, made.data = "image/jpeg", b.Bytes()
	return made, nil
}

// fit is the largest size of these proportions in most, and never more than it was.
func fit(w, h int, most image.Point) image.Point {
	if w <= most.X && h <= most.Y {
		return image.Pt(w, h)
	}
	if w*most.Y > h*most.X {
		return image.Pt(most.X, max(1, h*most.X/w))
	}
	return image.Pt(max(1, w*most.Y/h), most.Y)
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
