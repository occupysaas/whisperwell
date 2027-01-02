// Adapted from Zulip: zerver/lib/upload/__init__.py, zerver/lib/upload/local.py,
// zerver/lib/attachments.py and zerver/actions/uploads.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. Who may open a file is may_open, asked
// again each time. A file the person may not open is the same as one that is missing.

package files

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
	"golang.org/x/text/unicode/norm"
)

const (
	// uploadLock is held while a slot or the quota is checked, and while a file
	// is finished or deleted. It is not held while the bytes are read.
	uploadLock = 712408
	// atOnce is how many uploads one person may have going.
	atOnce = 5
	// linkLife is how long a temporary address works.
	linkLife = "60 seconds"
)

// A trigger keeps this number.
const usedSQL = "SELECT used FROM file_space"

var (
	errQuota   = &zulipapi.Error{Code: "REALM_UPLOAD_QUOTA", Message: "Upload would exceed your organization's upload quota."}
	errBusy    = errors.New("too many uploads")
	errInvalid = zulipapi.Fail("Invalid attachment")
)

// FileMiB is the largest upload, in mebibytes. Nil means 100, including a nil service.
func (s *Service) FileMiB() int {
	if s == nil || s.MaxMiB == nil {
		return 100
	}
	return *s.MaxMiB
}

// UploadQuota is the organization's limit in mebibytes, or nil when there is none.
func (s *Service) UploadQuota() any {
	if s == nil || s.QuotaMiB == nil {
		return nil
	}
	return *s.QuotaMiB
}

func (s *Service) byteLimit() int64 { return int64(s.FileMiB()) << 20 }

// MaxBytes is the largest upload, in bytes. 0 turns uploads off.
func (s *Service) MaxBytes() int64 { return s.byteLimit() }

func tooBig(mib int) error {
	return zulipapi.Fail(fmt.Sprintf("File is larger than this server's configured maximum upload size (%d MiB).", mib))
}

// arrived is one file whose bytes are stored and that is not finished yet.
type arrived struct {
	id      int64
	owner   int64
	size    int64
	kind    string
	display string
	path    string
}

// accept stores one upload without finishing it. The caller finishes it only
// after it knows this was the only file in the request. number is one that was set aside, or 0.
func (s *Service) accept(ctx context.Context, user, number int64, name, declared string, body io.Reader) (*arrived, error) {
	display := cleanName(name)
	id, path, err := s.reserve(ctx, user, number, display, sanitize(name))
	if err != nil {
		return nil, err
	}
	size, kind, err := s.writePieces(ctx, id, declared, body, s.byteLimit())
	if err != nil {
		s.drop(ctx, id)
		if errors.Is(err, ErrTooLarge) {
			return nil, tooBig(s.FileMiB())
		}
		if errors.Is(err, ErrBroken) {
			return nil, zulipapi.Fail("The upload stopped.")
		}
		return nil, err
	}
	got := &arrived{id: id, owner: user, size: size, kind: kind, display: display, path: path}
	if err := s.addPreview(ctx, got); err != nil {
		s.drop(ctx, id)
		return nil, err
	}
	return got, nil
}

// reserve takes a slot and a path. The quota and the count of uploads in progress
// are checked in the same transaction, so two requests can't both pass.
func (s *Service) reserve(ctx context.Context, user, number int64, display, urlName string) (id int64, path string, err error) {
	err = s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", uploadLock); err != nil {
			return err
		}
		// A server that stopped no longer holds a slot after an hour. The row stays
		// until Forget, a day later.
		var n int
		err := tx.QueryRow(ctx, `SELECT count(*) FROM files
			WHERE uploaded_by = $1 AND path IS NOT NULL AND created_at IS NULL
			AND started_at > now() - interval '1 hour'`, user).Scan(&n)
		if err != nil {
			return err
		}
		if n >= atOnce {
			return errBusy
		}
		if s.QuotaMiB != nil {
			used, err := usedSpace(ctx, tx)
			if err != nil {
				return err
			}
			if used >= int64(*s.QuotaMiB)<<20 {
				return errQuota
			}
		}
		for range 5 {
			path, err = newPath(urlName)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "SAVEPOINT file_path"); err != nil {
				return err
			}
			err = tx.QueryRow(ctx, `INSERT INTO files (id, uploaded_by, name, path) OVERRIDING SYSTEM VALUE
				VALUES (coalesce(nullif($4::bigint, 0), nextval(pg_get_serial_sequence('files', 'id'))), $1, $2, $3) RETURNING id`, user, display, path, number).Scan(&id)
			var pg *pgconn.PgError
			if errors.As(err, &pg) && pg.Code == "23505" {
				if _, err := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT file_path"); err != nil {
					return err
				}
				continue
			}
			if err != nil {
				return err
			}
			_, err = tx.Exec(ctx, "RELEASE SAVEPOINT file_path")
			return err
		}
		return errors.New("couldn't choose a path for the file")
	})
	if errors.Is(err, errBusy) {
		return 0, "", zulipapi.Fail("You can only upload 5 files at once.")
	}
	return id, path, err
}

// finish makes the file visible and tells its owner, unless it would pass the quota.
func (s *Service) finish(ctx context.Context, a *arrived) (any, error) {
	over := false
	err := s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", uploadLock); err != nil {
			return err
		}
		if s.QuotaMiB != nil {
			used, err := usedSpace(ctx, tx)
			if err != nil {
				return err
			}
			if used+a.size > int64(*s.QuotaMiB)<<20 {
				if _, err := tx.Exec(ctx, "DELETE FROM files WHERE id = $1 AND created_at IS NULL", a.id); err != nil {
					return err
				}
				over = true
				return nil
			}
		}
		tag, err := tx.Exec(ctx, "UPDATE files SET size = $2, mime_type = $3, created_at = clock_timestamp() WHERE id = $1 AND created_at IS NULL", a.id, a.size, a.kind)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrMissing
		}
		return noteFile(ctx, tx, "add", a.id, a.owner)
	})
	if over {
		return nil, errQuota
	}
	if err != nil {
		s.drop(ctx, a.id)
		return nil, err
	}
	if s.Saved != nil {
		s.Saved()
	}
	address := publicURL(a.path)
	return map[string]any{"uri": address, "url": address, "filename": a.display}, nil
}

// SetAside is the number for a file that arrives later.
func SetAside(ctx context.Context, tx pgx.Tx) (number int64, err error) {
	err = tx.QueryRow(ctx, "SELECT nextval(pg_get_serial_sequence('files', 'id'))").Scan(&number)
	return number, err
}

// Receive stores a file with a number that was set aside, and returns its size.
func (s *Service) Receive(ctx context.Context, user, number int64, name, declared string, body io.Reader) (int64, error) {
	if s.FileMiB() == 0 {
		return 0, tooBig(0)
	}
	got, err := s.accept(ctx, user, number, name, declared, body)
	if err == nil {
		_, err = s.finish(ctx, got)
	}
	if err != nil {
		return 0, err
	}
	return got.size, nil
}

// Address is where the web app shows a file.
func Address(path string) string { return publicURL(path) }

func (s *Service) drop(ctx context.Context, id int64) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	// After an error Forget deletes it, a day later.
	_, _ = s.DB.Exec(ctx, "DELETE FROM files WHERE id = $1 AND created_at IS NULL", id)
}

func usedSpace(ctx context.Context, tx pgx.Tx) (used int64, err error) {
	err = tx.QueryRow(ctx, usedSQL).Scan(&used)
	return used, err
}

func (s *Service) tx(ctx context.Context, fn func(pgx.Tx) error) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func newPath(urlName string) (string, error) {
	dir := make([]byte, 1)
	token := make([]byte, 18)
	if _, err := rand.Read(dir); err != nil {
		return "", err
	}
	if _, err := rand.Read(token); err != nil {
		return "", err
	}
	return fmt.Sprintf("1/%x/%s/%s", dir[0], base64.RawURLEncoding.EncodeToString(token), urlName), nil
}

func publicURL(path string) string {
	parts := strings.Split(path, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return "/user_uploads/" + strings.Join(parts, "/")
}

// sanitize is the name used in the address. The name people see is cleanName.
func sanitize(name string) string {
	name = name[strings.LastIndexAny(name, `/\`)+1:]
	name = norm.NFKC.String(name)
	name = strings.TrimSpace(name)
	var b strings.Builder
	dash := false
	for _, r := range name {
		switch {
		case unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_' || r == '.':
			b.WriteRune(r)
			dash = false
		case r == '-' || unicode.IsSpace(r):
			if b.Len() > 0 && !dash {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	value := truncateName(b.String(), 255)
	if value == "" || value == "." || value == ".." {
		value = "uploaded-file"
	}
	// A name ending in .info can be read as metadata by another program that
	// shares the directory. The extra letters may pass 255 bytes.
	if strings.HasSuffix(strings.ToLower(value), ".info") {
		value += "-file"
	}
	return value
}

func truncateName(name string, max int) string {
	if len(name) <= max {
		return name
	}
	stem, ext := name, ""
	if dot := strings.LastIndex(name, "."); dot > 0 {
		stem, ext = name[:dot], name[dot:]
	}
	if len(ext) >= max {
		stem, ext = name, ""
	}
	cut := stem
	if room := max - len(ext); len(cut) > room {
		cut = cut[:room]
		for cut != "" && !utf8.ValidString(cut) {
			cut = cut[:len(cut)-1]
		}
	}
	return cut + ext
}

var (
	// Ours is 1. Files from an import keep the number that they had.
	realmOK = regexp.MustCompile(`^[1-9][0-9]{0,8}$`)
	dirOK   = regexp.MustCompile(`^[0-9a-f]{1,2}$`)
	tokenOK = regexp.MustCompile(`^[A-Za-z0-9_-]{24}$`)
)

func normalizePath(path string) string {
	parts := strings.Split(path, "/")
	if len(parts) >= 2 {
		parts[1] = strings.ToLower(parts[1])
	}
	return strings.Join(parts, "/")
}

func validPath(path string) bool {
	parts := strings.Split(path, "/")
	if len(parts) != 4 || !realmOK.MatchString(parts[0]) || !dirOK.MatchString(parts[1]) || !tokenOK.MatchString(parts[2]) {
		return false
	}
	// PostgreSQL takes neither broken text nor a zero.
	return parts[3] != "" && parts[3] != "." && parts[3] != ".." && utf8.ValidString(parts[3]) && !strings.ContainsRune(parts[3], 0)
}

// Claim ties files that page, the HTML of the message, links to, to the message, when the sender may open
// them now. An address that isn't theirs stays text, and this doesn't say whether
// the file exists. It runs inside the transaction that sends the message.
func (s *Service) Claim(ctx context.Context, tx pgx.Tx, sender, message int64, page, origin string) error {
	paths := linksIn(hrefs(page), origin)
	if len(paths) == 0 {
		return nil
	}
	// In order, so that two messages with the same files don't wait for each other.
	rows, err := tx.Query(ctx, `SELECT id, uploaded_by FROM files
		WHERE path = ANY($1) AND created_at IS NOT NULL AND may_open($2, id) ORDER BY id FOR UPDATE`, paths, sender)
	if err != nil {
		return err
	}
	type file struct{ ID, Owner int64 }
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[file])
	if err != nil {
		return err
	}
	for _, f := range found {
		tag, err := tx.Exec(ctx, "INSERT INTO message_files (message_id, file_id) SELECT $1, $2 WHERE may_open($3, $2) ON CONFLICT DO NOTHING", message, f.ID, sender)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			continue
		}
		if err := noteFile(ctx, tx, "update", f.ID, f.Owner); err != nil {
			return err
		}
	}
	return nil
}

var href = regexp.MustCompile(` (?:href|data-original-src)="([^"]*)"`)

// hrefs lists the addresses of links and pictures in page, one on each line.
func hrefs(page string) string {
	var b strings.Builder
	for _, m := range href.FindAllStringSubmatch(page, -1) {
		b.WriteString(html.UnescapeString(m[1]))
		b.WriteByte('\n')
	}
	return b.String()
}

// linksIn returns the paths of this site's files in content, each once. origin
// has no final slash.
func linksIn(content, origin string) []string {
	const marker = "/user_uploads/"
	var found []string
	seen := map[string]bool{}
	add := func(raw string) {
		for _, path := range acceptedPaths(raw) {
			if !seen[path] {
				seen[path] = true
				found = append(found, path)
			}
		}
	}
	for _, at := range indexes(content, marker) {
		if boundary(content, at) {
			add(takePath(content[at+len(marker):]))
		}
	}
	if origin != "" {
		full := origin + marker
		for _, at := range indexes(content, full) {
			if at == 0 || !hostByte(content[at-1]) {
				add(takePath(content[at+len(full):]))
			}
		}
	}
	return found
}

func indexes(s, part string) []int {
	var at []int
	for from := 0; ; {
		i := strings.Index(s[from:], part)
		if i < 0 {
			return at
		}
		i += from
		at = append(at, i)
		from = i + len(part)
	}
}

func boundary(s string, at int) bool {
	if at == 0 {
		return true
	}
	r, _ := utf8.DecodeLastRuneInString(s[:at])
	return unicode.IsSpace(r) || strings.ContainsRune("([<'\"", r)
}

func hostByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-'
}

func takePath(s string) string {
	i := strings.IndexFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune("<>\"')", r)
	})
	if i < 0 {
		return s
	}
	return s[:i]
}

// acceptedPaths returns the path, and the path without the marks at its end, which
// can belong to the sentence. Only one of them can be a file, since the random part
// is the same.
func acceptedPaths(raw string) (paths []string) {
	raw, _, _ = strings.Cut(raw, "?")
	raw, _, _ = strings.Cut(raw, "#")
	path, err := url.PathUnescape(raw)
	if err != nil {
		return nil
	}
	path = normalizePath(path)
	for _, p := range []string{path, strings.TrimRight(path, ".,;:!?")} {
		if validPath(p) && !slices.Contains(paths, p) {
			paths = append(paths, p)
		}
	}
	return paths
}

// lookup finds a finished file the person may open. A missing file and one they
// may not open are both ErrMissing.
func (s *Service) lookup(ctx context.Context, person int64, path string) (int64, error) {
	path = normalizePath(path)
	if !validPath(path) {
		return 0, ErrMissing
	}
	var id int64
	err := s.DB.QueryRow(ctx, `SELECT id FROM files WHERE path = $1 AND created_at IS NOT NULL AND may_open($2, id)`, path, person).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrMissing
	}
	return id, err
}

func noteFile(ctx context.Context, tx pgx.Tx, op string, id, owner int64) error {
	_, err := tx.Exec(ctx, `INSERT INTO events (kind, op, object_id, people) VALUES ('attachment', $1, $2, ARRAY[$3::bigint])`, op, id, owner)
	return err
}

// Live tells programs about files their owner uploaded.
func (s *Service) Live(live *events.Service) {
	liveEmoji(live)
	live.Kind("attachment", readAttachment)
}

func readAttachment(ctx context.Context, tx pgx.Tx, _ *events.Reader, c events.Change) ([]map[string]any, error) {
	used, err := usedSpace(ctx, tx)
	if err != nil {
		return nil, err
	}
	if c.Op == "remove" {
		return []map[string]any{{
			"op":                "remove",
			"attachment":        map[string]any{"id": c.Object},
			"upload_space_used": used,
		}}, nil
	}
	rows, err := tx.Query(ctx, attachmentSQL+" AND id = $1", c.Object)
	if err != nil {
		return nil, err
	}
	body, err := pgx.CollectExactlyOneRow(rows, scanAttachment)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil // it was deleted before this was sent
	}
	if err != nil {
		return nil, err
	}
	return []map[string]any{{"op": c.Op, "attachment": body, "upload_space_used": used}}, nil
}

// Handlers adds Zulip's operations for files.
func (s *Service) Handlers(a *zulipapi.API) {
	a.Handle("upload-file", s.upload)
	a.Handle("upload-custom-emoji", s.uploadEmoji)
	a.Handle("get-custom-emoji", s.listEmoji)
	a.Handle("deactivate-custom-emoji", s.deactivateEmoji)
	a.Handle("get-file-temporary-url", s.temporaryURL)
	a.Handle("get-attachments", s.list)
	a.Handle("upload-avatar", s.uploadPicture)
	a.Handle("delete-avatar", s.removePicture)
	a.Handle("check-thumbnail-status", s.previewStatus)
	a.Handle("remove-attachment", s.remove)
}

func (s *Service) upload(c *zulipapi.Call) (any, error) {
	if s.FileMiB() == 0 {
		return nil, tooBig(0)
	}
	var got *arrived
	err := c.ReadFile(func(name, declared string, body io.Reader) error {
		var err error
		got, err = s.accept(c.Request.Context(), c.User.ID, 0, name, declared, body)
		return err
	})
	if err != nil && got != nil {
		s.drop(c.Request.Context(), got.id)
	}
	if errors.Is(err, zulipapi.ErrTwoFiles) {
		return nil, zulipapi.Fail("You may only upload one file at a time")
	}
	if errors.Is(err, zulipapi.ErrNoFile) {
		return nil, zulipapi.Fail("You must specify a file to upload")
	}
	if err != nil {
		return nil, err
	}
	return s.finish(c.Request.Context(), got)
}

func (s *Service) list(c *zulipapi.Call) (any, error) {
	ctx := c.Request.Context()
	rows, err := s.DB.Query(ctx, attachmentSQL+" AND uploaded_by = $1 ORDER BY id", c.User.ID)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, scanAttachment)
	if err != nil {
		return nil, err
	}
	var used int64
	if err := s.DB.QueryRow(ctx, usedSQL).Scan(&used); err != nil {
		return nil, err
	}
	if list == nil {
		list = []map[string]any{}
	}
	return map[string]any{"attachments": list, "upload_space_used": used}, nil
}

// attachmentSQL reads what a program sees of a finished file.
const attachmentSQL = `SELECT id, name, path, size, extract(epoch FROM created_at)::bigint,
	ARRAY(SELECT message_id FROM message_files WHERE file_id = files.id ORDER BY message_id)
	FROM files WHERE path IS NOT NULL AND created_at IS NOT NULL`

func scanAttachment(row pgx.CollectableRow) (map[string]any, error) {
	var name, path string
	var id, size, created int64
	var messages []int64
	err := row.Scan(&id, &name, &path, &size, &created, &messages)
	return map[string]any{
		"id": id, "name": name, "path_id": path, "size": size,
		"create_time": created, "message_ids": messages,
	}, err
}

// Replace locks old and new files together, in the order used by Claim.
func (s *Service) Replace(ctx context.Context, tx pgx.Tx, user, message int64, page, origin string) ([]map[string]any, error) {
	paths := linksIn(hrefs(page), origin)
	if len(paths) > 0 && s != nil {
		_, err := tx.Exec(ctx, `SELECT id FROM files WHERE id IN (SELECT file_id FROM message_files WHERE message_id = $1)
		OR (path = ANY($2) AND may_open($3, id)) ORDER BY id FOR UPDATE`, message, paths, user)
		if err != nil {
			return nil, err
		}
		if err = s.Claim(ctx, tx, user, message, page, origin); err != nil {
			return nil, err
		}
	}
	return detach(ctx, tx, user, message, paths)
}

// detach drops links missing from the replacement and reports the caller's unused files.
func detach(ctx context.Context, tx pgx.Tx, user, message int64, paths []string) ([]map[string]any, error) {
	rows, err := tx.Query(ctx, `SELECT id FROM files JOIN message_files ON file_id = id
		WHERE message_id = $1 AND NOT (path = ANY(coalesce($2::text[], '{}'))) ORDER BY id FOR UPDATE OF files`, message, paths)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil || len(ids) == 0 {
		return []map[string]any{}, err
	}
	_, err = tx.Exec(ctx, `WITH removed AS (DELETE FROM message_files WHERE message_id = $1 AND file_id = ANY($2) RETURNING file_id)
		INSERT INTO events(kind, op, object_id, people) SELECT 'attachment', 'update', id, ARRAY[uploaded_by] FROM removed JOIN files ON id = file_id`, message, ids)
	if err != nil {
		return nil, err
	}
	rows, err = tx.Query(ctx, attachmentSQL+" AND uploaded_by=$1 AND id=ANY($2) AND NOT EXISTS (SELECT FROM message_files WHERE file_id=id) ORDER BY id", user, ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanAttachment)
}
