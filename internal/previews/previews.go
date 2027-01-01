// Adapted from Zulip: zerver/worker/embed_links.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. The queue is a table, and a preview is added
// to the message without writing the rest again.

// Package previews shows what the pages are about that messages link to.
package previews

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/png"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/markup"
)

const (
	workers = 4
	// mostTries is how often a message is begun. A server that stops leaves it unfinished.
	mostTries = 2
)

// Want saves the links of a message that was just saved or changed, if the organization
// wants previews. Messages of bots have none.
func Want(ctx context.Context, tx pgx.Tx, message int64, links []string) error {
	if _, err := tx.Exec(ctx, "DELETE FROM link_jobs WHERE message_id = $1", message); err != nil || len(links) == 0 {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO link_jobs (message_id, links) SELECT message_id, $2 FROM messages m JOIN users u ON u.user_id = m.sender_id, message_settings s
		WHERE m.message_id = $1 AND u.bot_type IS NULL AND s.inline_url_embed_preview`, message, links)
	return err
}

// Service opens the pages and serves their pictures.
type Service struct {
	DB   *pgxpool.Pool
	Auth *auth.Service
	// Site is this server's own address. Its pages have no previews.
	Site string
	// Sites can be in a local network. See ReadSites.
	Sites   []string
	Version string

	once  sync.Once
	fetch *fetcher
}

func (s *Service) fetcher() *fetcher {
	s.once.Do(func() { s.fetch = newFetcher(s.Sites, s.Version) })
	return s.fetch
}

// Run works until ctx ends.
func (s *Service) Run(ctx context.Context) {
	var all sync.WaitGroup
	every := func(pause time.Duration, what string, do func() error) {
		ticker := time.NewTicker(pause)
		defer ticker.Stop()
		for {
			if err := do(); err != nil && ctx.Err() == nil {
				slog.Error(what, "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}
	for range workers {
		all.Go(func() { every(time.Second, "link previews were not made", func() error { return s.Work(ctx) }) })
	}
	all.Go(func() { every(time.Hour, "old link previews were not deleted", func() error { return s.Sweep(ctx) }) })
	all.Wait()
}

// Sweep deletes pages that no message shows.
func (s *Service) Sweep(ctx context.Context) error {
	_, err := s.DB.Exec(ctx, "DELETE FROM link_pages p WHERE fetched_at < now() - interval '1 day' AND NOT EXISTS (SELECT FROM message_link_pages m WHERE m.page_id = p.page_id)")
	return err
}

// Work does all that waits. Several servers can do it at once.
func (s *Service) Work(ctx context.Context) error {
	for {
		found, err := s.next(ctx)
		if err != nil || !found {
			return err
		}
	}
}

func (s *Service) next(ctx context.Context) (bool, error) {
	var message, job int64
	var links []string
	var tries int
	err := s.DB.QueryRow(ctx, `UPDATE link_jobs SET taken_at = now(), tries = tries + 1 WHERE message_id = (
			SELECT message_id FROM link_jobs WHERE taken_at IS NULL OR taken_at < now() - interval '2 minutes' ORDER BY job LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING message_id, job, links, tries`).Scan(&message, &job, &links, &tries)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var on bool
	if err := s.DB.QueryRow(ctx, "SELECT inline_url_embed_preview FROM message_settings").Scan(&on); err != nil {
		return false, err
	}
	shown := make([]shownPage, len(links))
	if on && tries <= mostTries {
		failed := make([]error, len(links))
		var all sync.WaitGroup
		for i, link := range links {
			all.Go(func() { shown[i], failed[i] = s.page(ctx, link) })
		}
		all.Wait()
		if err := errors.Join(failed...); err != nil {
			return false, err
		}
	}
	return true, s.finish(ctx, message, job, shown)
}

type shownPage struct {
	id int64 // 0 if there is nothing to show
	markup.Embed
}

// page finds what there is to show of a link. Someone else may have linked it just before.
// An error is one of the database.
func (s *Service) page(ctx context.Context, link string) (shownPage, error) {
	u, err := url.Parse(link)
	if err != nil {
		return shownPage{}, nil
	}
	if own, err := url.Parse(s.Site); err == nil && strings.EqualFold(own.Hostname(), u.Hostname()) && origin(own) == origin(u) {
		return shownPage{}, nil
	}
	u.Fragment, u.RawFragment = "", ""
	address := u.String()
	read := func(row pgx.Row) (out shownPage, err error) {
		var key *string
		err = row.Scan(&out.id, &out.Title, &out.Description, &key)
		out.Address = link
		if key != nil {
			out.Picture = markup.LinkPictures + *key
		}
		if out.Title == "" {
			out.id = 0
		}
		return out, err
	}
	out, err := read(s.DB.QueryRow(ctx, `SELECT page_id, title, description, picture_key FROM link_pages WHERE address = $1 AND fetched_at > now() - interval '1 hour' ORDER BY page_id DESC LIMIT 1`, address))
	if !errors.Is(err, pgx.ErrNoRows) {
		return out, err
	}
	p, err := s.fetcher().open(ctx, address)
	if ctx.Err() != nil {
		return shownPage{}, ctx.Err() // the server stops, and the next one tries again
	}
	if err != nil {
		p = page{} // the link stays as it is. Its address can be private, so no log has it
	}
	var key, kind *string
	if p.picture != nil {
		random := make([]byte, 24)
		_, _ = rand.Read(random)
		name := base64.RawURLEncoding.EncodeToString(random)
		key, kind = &name, &p.kind
	}
	return read(s.DB.QueryRow(ctx, `INSERT INTO link_pages (address, title, description, picture_key, picture, picture_type) VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING page_id, title, description, picture_key`, address, p.title, p.description, key, p.picture, kind))
}

// finish adds the previews to the message, unless it changed meanwhile or is gone.
func (s *Service) finish(ctx context.Context, message, job int64, shown []shownPage) error {
	return s.Auth.Begin(ctx, func(tx pgx.Tx) error {
		// An edit locks the message first too.
		if _, err := tx.Exec(ctx, "SELECT FROM messages WHERE message_id = $1 FOR NO KEY UPDATE", message); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, "DELETE FROM link_jobs WHERE message_id = $1 AND job = $2", message, job)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		html := ""
		var pages []int64
		for _, p := range shown {
			if p.id != 0 {
				html += p.HTML()
				pages = append(pages, p.id)
			}
		}
		if html == "" {
			return nil
		}
		tag, err = tx.Exec(ctx, `UPDATE messages SET rendered_content = rendered_content || $2 WHERE message_id = $1 AND rendered_content_version > 0 AND rendered_content_version <> ALL($3)
			AND (SELECT inline_url_embed_preview FROM message_settings)`, message, html, markup.Unsafe)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO message_link_pages (message_id, page_id) SELECT $1, unnest($2::bigint[]) ON CONFLICT DO NOTHING", message, pages); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "INSERT INTO events (kind, object_id, people) VALUES ('update_message', $1, ARRAY(SELECT audience($1)))", message)
		return err
	})
}

// Routes serves the pictures to people who are signed in.
func (s *Service) Routes(mux *http.ServeMux) {
	var none bytes.Buffer
	grey := image.NewPaletted(image.Rect(0, 0, 8, 8), color.Palette{color.Gray{Y: 0xC8}})
	_ = png.Encode(&none, grey)
	mux.HandleFunc("GET "+markup.LinkPictures+"{key}", func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
		h.Set("Cache-Control", "private, no-cache")
		if _, ok, err := s.Auth.SessionUser(r); err != nil {
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		} else if !ok {
			http.NotFound(w, r)
			return
		}
		key := r.PathValue("key")
		data, kind := none.Bytes(), "image/png"
		if markup.LinkPictures+key != markup.NoLinkPicture {
			if strings.Trim(key, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_") != "" {
				http.NotFound(w, r)
				return
			}
			err := s.DB.QueryRow(r.Context(), "SELECT picture, picture_type FROM link_pages WHERE picture_key = $1", key).Scan(&data, &kind)
			if errors.Is(err, pgx.ErrNoRows) {
				http.NotFound(w, r)
				return
			}
			if err != nil {
				http.Error(w, "Internal server error", http.StatusInternalServerError)
				return
			}
		}
		h.Set("Content-Type", kind)
		h.Set("Cache-Control", "private, max-age=86400") // it never changes
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
	})
}
