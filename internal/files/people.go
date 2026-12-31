// Adapted from Zulip: zerver/views/user_settings.py, zerver/lib/avatar.py and
// zerver/lib/thumbnail.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: Go and PostgreSQL. No Gravatar: the server draws a picture for
// whoever has none.

package files

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/people"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
	xdraw "golang.org/x/image/draw"
)

// PersonMiB is the largest file for a picture of a person or an emoji.
const PersonMiB = 5

const personSize, personMedium = 100, 500

var (
	errPicture = &zulipapi.Error{Code: "BAD_IMAGE", Message: "Could not decode image; did you upload an image file?"}
	errFormat  = &zulipapi.Error{Code: "BAD_IMAGE", Message: "Invalid image format"}
)

// personPicture makes the two sizes, from the middle of a picture.
func personPicture(ctx context.Context, data []byte) (small, medium []byte, err error) {
	err = withPicture(ctx, bytes.NewReader(data), func(p *picture) error {
		size := p.image.Bounds().Size()
		side := min(size.X, size.Y)
		from := image.Rect(0, 0, side, side).Add(p.image.Bounds().Min).Add(image.Pt((size.X-side)/2, (size.Y-side)/2))
		most := min(side, personMedium)
		large := turn(shrink(p.image, from, image.Pt(most, most)), p.turned)
		if most < personMedium {
			larger := image.NewRGBA(image.Rect(0, 0, personMedium, personMedium))
			xdraw.BiLinear.Scale(larger, larger.Bounds(), large, large.Bounds(), xdraw.Src, nil)
			large = larger
		}
		little := shrink(large, large.Bounds(), image.Pt(personSize, personSize))
		var a, b bytes.Buffer
		if err := errors.Join(png.Encode(&a, little), png.Encode(&b, large)); err != nil {
			return err
		}
		small, medium = a.Bytes(), b.Bytes()
		return nil
	})
	if errors.Is(err, errUnreadable) {
		err = errPicture
	}
	return small, medium, err
}

func (s *Service) uploadPicture(c *zulipapi.Call) (any, error) {
	ctx := c.Request.Context()
	// It's in memory while it waits for others, so everyone has one at a time.
	if _, busy := s.choosing.LoadOrStore(c.User.ID, true); busy {
		return nil, zulipapi.Fail("Another picture of yours is still being uploaded.")
	}
	defer s.choosing.Delete(c.User.ID)
	var data []byte
	var kind string
	err := c.ReadFile(func(_, declared string, body io.Reader) error {
		kind = declared
		var err error
		if data, err = io.ReadAll(io.LimitReader(body, PersonMiB<<20+1)); err != nil {
			return errPicture
		}
		if len(data) > PersonMiB<<20 {
			return zulipapi.Fail("Uploaded file is larger than the allowed limit of " + strconv.Itoa(PersonMiB) + " MiB")
		}
		return nil
	})
	if errors.Is(err, zulipapi.ErrNoFile) || errors.Is(err, zulipapi.ErrTwoFiles) {
		return nil, zulipapi.Fail("You must upload exactly one avatar.")
	}
	if err != nil {
		return nil, err
	}
	if !slices.Contains(images, kind) {
		return nil, errFormat
	}
	small, medium, err := personPicture(ctx, data)
	if err != nil {
		return nil, err
	}
	random := make([]byte, 20)
	if _, err := rand.Read(random); err != nil {
		return nil, err
	}
	name := hex.EncodeToString(random)
	err = s.changePicture(ctx, c.User.ID, func(tx pgx.Tx) (bool, error) {
		_, err := tx.Exec(ctx, `INSERT INTO user_pictures (user_id, name, small, medium) VALUES ($1, $2, $3, $4)
			ON CONFLICT (user_id) DO UPDATE SET name = excluded.name, small = excluded.small, medium = excluded.medium`, c.User.ID, name, small, medium)
		return true, err
	})
	return map[string]any{"avatar_url": people.Picture(c.User.ID, &name, false)}, err
}

func (s *Service) removePicture(c *zulipapi.Call) (any, error) {
	ctx := c.Request.Context()
	err := s.changePicture(ctx, c.User.ID, func(tx pgx.Tx) (bool, error) {
		done, err := tx.Exec(ctx, "DELETE FROM user_pictures WHERE user_id = $1", c.User.ID)
		return done.RowsAffected() > 0, err
	})
	return map[string]any{"avatar_url": people.Picture(c.User.ID, nil, false)}, err
}

// changePicture tells programs about a change, if there was one.
func (s *Service) changePicture(ctx context.Context, user int64, change func(pgx.Tx) (bool, error)) error {
	err := s.tx(ctx, func(tx pgx.Tx) error {
		// One change at a time, so that the last picture is also the last event.
		if _, err := tx.Exec(ctx, "SELECT FROM users WHERE user_id = $1 FOR NO KEY UPDATE", user); err != nil {
			return err
		}
		changed, err := change(tx)
		if err != nil || !changed {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE users SET picture_version = picture_version + 1 WHERE user_id = $1", user); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "SELECT tell_everyone('realm_user', 'update', $1, 'avatar')", user)
		return err
	})
	if err == nil && s.Saved != nil {
		s.Saved()
	}
	return err
}

// personPictureAt answers for whoever has the address, as apps and emails show pictures
// without signing in.
func (s *Service) personPictureAt(w http.ResponseWriter, r *http.Request) {
	m := people.PictureName.FindStringSubmatch(r.PathValue("name"))
	if m == nil {
		writeMissing(w, r)
		return
	}
	var data []byte
	if m[1] != "" {
		id, _ := strconv.ParseInt(m[1], 10, 64)
		var b bytes.Buffer
		if err := png.Encode(&b, people.Drawn(id, m[3] != "")); err != nil {
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		data = b.Bytes()
	} else {
		if s.DB == nil {
			writeMissing(w, r)
			return
		}
		column := "small"
		if m[3] != "" {
			column = "medium"
		}
		err := s.DB.QueryRow(r.Context(), "SELECT "+column+" FROM user_pictures WHERE name = $1", m[2]).Scan(&data)
		if errors.Is(err, pgx.ErrNoRows) {
			writeMissing(w, r)
			return
		}
		if err != nil {
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
	}
	fileHeaders(w)
	h := w.Header()
	h.Set("Content-Type", "image/png")
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
	// Another picture has another address.
	h.Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}
