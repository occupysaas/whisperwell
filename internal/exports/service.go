// The answers and limits are adapted from Zulip: zerver/views/realm_export.py and
// zerver/actions/realm_export.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: Go. All administrators are told, the file goes after a week, only
// administrators can download it, and an export of everything is made only on the server.

package exports

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/files"
	"github.com/occupysaas/whisperwell/internal/httpapi"
	"github.com/occupysaas/whisperwell/internal/notices"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

const (
	mostInAWeek  = 5
	mostMessages = 250_000
	mostBytes    = 20 << 30
)

// Service makes the exports that administrators ask for.
type Service struct {
	Auth  *auth.Service
	Files *files.Service
	URL   string // of the site, without a slash at the end

	// for tests
	messages int64
}

var errAdministrator = &zulipapi.Error{Code: "UNAUTHORIZED_PRINCIPAL", Message: "Must be an organization administrator"}

// Handlers adds Zulip's operations.
func (s *Service) Handlers(a *zulipapi.API) {
	a.Handle("export-realm", s.request)
	a.Handle("get-realm-exports", s.list)
	a.Handle("delete-realm-export", s.remove)
	a.Handle("get-realm-export-consents", s.consents)
}

// Live tells administrators what became of exports, and who agreed.
func (s *Service) Live(live *events.Service) {
	live.Kind("realm_export", func(ctx context.Context, tx pgx.Tx, _ *events.Reader, _ events.Change) ([]map[string]any, error) {
		all, err := s.all(ctx, tx)
		return []map[string]any{{"exports": all}}, err
	})
	live.Kind("realm_export_consent", func(_ context.Context, _ pgx.Tx, _ *events.Reader, c events.Change) ([]map[string]any, error) {
		return []map[string]any{{"user_id": c.Object, "consented": c.Note == "true"}}, nil
	})
}

func path(id int64) string { return "/whisperwell/1/exports/" + strconv.FormatInt(id, 10) }

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func (s *Service) all(ctx context.Context, db querier) ([]map[string]any, error) {
	rows, err := db.Query(ctx, `SELECT export_id, kind, requested_by, extract(epoch FROM requested_at)::float8, extract(epoch FROM failed_at)::float8,
		extract(epoch FROM deleted_at)::float8, finished_at IS NOT NULL AND deleted_at IS NULL AND file_id IS NOT NULL, finished_at IS NULL AND failed_at IS NULL FROM exports ORDER BY export_id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (map[string]any, error) {
		var id, by int64
		var kind string
		var asked float64
		var failed, deleted *float64
		var ready, pending bool
		err := row.Scan(&id, &kind, &by, &asked, &failed, &deleted, &ready, &pending)
		var url *string
		if ready {
			address := s.URL + path(id)
			url = &address
		}
		return map[string]any{"id": id, "export_type": kind, "acting_user_id": by, "export_time": asked, "failed_timestamp": failed, "deleted_timestamp": deleted,
			"export_url": url, "pending": pending, "export_from_prior_server": false}, err
	})
}

func (s *Service) list(c *zulipapi.Call) (any, error) {
	if !c.User.Administrator() {
		return nil, errAdministrator
	}
	all, err := s.all(c.Request.Context(), s.Auth.DB)
	return map[string]any{"exports": all}, err
}

func (s *Service) consents(c *zulipapi.Call) (any, error) {
	if !c.User.Administrator() {
		return nil, errAdministrator
	}
	rows, err := s.Auth.DB.Query(c.Request.Context(), `SELECT user_id, agreed_to_export(settings, edited_settings), email_visibility FROM users
		WHERE active AND bot_type IS NULL AND server_bot IS NULL ORDER BY user_id`)
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (map[string]any, error) {
		var id int64
		var agreed bool
		var visibility int
		err := row.Scan(&id, &agreed, &visibility)
		return map[string]any{"user_id": id, "consented": agreed, "email_address_visibility": visibility}, err
	})
	return map[string]any{"export_consents": all}, err
}

func (s *Service) request(c *zulipapi.Call) (any, error) {
	in := struct {
		Kind Kind `json:"export_type"`
	}{Public}
	if !c.User.Administrator() {
		return nil, errAdministrator
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	if in.Kind == Full {
		return nil, zulipapi.Fail("Exports of all public and private data are not enabled for this organization.")
	}
	if in.Kind != Public && in.Kind != Consent {
		return nil, zulipapi.Fail("Invalid export_type")
	}
	var id int64
	err := s.Auth.Change(c.Request.Context(), c.User, func(tx pgx.Tx, u auth.User) error {
		ctx := c.Request.Context()
		if !u.Administrator() {
			return errAdministrator
		}
		var lately int
		var large bool
		most := int64(mostMessages)
		if s.messages > 0 {
			most = s.messages
		}
		err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM exports WHERE requested_at > now() - interval '7 days'),
			(SELECT count(*) FROM (SELECT FROM messages LEFT JOIN channels USING (channel_id) WHERE $1 OR NOT private LIMIT $2 + 1) m) > $2 OR (SELECT used FROM file_space) > $3`,
			in.Kind == Consent, most, int64(mostBytes)).Scan(&lately, &large)
		if err != nil {
			return err
		}
		if lately >= mostInAWeek {
			return zulipapi.Fail("Exceeded rate limit.")
		}
		if large {
			return zulipapi.Fail("The export you requested is too large for automatic processing. Whoever runs this server can make it with the command: whisperwell export")
		}
		if err := tx.QueryRow(ctx, "INSERT INTO exports (kind, requested_by) VALUES ($1, $2) RETURNING export_id", in.Kind, u.ID).Scan(&id); err != nil {
			return err
		}
		// Nobody should export what others wrote without anybody noticing.
		rows, err := tx.Query(ctx, "SELECT user_id FROM users WHERE active AND administrator AND bot_type IS NULL AND server_bot IS NULL AND user_id <> $1 ORDER BY 1", u.ID)
		if err != nil {
			return err
		}
		others, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return err
		}
		for _, to := range others {
			if err := notices.Export(ctx, tx, to, notices.Person{ID: u.ID, Name: u.DisplayName}, in.Kind == Consent); err != nil {
				return err
			}
		}
		return nil
	})
	return map[string]any{"id": id}, err
}

func (s *Service) remove(c *zulipapi.Call) (any, error) {
	if !c.User.Administrator() {
		return nil, errAdministrator
	}
	id, err := strconv.ParseInt(c.Path("export_id"), 10, 64)
	if err != nil {
		return nil, zulipapi.Fail("Invalid data export ID")
	}
	return nil, s.Auth.Change(c.Request.Context(), c.User, func(tx pgx.Tx, u auth.User) error {
		if !u.Administrator() {
			return errAdministrator
		}
		var finished, failed, deleted bool
		err := tx.QueryRow(c.Request.Context(), "SELECT finished_at IS NOT NULL, failed_at IS NOT NULL, deleted_at IS NOT NULL FROM exports WHERE export_id = $1 FOR UPDATE", id).Scan(&finished, &failed, &deleted)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return zulipapi.Fail("Invalid data export ID")
		case err != nil:
			return err
		case deleted:
			return zulipapi.Fail("Export already deleted")
		case failed:
			return zulipapi.Fail("Export failed, nothing to delete")
		case !finished:
			return zulipapi.Fail("Export still in progress")
		}
		return drop(c.Request.Context(), tx, "export_id = $1", id)
	})
}

// drop deletes the files of exports.
func drop(ctx context.Context, tx pgx.Tx, which string, args ...any) error {
	_, err := tx.Exec(ctx, `WITH old AS (SELECT export_id, file_id FROM exports WHERE finished_at IS NOT NULL AND deleted_at IS NULL AND `+which+` FOR UPDATE),
		gone AS (DELETE FROM files WHERE id IN (SELECT file_id FROM old))
		UPDATE exports SET deleted_at = clock_timestamp() WHERE export_id IN (SELECT export_id FROM old)`, args...)
	return err
}

// Routes adds the download.
func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /whisperwell/1/exports/{exportId}", s.Auth.Require(s.download))
}

func (s *Service) download(w http.ResponseWriter, r *http.Request, u auth.User) error {
	if !u.Administrator() {
		return httpapi.Fail(http.StatusForbidden, "Only administrators can do this.")
	}
	id, err := strconv.ParseInt(r.PathValue("exportId"), 10, 64)
	if err != nil {
		return httpapi.Fail(http.StatusNotFound, "This export doesn't exist, or its file is deleted.")
	}
	var file int64
	err = s.Auth.DB.QueryRow(r.Context(), `SELECT file_id FROM exports WHERE export_id = $1 AND finished_at IS NOT NULL AND deleted_at IS NULL AND file_id IS NOT NULL
		AND EXISTS (SELECT FROM users WHERE user_id = $2 AND active AND administrator)`, id, u.ID).Scan(&file)
	if err == nil {
		err = s.Files.Download(w, r, file)
	}
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, files.ErrMissing) {
		return httpapi.Fail(http.StatusNotFound, "This export doesn't exist, or its file is deleted.")
	}
	return err
}

// Run makes exports, one at a time on all servers, and deletes old ones, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		if err := s.Work(ctx); err != nil && ctx.Err() == nil {
			slog.Error("exports stopped for now", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Work does what there is to do now.
func (s *Service) Work(ctx context.Context) error {
	var some bool
	err := s.Auth.DB.QueryRow(ctx, `SELECT EXISTS (SELECT FROM exports WHERE finished_at IS NULL AND failed_at IS NULL
		OR finished_at < now() - interval '7 days' AND deleted_at IS NULL)`).Scan(&some)
	if err != nil || !some {
		return err
	}
	// Only who has this makes exports. So one that began and isn't finished then is from a
	// server that ended in the middle. It isn't tried again, as it could end this one too.
	conn, end, err := own(ctx, s.Auth.DB)
	if err != nil {
		return err
	}
	defer end()
	var first bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock(hashtext('exports'))").Scan(&first); err != nil || !first {
		return err
	}
	err = s.Auth.Begin(ctx, func(tx pgx.Tx) error { return drop(ctx, tx, "finished_at < now() - interval '7 days'") })
	if err != nil {
		return err
	}
	for {
		var id, by int64
		var kind Kind
		var began bool
		err := s.Auth.DB.QueryRow(ctx, "SELECT export_id, requested_by, kind, started_at IS NOT NULL FROM exports WHERE finished_at IS NULL AND failed_at IS NULL ORDER BY export_id LIMIT 1").Scan(&id, &by, &kind, &began)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var file *int64
		if !began {
			if _, err := s.Auth.DB.Exec(ctx, "UPDATE exports SET started_at = clock_timestamp() WHERE export_id = $1", id); err != nil {
				return err
			}
			made, err := s.make(ctx, by, kind)
			if err == nil {
				file = &made
			} else {
				if ctx.Err() != nil { // the server ends as it should, so the next one begins again
					_, err := s.Auth.DB.Exec(context.WithoutCancel(ctx), "UPDATE exports SET started_at = NULL WHERE export_id = $1", id)
					return err
				}
				slog.Error("an export failed", "export", id, "error", err)
			}
		}
		if err := s.finish(ctx, id, by, file); err != nil {
			if file != nil {
				_ = s.Files.Delete(context.WithoutCancel(ctx), *file)
			}
			return err
		}
	}
}

func (s *Service) make(ctx context.Context, by int64, kind Kind) (int64, error) {
	r, w := io.Pipe()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_ = w.CloseWithError((&Export{DB: s.Auth.DB, Files: s.Files, Kind: kind}).Write(ctx, w))
	}()
	id, err := s.Files.Add(ctx, by, "whisperwell-export-"+time.Now().UTC().Format("2006-01-02")+".tar.gz", "application/gzip", r, math.MaxInt64-1)
	_ = r.CloseWithError(err)
	cancel()
	<-ended
	return id, err
}

func (s *Service) finish(ctx context.Context, id, by int64, file *int64) error {
	return s.Auth.Begin(ctx, func(tx pgx.Tx) error {
		// The bot's messages need it, and it comes before other locks.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('account administration'))"); err != nil {
			return err
		}
		sql := "UPDATE exports SET finished_at = clock_timestamp(), file_id = $2 WHERE export_id = $1"
		if file == nil {
			sql = "UPDATE exports SET failed_at = clock_timestamp(), file_id = $2 WHERE export_id = $1"
		}
		if _, err := tx.Exec(ctx, sql, id, file); err != nil {
			return err
		}
		var there bool
		if err := tx.QueryRow(ctx, "SELECT active FROM users WHERE user_id = $1", by).Scan(&there); err != nil || !there {
			return err
		}
		return notices.ExportEnded(ctx, tx, by, file != nil, s.URL+"/administration/export")
	})
}
