// Adapted from Zulip: zerver/views/upload.py and zerver/lib/mime_types.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. A browser opens a file with its session
// cookie. PDF, HTML, SVG and pictures other than PNG, JPEG, GIF and WebP are downloaded.

package files

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

// inlineTypes are shown in the browser. Everything else is downloaded.
var inlineTypes = map[string]bool{
	"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true,
	"audio/aac": true, "audio/flac": true, "audio/mp4": true, "audio/mpeg": true,
	"audio/vnd.wave": true, "audio/wav": true, "audio/webm": true, "audio/x-wav": true,
	"video/mp4": true, "video/webm": true, "video/quicktime": true,
	"text/plain": true,
}

const missingPage = "<!DOCTYPE html>\n<title>Not found</title>\n<p>This file does not exist or has been deleted.</p>\n"

// Routes serves files to browsers. These addresses are outside /api and /json, so
// the session cookie is what signs the person in. GET and HEAD change nothing.
func (s *Service) Routes(mux *http.ServeMux) {
	serve := func(download, preview bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { s.serve(w, r, download, preview) }
	}
	// GET also answers HEAD. A separate HEAD pattern conflicts with a more specific
	// GET path, because it matches fewer methods and a wider path.
	mux.HandleFunc("GET /user_avatars/1/emoji/images/{name}", s.emojiPicture)
	mux.HandleFunc("GET /user_avatars/1/{name}", s.personPictureAt)
	mux.HandleFunc("GET /user_uploads/download/{path...}", serve(true, false))
	mux.HandleFunc("GET /user_uploads/temporary/{token}/{name}", s.withToken)
	mux.HandleFunc("GET /user_uploads/thumbnail/{path...}", serve(false, true))
	mux.HandleFunc("GET /user_uploads/{path...}", serve(false, false))
}

func (s *Service) serve(w http.ResponseWriter, r *http.Request, download, preview bool) {
	if s.DB == nil {
		writeMissing(w, r)
		return
	}
	var person int64
	if s.Auth != nil {
		user, ok, err := s.Auth.SessionUser(r)
		if err != nil {
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if ok {
			person = user.ID
		}
	}
	path := r.PathValue("path")
	if preview {
		file, ok := previewPath(path)
		if !ok {
			writeMissing(w, r)
			return
		}
		path = file
	}
	id, err := s.lookup(r.Context(), person, path)
	if err != nil && !errors.Is(err, ErrMissing) {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	if err != nil {
		writeMissing(w, r)
		return
	}
	if preview {
		s.writePreview(w, r, id)
		return
	}
	f, err := s.Open(r.Context(), id)
	if errors.Is(err, ErrMissing) {
		writeMissing(w, r)
		return
	}
	if err != nil {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	writeFile(w, r, f, download)
}

// Download sends a file that isn't in a message. The caller has checked who asks.
func (s *Service) Download(w http.ResponseWriter, r *http.Request, id int64) error {
	f, err := s.Open(r.Context(), id)
	if err == nil {
		writeFile(w, r, f, true)
	}
	return err
}

func fileHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	// A browser may keep it, and asks each time whether the reader still may see it.
	h.Set("Cache-Control", "private, no-cache")
}

func writeMissing(w http.ResponseWriter, r *http.Request) {
	fileHeaders(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, missingPage)
	}
}

func writeFile(w http.ResponseWriter, r *http.Request, f *File, download bool) {
	fileHeaders(w)
	kind, _, _ := strings.Cut(f.Type, ";")
	if kind == "" {
		kind = "application/octet-stream"
	}
	w.Header().Set("Content-Type", kind)
	disp := "attachment"
	if !download && inlineTypes[kind] {
		disp = "inline"
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": f.Name}))
	w.Header().Set("ETag", fmt.Sprintf(`"f%d"`, f.id))
	// An empty name and the zero time keep the type and leave out Last-Modified.
	http.ServeContent(w, r, "", time.Time{}, f)
}

func (s *Service) temporaryURL(c *zulipapi.Call) (any, error) {
	path := normalizePath(c.Path("realm_id_str") + "/" + c.Path("filename"))
	address, err := s.issue(c.Request.Context(), c.User.ID, path)
	if errors.Is(err, ErrMissing) {
		return nil, &zulipapi.Error{Status: http.StatusNotFound, Code: "BAD_REQUEST", Message: "File not found"}
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"url": address}, nil
}

// issue makes a temporary address. Access is asked now, and again when it's used.
func (s *Service) issue(ctx context.Context, person int64, path string) (string, error) {
	id, err := s.lookup(ctx, person, path)
	if err != nil {
		return "", err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	_, err = s.DB.Exec(ctx, `INSERT INTO file_links (token_hash, file_id, user_id, expires_at)
		VALUES ($1, $2, $3, now() + interval '`+linkLife+`')`, sum[:], id, person)
	if err != nil {
		return "", err
	}
	name := path[strings.LastIndex(path, "/")+1:]
	token := base64.RawURLEncoding.EncodeToString(raw)
	return "/user_uploads/temporary/" + url.PathEscape(token) + "/" + url.PathEscape(name), nil
}

// withToken opens a file for whoever holds a temporary address. Every failure is
// the same, and the row stays until SweepUnused. Access is asked again for the
// person the address was made for, so deactivating them works at once.
func (s *Service) withToken(w http.ResponseWriter, r *http.Request) {
	fail := func() { invalidToken(w, r) }
	if s.DB == nil {
		fail()
		return
	}
	raw, err := base64.RawURLEncoding.DecodeString(r.PathValue("token"))
	if err != nil || len(raw) != 32 {
		fail()
		return
	}
	sum := sha256.Sum256(raw)
	var id, person int64
	var name string
	var live bool
	err = s.DB.QueryRow(r.Context(), `SELECT l.file_id, l.user_id, f.path, l.expires_at > now()
		FROM file_links l JOIN files f ON f.id = l.file_id
		WHERE l.token_hash = $1 AND f.path IS NOT NULL AND f.created_at IS NOT NULL`, sum[:]).Scan(&id, &person, &name, &live)
	if err != nil || !live || name[strings.LastIndex(name, "/")+1:] != r.PathValue("name") {
		fail()
		return
	}
	if _, err := s.lookup(r.Context(), person, name); err != nil {
		fail()
		return
	}
	f, err := s.Open(r.Context(), id)
	if err != nil {
		fail()
		return
	}
	writeFile(w, r, f, false)
}

func invalidToken(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	zulipapi.WriteError(w, r, zulipapi.Fail("Invalid token"))
}

func (s *Service) remove(c *zulipapi.Call) (any, error) {
	ctx := c.Request.Context()
	id := c.ID("attachment_id")
	err := s.tx(ctx, func(tx pgx.Tx) error {
		var owner int64
		err := tx.QueryRow(ctx, `SELECT uploaded_by FROM files
			WHERE id = $1 AND uploaded_by = $2 AND path IS NOT NULL AND created_at IS NOT NULL
			FOR UPDATE`, id, c.User.ID).Scan(&owner)
		if errors.Is(err, pgx.ErrNoRows) {
			return errInvalid
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM files WHERE id = $1", id); err != nil {
			return err
		}
		return noteFile(ctx, tx, "remove", id, owner)
	})
	if err != nil {
		return nil, err
	}
	if s.Saved != nil {
		s.Saved()
	}
	return nil, nil
}

// SweepUnused deletes temporary addresses that have expired, and files that have
// been in no message for five weeks. A file that a message is being tied to is
// left, and so is a file kept for something else.
func (s *Service) SweepUnused(ctx context.Context) error {
	if _, err := s.DB.Exec(ctx, "DELETE FROM file_links WHERE expires_at <= now()"); err != nil {
		return err
	}
	for last := int64(0); ; {
		var id, owner int64
		removed := false
		err := s.tx(ctx, func(tx pgx.Tx) error {
			err := tx.QueryRow(ctx, `SELECT id, uploaded_by FROM files
				WHERE path IS NOT NULL AND created_at IS NOT NULL AND created_at < now() - interval '5 weeks' AND id > $1
				  AND NOT EXISTS (SELECT FROM message_files m WHERE m.file_id = files.id)
				ORDER BY id FOR UPDATE SKIP LOCKED LIMIT 1`, last).Scan(&id, &owner)
			if errors.Is(err, pgx.ErrNoRows) {
				return io.EOF
			}
			if err != nil {
				return err
			}
			// The check is in the delete: a link added after the select must keep the file.
			tag, err := tx.Exec(ctx, `DELETE FROM files WHERE id = $1
				AND NOT EXISTS (SELECT FROM message_files m WHERE m.file_id = $1)`, id)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return nil
			}
			removed = true
			return noteFile(ctx, tx, "remove", id, owner)
		})
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		last = id // those before it are in messages, or locked until the next time
		if removed && s.Saved != nil {
			s.Saved()
		}
	}
}
