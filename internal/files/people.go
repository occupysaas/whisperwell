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
	"github.com/occupysaas/whisperwell/internal/auth"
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

// PersonPicture is a picture of a person or bot in its two sizes.
type PersonPicture struct{ small, medium []byte }

// ReadPicture makes a picture from the one file of a request. Without a file the error is
// zulipapi.ErrNoFile, and with more zulipapi.ErrTwoFiles.
func (s *Service) ReadPicture(c *zulipapi.Call) (*PersonPicture, error) {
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
	if err != nil {
		return nil, err
	}
	if !slices.Contains(images, kind) {
		return nil, errFormat
	}
	small, medium, err := personPicture(c.Request.Context(), data)
	if err != nil {
		return nil, err
	}
	return &PersonPicture{small, medium}, nil
}

// SavePicture gives someone a picture, and returns its name. Programs hear of it, unless
// the account is new: then they hear of that.
func SavePicture(ctx context.Context, tx pgx.Tx, person int64, p *PersonPicture, isNew bool) (*string, error) {
	random := make([]byte, 20)
	if _, err := rand.Read(random); err != nil {
		return nil, err
	}
	name := hex.EncodeToString(random)
	_, err := tx.Exec(ctx, `INSERT INTO user_pictures (user_id, name, small, medium) VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id) DO UPDATE SET name = excluded.name, small = excluded.small, medium = excluded.medium`, person, name, p.small, p.medium)
	if err == nil && !isNew {
		err = pictureChanged(ctx, tx, person)
	}
	return &name, err
}

func (s *Service) uploadPicture(c *zulipapi.Call) (any, error) {
	p, err := s.ReadPicture(c)
	if errors.Is(err, zulipapi.ErrNoFile) || errors.Is(err, zulipapi.ErrTwoFiles) {
		return nil, zulipapi.Fail("You must upload exactly one avatar.")
	}
	if err != nil {
		return nil, err
	}
	ctx := c.Request.Context()
	var name *string
	// Reading a picture takes a while, so this asks again whether the person may still sign in.
	err = s.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
		var err error
		name, err = SavePicture(ctx, tx, u.ID, p, false)
		return err
	})
	return map[string]any{"avatar_url": people.Picture(c.User.ID, name, false)}, err
}

func (s *Service) removePicture(c *zulipapi.Call) (any, error) {
	ctx := c.Request.Context()
	err := s.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
		done, err := tx.Exec(ctx, "DELETE FROM user_pictures WHERE user_id = $1", u.ID)
		if err != nil || done.RowsAffected() == 0 {
			return err
		}
		return pictureChanged(ctx, tx, u.ID)
	})
	return map[string]any{"avatar_url": people.Picture(c.User.ID, nil, false)}, err
}

// pictureChanged tells programs that someone has another picture, or none.
func pictureChanged(ctx context.Context, tx pgx.Tx, person int64) error {
	if _, err := tx.Exec(ctx, "UPDATE users SET picture_version = picture_version + 1 WHERE user_id = $1", person); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "SELECT tell_everyone('realm_user', 'update', $1, 'avatar')", person)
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
