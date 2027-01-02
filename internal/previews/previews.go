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
	"github.com/occupysaas/whisperwell/internal/httpapi"
	"github.com/occupysaas/whisperwell/internal/markup"
	"github.com/occupysaas/whisperwell/internal/outbound"
)

const (
	workers = 4
	// mostTries is how often a message is begun. A server that stops leaves it unfinished,
	// and perhaps a page made it stop.
	mostTries = 5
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
	// Sites can be in a local network.
	Sites   outbound.Sites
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
		var all sync.WaitGroup
		for i, link := range links {
			all.Go(func() {
				var err error
				if shown[i], err = s.page(ctx, link); err != nil {
					shown[i] = shownPage{} // the others still have theirs
					if ctx.Err() == nil {
						slog.Error("a link preview was not saved", "message", message, "error", err)
					}
				}
			})
		}
		all.Wait()
		if ctx.Err() != nil {
			return false, ctx.Err()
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
	if own, err := url.Parse(s.Site); err == nil && strings.EqualFold(own.Hostname(), u.Hostname()) && outbound.Site(own) == outbound.Site(u) {
		return shownPage{}, nil
	}
	u.Fragment, u.RawFragment = "", ""
	address := u.String()
	id, out, err := s.claim(ctx, link, address)
	if err != nil || id == 0 {
		return out, err
	}
	p, err := s.fetcher().open(ctx, address)
	if ctx.Err() != nil {
		return shownPage{}, ctx.Err() // the server stops, and another tries again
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
	out, _, err = readPage(s.DB.QueryRow(ctx, `UPDATE link_pages SET title = $2, description = $3, picture_key = $4, picture = $5, picture_type = $6, fetched_at = now(), done = true
		WHERE page_id = $1 RETURNING `+pageColumns, id, p.title, p.description, key, p.picture, kind), link)
	if err != nil && ctx.Err() == nil {
		// Nothing to show, rather than others that wait for it and then open it again.
		_, failed := s.DB.Exec(ctx, "UPDATE link_pages SET fetched_at = now(), done = true WHERE page_id = $1", id)
		err = errors.Join(err, failed)
	}
	return out, err
}

const pageColumns = "page_id, title, description, picture_key, done"

func readPage(row pgx.Row, link string) (out shownPage, done bool, err error) {
	var key *string
	err = row.Scan(&out.id, &out.Title, &out.Description, &key, &done)
	out.Address = link
	if key != nil {
		out.Picture = markup.LinkPictures + *key
	}
	if out.Title == "" {
		out.id = 0
	}
	return out, done, err
}

// claim finds what a page said within the last hour. If nobody asked it, the caller gets
// the number of a row for the answer, and has to open the page. Others wait for that.
func (s *Service) claim(ctx context.Context, link, address string) (id int64, out shownPage, err error) {
	for {
		done := false
		err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('link page ' || $1, 0))", address); err != nil {
				return err
			}
			// Whoever began to open it and isn't done after this time has stopped.
			out, done, err = readPage(tx.QueryRow(ctx, "SELECT "+pageColumns+` FROM link_pages WHERE address = $1
				AND fetched_at > clock_timestamp() - CASE WHEN done THEN interval '1 hour' ELSE interval '30 seconds' END ORDER BY page_id DESC LIMIT 1`, address), link)
			if errors.Is(err, pgx.ErrNoRows) {
				return tx.QueryRow(ctx, "INSERT INTO link_pages (address, fetched_at) VALUES ($1, clock_timestamp()) RETURNING page_id", address).Scan(&id)
			}
			return err
		})
		if err != nil || id != 0 || done {
			return id, out, err
		}
		select {
		case <-ctx.Done():
			return 0, shownPage{}, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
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
	mux.HandleFunc("GET "+markup.LinkPictures+"{key}", httpapi.Handle(func(w http.ResponseWriter, r *http.Request) error {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
		h.Set("Cache-Control", "private, no-cache")
		_, ok, err := s.Auth.SessionUser(r)
		if _, _, program := r.BasicAuth(); err == nil && !ok && program {
			if _, ok, err = s.Auth.KeyUser(w, r); errors.Is(err, auth.ErrKeyForm) {
				err = nil
			}
		}
		if err != nil {
			return err
		}
		if !ok {
			http.NotFound(w, r)
			return nil
		}
		key := r.PathValue("key")
		data, kind := none.Bytes(), "image/png"
		if markup.LinkPictures+key != markup.NoLinkPicture {
			if strings.Trim(key, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_") != "" {
				http.NotFound(w, r)
				return nil
			}
			err := s.DB.QueryRow(r.Context(), "SELECT picture, picture_type FROM link_pages WHERE picture_key = $1", key).Scan(&data, &kind)
			if errors.Is(err, pgx.ErrNoRows) {
				http.NotFound(w, r)
				return nil
			}
			if err != nil {
				return err
			}
		}
		h.Set("Content-Type", kind)
		h.Set("Cache-Control", "private, max-age=86400") // it never changes
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
		return nil
	}))
}
