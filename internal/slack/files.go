package slack

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/files"
	"github.com/occupysaas/whisperwell/internal/markup"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

func init() {
	methods["files.getUploadURLExternal"] = startUpload
	methods["files.completeUploadExternal"] = completeUpload
	methods["files.info"] = fileInfo
	methods["files.list"] = fileList
	methods["files.delete"] = func(c *call) (answer, error) {
		f, err := c.file(c.args["file"])
		if err != nil {
			return nil, err
		}
		if f.owner != c.user.ID {
			return nil, fail("cant_delete_file")
		}
		return answer{}, c.do("remove-attachment", map[string]string{"attachment_id": num(f.id)}, nil, nil)
	}
}

const (
	uploads     = "/slack/upload/"
	mostUploads = 100 // that one account may have begun in an hour
)

func startUpload(c *call) (answer, error) {
	c.without("alt_text", "alt_txt", "snippet_type")
	size, err := strconv.ParseInt(c.args["length"], 10, 64)
	if err != nil || size <= 0 {
		return nil, failure{"invalid_arguments", "length isn't a number of bytes"}
	}
	if most := c.Files.MaxBytes(); size > most {
		return nil, failure{"file_upload_size_restricted", fmt.Sprintf("files can have %d bytes here", most)}
	}
	name := markup.Cut(strings.TrimSpace(c.args["filename"]), 250, "")
	token := rand.Text() + rand.Text()
	hash := sha256.Sum256([]byte(token))
	ctx, id := c.r.Context(), int64(0)
	err = c.Auth.Begin(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT FROM users WHERE user_id = $1 FOR NO KEY UPDATE", c.user.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM slack_uploads WHERE user_id = $1 AND created_at < now() - interval '1 hour'", c.user.ID); err != nil {
			return err
		}
		var begun int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM slack_uploads WHERE user_id = $1", c.user.ID).Scan(&begun); err != nil {
			return err
		}
		if begun >= mostUploads {
			c.w.Header().Set("Retry-After", "60")
			return fail("ratelimited")
		}
		if id, err = files.SetAside(ctx, tx); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO slack_uploads (token_hash, user_id, file_id, name) VALUES ($1, $2, $3, $4)", hash[:], c.user.ID, id, name)
		return err
	})
	if err != nil {
		return nil, err
	}
	return answer{"upload_url": c.site() + uploads + token, "file_id": ID(File, id)}, nil
}

// receive takes the bytes of a file. Whoever has the address may send them: once.
func (s *Service) receive(w http.ResponseWriter, r *http.Request) {
	say := func(status int, text string) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, text)
	}
	hash := sha256.Sum256([]byte(r.PathValue("token")))
	var user, id int64
	var name string
	err := s.DB.QueryRow(r.Context(), `DELETE FROM slack_uploads p USING users u WHERE token_hash = $1 AND p.created_at > now() - interval '1 hour'
		AND u.user_id = p.user_id AND u.active RETURNING p.user_id, p.file_id, p.name`, hash[:]).Scan(&user, &id, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		say(http.StatusNotFound, "This address doesn't work, or not any more.")
		return
	}
	var size int64
	if err == nil {
		r.Body = http.MaxBytesReader(w, r.Body, s.Files.MaxBytes()+1<<20)
		body, kind := io.Reader(r.Body), r.Header.Get("Content-Type")
		// curl and some programs send a form with one file.
		if strings.HasPrefix(kind, "multipart/form-data") {
			body, kind, err = onlyFile(r)
		}
		if err == nil {
			size, err = s.Files.Receive(r.Context(), user, id, name, kind, body)
		}
	}
	var refused *zulipapi.Error
	var f failure
	switch {
	case err == nil:
		say(http.StatusOK, fmt.Sprintf("OK - %d", size))
	case errors.As(err, &refused):
		say(http.StatusBadRequest, refused.Message)
	case errors.As(err, &f):
		say(http.StatusBadRequest, f.why)
	default:
		(&call{Service: s, w: w, r: r}).known(err) // it writes the log
		say(http.StatusInternalServerError, "Something went wrong on the server.")
	}
}

func onlyFile(r *http.Request) (io.Reader, string, error) {
	form, err := r.MultipartReader()
	for err == nil {
		part, next := form.NextPart()
		if next != nil {
			break
		}
		if part.FileName() != "" {
			return part, part.Header.Get("Content-Type"), nil
		}
	}
	return nil, "", failure{why: "The form has no file."}
}

// file is one that the user may open.
type file struct {
	id, owner, size, created int64
	name, kind, path         string
	places                   []string // where the user can read it
	public                   bool
}

// filesSQL finds files that $1 may open: those that they sent, and those in messages that they
// may read. It has places for a condition on the messages, one on the files, and for which of them.
const filesSQL = `WITH mine AS MATERIALIZED (SELECT * FROM readable($1)),
	there AS MATERIALIZED (SELECT mf.file_id FROM message_files mf JOIN messages m USING (message_id) WHERE ` + inMine + `%[1]s),
	hits AS MATERIALIZED (SELECT f.id, count(*) OVER () AS total FROM files f
		WHERE f.path IS NOT NULL AND f.created_at IS NOT NULL AND (f.uploaded_by = $1 OR f.id IN (SELECT file_id FROM there))%[2]s ORDER BY f.id DESC%[3]s)
	SELECT f.id, f.uploaded_by, f.size, extract(epoch FROM f.created_at)::bigint, f.name, f.mime_type, f.path,
		coalesce(x.places, '{}'), coalesce(x.public, false), s.total
	FROM hits s JOIN files f USING (id) CROSS JOIN LATERAL (
		SELECT array_agg(DISTINCT CASE WHEN m.channel_id IS NOT NULL THEN 'C' || m.channel_id WHEN cardinality(o.people) > 2 THEN 'G' || m.conversation_id ELSE 'D' || m.conversation_id END) AS places, bool_or(NOT c.private) AS public
		FROM message_files mf JOIN messages m USING (message_id) LEFT JOIN channels c USING (channel_id) LEFT JOIN conversations o USING (conversation_id)
		WHERE mf.file_id = f.id AND ` + inMine + `) x ORDER BY f.id DESC`

const inMine = `EXISTS (SELECT FROM mine r WHERE r.channel_id = m.channel_id AND m.arrival > r.after AND (r.until IS NULL OR m.arrival <= r.until) OR r.conversation_id = m.conversation_id)`

func (c *call) files(there, where, which string, args ...any) (all []file, total int, err error) {
	rows, err := c.DB.Query(c.r.Context(), fmt.Sprintf(filesSQL, there, where, which), append([]any{c.user.ID}, args...)...)
	if err != nil {
		return nil, 0, err
	}
	all, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (f file, err error) {
		err = row.Scan(&f.id, &f.owner, &f.size, &f.created, &f.name, &f.kind, &f.path, &f.places, &f.public, &total)
		for i, at := range f.places {
			n, _ := strconv.ParseInt(at[1:], 10, 64)
			f.places[i] = ID(Kind(at[0]), n)
		}
		return f, err
	})
	return all, total, err
}

func (c *call) file(id string) (file, error) {
	kind, n, ok := ReadID(id)
	if !ok || kind != File {
		return file{}, fail("file_not_found")
	}
	all, _, err := c.files(" AND mf.file_id = $2", " AND f.id = $2 AND may_open($1, f.id)", "", n)
	if err == nil && len(all) == 0 {
		err = fail("file_not_found")
	}
	if err != nil {
		return file{}, err
	}
	return all[0], nil
}

func (c *call) showFile(f file) answer {
	kind := strings.ToLower(strings.TrimPrefix(path.Ext(f.name), "."))
	mime, _, _ := strings.Cut(f.kind, ";")
	private := c.site() + "/slack/files/" + ID(File, f.id) + "/" + url.PathEscape(f.name)
	out := answer{"id": ID(File, f.id), "created": f.created, "timestamp": f.created, "name": f.name, "title": f.name, "mimetype": mime, "filetype": kind, "pretty_type": strings.ToUpper(kind),
		"user": ID(Person, f.owner), "size": f.size, "mode": "hosted", "is_external": false, "external_type": "", "is_public": f.public, "public_url_shared": false, "editable": false, "display_as_bot": false, "username": "",
		"url_private": private, "url_private_download": private, "permalink": c.site() + files.Address(f.path), "comments_count": 0}
	places := map[byte][]string{'C': {}, 'G': {}, 'D': {}}
	for _, id := range f.places {
		places[id[0]] = append(places[id[0]], id)
	}
	out["channels"], out["groups"], out["ims"] = places['C'], places['G'], places['D']
	return out
}

// attached are the files of messages that the user may read, in a shorter form.
func (c *call) attached(tx pgx.Tx, ids []int64) (map[int64][]answer, error) {
	// In the order of the text. The folder in a path is random, and stands in the address as it is.
	rows, err := tx.Query(c.r.Context(), `SELECT mf.message_id, f.id, f.uploaded_by, f.size, extract(epoch FROM f.created_at)::bigint, f.name, f.mime_type, f.path
		FROM message_files mf JOIN files f ON f.id = mf.file_id JOIN messages m USING (message_id) WHERE mf.message_id = ANY($1) AND f.path IS NOT NULL AND f.created_at IS NOT NULL
		ORDER BY nullif(strpos(m.content, regexp_replace(f.path, '[^/]*$', '')), 0), f.id`, ids)
	if err != nil {
		return nil, err
	}
	all := map[int64][]answer{}
	var id int64
	var f file
	_, err = pgx.ForEachRow(rows, []any{&id, &f.id, &f.owner, &f.size, &f.created, &f.name, &f.kind, &f.path}, func() error {
		one := c.showFile(f)
		for _, name := range []string{"channels", "groups", "ims", "is_public", "comments_count"} {
			delete(one, name)
		}
		all[id] = append(all[id], one)
		return nil
	})
	return all, err
}

func completeUpload(c *call) (answer, error) {
	var sent []struct{ ID, Title string }
	if json.Unmarshal([]byte(c.args["files"]), &sent) != nil || len(sent) == 0 {
		return nil, failure{"invalid_arguments", "files isn't a list of files"}
	}
	var links []string
	for _, one := range sent {
		f, err := c.file(one.ID)
		if err == nil && f.owner != c.user.ID {
			err = fail("file_not_found")
		}
		if err != nil {
			return nil, err
		}
		title := strings.Join(strings.Fields(one.Title), " ")
		if title == "" {
			title = f.name
		}
		links = append(links, "["+markup.Label(title)+"]("+files.Address(f.path)+")")
	}
	c.without("icon_emoji", "icon_url", "username")
	places := c.list("channels")
	if id := c.args["channel_id"]; id != "" {
		places = []string{id}
	}
	if len(places) > 0 {
		c.args["text"] = c.args["initial_comment"]
		content, err := c.content()
		if err != nil {
			return nil, err
		}
		c.withoutParts()
		content = strings.TrimSpace(content + "\n" + strings.Join(links, "\n"))
		for i, id := range places {
			c.args["channel"] = id
			if _, err := c.post(content); err != nil {
				if i > 0 {
					c.warned = append(c.warned, "the files are already in "+strings.Join(places[:i], ", "))
				}
				return nil, err
			}
		}
	}
	shown := []answer{}
	for _, one := range sent {
		f, err := c.file(one.ID)
		if err != nil {
			return nil, err
		}
		out := c.showFile(f)
		if one.Title != "" {
			out["title"] = one.Title
		}
		shown = append(shown, out)
	}
	return answer{"files": shown}, nil
}

func fileInfo(c *call) (answer, error) {
	f, err := c.file(c.args["file"])
	if err != nil {
		return nil, err
	}
	return answer{"file": c.showFile(f), "comments": []any{}, "response_metadata": more("")}, nil
}

// sheet reads page and count, which some methods have instead of a cursor.
func (c *call) sheet(usual, most int) (page, count int, err error) {
	page, count = 1, usual
	for name, into := range map[string]*int{"page": &page, "count": &count} {
		if text := c.args[name]; text != "" {
			if *into, err = strconv.Atoi(text); err != nil || *into < 1 || *into > 1_000_000 {
				return 0, 0, failure{"invalid_arguments", name + " isn't a number above 0"}
			}
		}
	}
	return page, min(count, most), nil
}

func paging(page, count, total int) answer {
	return answer{"count": count, "total": total, "page": page, "pages": (total + count - 1) / count}
}

func fileList(c *call) (answer, error) {
	page, count, err := c.sheet(100, 1000)
	if err != nil {
		return nil, err
	}
	var where []string
	there := ""
	args := []any{count, (page - 1) * count}
	also := func(sql string, value any) {
		args = append(args, value)
		where = append(where, strings.ReplaceAll(sql, "?", "$"+strconv.Itoa(len(args)+1)))
	}
	if c.args["user"] != "" {
		p, err := c.person(c.args["user"])
		if err != nil {
			return nil, err
		}
		also("f.uploaded_by = ?", p.ID)
	}
	if c.args["channel"] != "" {
		p, err := c.place("channel")
		if err != nil {
			return nil, err
		}
		args = append(args, p.ID)
		there = fmt.Sprintf(" AND %s = $%d", map[bool]string{true: "m.channel_id", false: "m.conversation_id"}[p.people == nil], len(args)+1)
		where = append(where, "f.id IN (SELECT file_id FROM there)")
	}
	for name, sign := range map[string]string{"ts_from": ">=", "ts_to": "<="} {
		if text := c.args[name]; text != "" {
			seconds, err := strconv.ParseFloat(text, 64)
			if err != nil || !(seconds >= 0 && seconds < 1e11) {
				return nil, failure{"invalid_arguments", name + " isn't a time"}
			}
			also("f.created_at "+sign+" ?", time.Unix(int64(seconds), 0))
		}
	}
	var kinds []string
	for _, kind := range c.list("types") {
		switch kind {
		case "all":
			kinds = append(kinds, "%")
		case "images":
			kinds = append(kinds, "image/%")
		case "pdfs":
			kinds = append(kinds, "application/pdf%")
		case "zips":
			kinds = append(kinds, "application/zip%", "application/x-zip%")
		case "spaces", "snippets", "gdocs":
			kinds = append(kinds, "") // there are none here
		default:
			return nil, fail("unknown_type")
		}
	}
	if kinds != nil {
		also("f.mime_type LIKE ANY(?)", kinds)
	}
	sql := ""
	if len(where) > 0 {
		sql = " AND " + strings.Join(where, " AND ")
	}
	all, total, err := c.files(there, sql, " LIMIT $2 OFFSET $3", args...)
	if err == nil && len(all) == 0 && page > 1 {
		// After the last page. The number of files comes with the first one.
		args[1] = 0
		_, total, err = c.files(there, sql, " LIMIT $2 OFFSET $3", args...)
	}
	if err != nil {
		return nil, err
	}
	shown := []answer{}
	for _, f := range all {
		shown = append(shown, c.showFile(f))
	}
	return answer{"files": shown, "paging": paging(page, count, total)}, nil
}

// download sends a file to a program, which has a key and no session.
func (s *Service) download(w http.ResponseWriter, r *http.Request) {
	c := &call{Service: s, w: w, r: r, args: map[string]string{}}
	err := c.signIn()
	if err == nil && strings.HasPrefix(c.key, appPrefix) {
		err = fail("not_allowed_token_type")
	}
	var f file
	if err == nil {
		f, err = c.file(r.PathValue("file"))
	}
	if err == nil {
		if err = s.Files.Download(w, r, f.id); errors.Is(err, files.ErrMissing) {
			err = fail("file_not_found")
		}
	}
	if err == nil {
		return
	}
	status := map[string]int{"file_not_found": http.StatusNotFound, "internal_error": http.StatusInternalServerError, "ratelimited": http.StatusTooManyRequests}[c.known(err).name]
	if status == 0 {
		status = http.StatusUnauthorized
	}
	http.Error(w, c.known(err).name, status)
}
