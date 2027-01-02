package files

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestNamesAndLinks(t *testing.T) {
	for _, tt := range []struct{ in, address, display string }{
		{"../../etc/passwd", "passwd", "passwd"},
		{"a b.txt", "a-b.txt", "a b.txt"},
		{"a@b", "ab", "a@b"},
		{"notes.info", "notes.info-file", "notes.info"},
		{"", "uploaded-file", "file"},
		{"a  b", "a-b", "a  b"},
		{"a--b", "a-b", "a--b"},
		{"-secret", "secret", "-secret"},
		{"a-", "a-", "a-"},
	} {
		if got := sanitize(tt.in); got != tt.address {
			t.Errorf("sanitize(%q) = %q, want %q", tt.in, got, tt.address)
		}
		if got := cleanName(tt.in); got != tt.display {
			t.Errorf("cleanName(%q) = %q, want %q", tt.in, got, tt.display)
		}
	}

	const path = "1/ab/ABCDEFGHIJKLMNOPQRSTUVWX/notes.txt"
	link := "/user_uploads/" + path
	origin := "http://127.0.0.1:9"
	// A period can be the end of the name or of the sentence, so both are looked up.
	for _, tt := range []struct {
		text string
		want []string
	}{
		{link, []string{path}},
		{"see " + link + " and " + link, []string{path}},
		{"(" + link + ")", []string{path}},
		{"```\n" + link + "\n```", []string{path}}, // a link in code counts until M3
		{link + "?x=1", []string{path}},
		{link + "#part", []string{path}},
		{link + ".", []string{path + ".", path}},
		{origin + link, []string{path}},
		{"not" + origin + link, nil},
		{"http://127.0.0.1:9.evil" + link, nil},
		{"/user_uploads/download/" + path, nil},
		{"/user_uploads/temporary/abcdefghijklmnopqrstuvwx/" + "notes.txt", nil},
		{"/user_uploads/thumbnail/" + path + "/840x560.webp", nil},
		{"/user_uploads/1/AB/ABCDEFGHIJKLMNOPQRSTUVWX/notes.txt", []string{path}},
	} {
		got := linksIn(tt.text, origin)
		if len(got) != len(tt.want) {
			t.Errorf("links in %q = %v, want %v", tt.text, got, tt.want)
			continue
		}
		for i := range got {
			if got[i] != tt.want[i] {
				t.Errorf("links in %q = %v, want %v", tt.text, got, tt.want)
			}
		}
	}
}

func TestClaimAndSweep(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ctx := t.Context()
	_, path := s.arrive("notes.txt", "hello")
	if _, err := s.lookup(ctx, s.user, path); err != nil {
		t.Fatal(err)
	}
	var other int64
	if err := s.DB.QueryRow(ctx, "INSERT INTO users (email, display_name, password_hash) VALUES ('mei@example.com', 'Mei', '') RETURNING user_id").Scan(&other); err != nil {
		t.Fatal(err)
	}
	// A file someone may not open is the same answer as one that isn't there.
	missing, err := s.lookup(ctx, other, path)
	gone, missingErr := s.lookup(ctx, s.user, "1/ab/ABCDEFGHIJKLMNOPQRSTUVWX/missing.txt")
	if !errors.Is(err, ErrMissing) || !errors.Is(missingErr, ErrMissing) || missing != 0 || gone != 0 {
		t.Fatalf("forbidden %d %v, missing %d %v", missing, err, gone, missingErr)
	}

	msg := s.message("see " + publicURL(path))
	if err := s.inTx(func(tx pgx.Tx) error {
		return s.Claim(ctx, tx, other, msg, `see <a href="`+publicURL(path)+`">it</a>`, "")
	}); err != nil {
		t.Fatal(err)
	}
	if n := s.n("SELECT count(*) FROM message_files"); n != 0 {
		t.Fatalf("%d links after someone else named the file", n)
	}
	if err := s.inTx(func(tx pgx.Tx) error {
		return s.Claim(ctx, tx, s.user, msg, `<a href="`+publicURL(path)+`">it</a> <a href="`+publicURL(path)+`">it</a>`, "")
	}); err != nil {
		t.Fatal(err)
	}
	if n := s.n("SELECT count(*) FROM message_files WHERE message_id = $1", msg); n != 1 {
		t.Fatalf("%d links for one file named twice", n)
	}
	events := s.n("SELECT count(*) FROM events WHERE kind = 'attachment' AND op = 'update'")
	if err := s.inTx(func(tx pgx.Tx) error {
		return s.Claim(ctx, tx, s.user, msg, `<a href="`+publicURL(path)+`">it</a>`, "")
	}); err != nil {
		t.Fatal(err)
	}
	if got := s.n("SELECT count(*) FROM events WHERE kind = 'attachment' AND op = 'update'"); got != events {
		t.Fatalf("%d update events after claiming the same file again, want %d", got, events)
	}

	// The period belongs to the sentence.
	stop := s.message("see " + publicURL(path) + ".")
	if err := s.inTx(func(tx pgx.Tx) error {
		return s.Claim(ctx, tx, s.user, stop, "see "+`<a href="`+publicURL(path)+`">it</a>.`, "")
	}); err != nil {
		t.Fatal(err)
	}
	if n := s.n("SELECT count(*) FROM message_files WHERE message_id = $1", stop); n != 1 {
		t.Fatalf("%d links for a file at the end of a sentence", n)
	}

	// A file kept for something else has no address, so cleanup leaves it.
	kept := s.add("plain.txt", "kept")
	s.age(kept, "6 weeks")
	if err := s.SweepUnused(ctx); err != nil {
		t.Fatal(err)
	}
	if n := s.n("SELECT count(*) FROM files WHERE id = $1", kept); n != 1 {
		t.Fatal("cleanup removed a file that has no address")
	}

	// Claiming while cleanup looks: whoever holds the file keeps it.
	old, oldPath := s.arrive("old.txt", "old")
	s.age(old, "6 weeks")
	hold, err := s.DB.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hold.Exec(ctx, "SELECT id FROM files WHERE id = $1 FOR UPDATE", old); err != nil {
		t.Fatal(err)
	}
	if err := s.SweepUnused(ctx); err != nil {
		t.Fatal(err)
	}
	if n := s.n("SELECT count(*) FROM files WHERE id = $1", old); n != 1 {
		t.Fatal("cleanup took a file that a message was about to use")
	}
	held := s.messageIn(hold, "see "+publicURL(oldPath))
	if _, err := hold.Exec(ctx, "INSERT INTO message_files (message_id, file_id) VALUES ($1, $2)", held, old); err != nil {
		t.Fatal(err)
	}
	if err := hold.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.SweepUnused(ctx); err != nil {
		t.Fatal(err)
	}
	if n := s.n("SELECT count(*) FROM files WHERE id = $1", old); n != 1 {
		t.Fatal("cleanup removed a file that a message has")
	}

	// The file can be deleted while a message is being tied to it. The message
	// then keeps the address as text.
	race, racePath := s.arrive("race.txt", "race")
	raceMsg := s.message("see " + publicURL(racePath))
	release := make(chan struct{})
	var once sync.Once
	letGo := func() { once.Do(func() { close(release) }) }
	t.Cleanup(letGo)
	locked := make(chan error, 1)
	go func() {
		tx, err := s.DB.Begin(ctx)
		if err != nil {
			locked <- err
			return
		}
		if _, err := tx.Exec(ctx, "SELECT id FROM files WHERE id = $1 FOR UPDATE", race); err != nil {
			_ = tx.Rollback(ctx)
			locked <- err
			return
		}
		locked <- nil
		<-release
		if _, err := tx.Exec(ctx, "DELETE FROM files WHERE id = $1", race); err != nil {
			_ = tx.Rollback(ctx)
			locked <- err
			return
		}
		locked <- tx.Commit(ctx)
	}()
	if err := <-locked; err != nil {
		t.Fatal(err)
	}
	claimed := make(chan error, 1)
	go func() {
		claimed <- s.inTx(func(tx pgx.Tx) error {
			return s.Claim(ctx, tx, s.user, raceMsg, `<a href="`+publicURL(racePath)+`">it</a>`, "")
		})
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if s.n("SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND datname = current_database()") > 0 {
			break
		}
		select {
		case err := <-claimed:
			t.Fatalf("claim finished before it waited: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("claim didn't wait for the file")
		}
		time.Sleep(5 * time.Millisecond)
	}
	letGo()
	select {
	case err := <-claimed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("claim didn't finish after the file was deleted")
	}
	if err := <-locked; err != nil {
		t.Fatal(err)
	}
	if n := s.n("SELECT count(*) FROM message_files WHERE message_id = $1", raceMsg); n != 0 {
		t.Fatalf("%d links after the file was deleted first", n)
	}

	// The same thing, one after the other.
	seq, seqPath := s.arrive("seq.txt", "seq")
	seqMsg := s.message("see " + publicURL(seqPath))
	if err := s.Delete(ctx, seq); err != nil {
		t.Fatal(err)
	}
	if err := s.inTx(func(tx pgx.Tx) error {
		return s.Claim(ctx, tx, s.user, seqMsg, `<a href="`+publicURL(seqPath)+`">it</a>`, "")
	}); err != nil {
		t.Fatal(err)
	}
	if n := s.n("SELECT count(*) FROM message_files WHERE message_id = $1", seqMsg); n != 0 {
		t.Fatal("a deleted file was tied to the message")
	}

	// What nobody used, and that is old enough, goes. A new one stays.
	unused, _ := s.arrive("unused.txt", "unused")
	s.age(unused, "6 weeks")
	fresh, _ := s.arrive("fresh.txt", "fresh")
	s.age(fresh, "4 weeks")
	var removed int
	s.Saved = func() { removed++ }
	if err := s.SweepUnused(ctx); err != nil {
		t.Fatal(err)
	}
	if n := s.n("SELECT count(*) FROM files WHERE id = $1", unused); n != 0 || removed != 1 {
		t.Fatalf("unused file count %d, cleanups told %d", n, removed)
	}
	if n := s.n("SELECT count(*) FROM files WHERE id = $1", fresh); n != 1 {
		t.Fatal("cleanup removed a file that is under five weeks")
	}
	if used, sum := s.n("SELECT used FROM file_space"), s.n("SELECT sum(size) FROM files WHERE path IS NOT NULL AND created_at IS NOT NULL"); used != sum || used == 0 {
		t.Fatalf("%d bytes counted, %d there", used, sum)
	}
}

func TestTemporaryAddress(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ctx := t.Context()
	_, path := s.arrive("notes.txt", "hello notes\n")
	mux := http.NewServeMux()
	s.Routes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	client := srv.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	address, err := s.issue(ctx, s.user, path)
	if err != nil {
		t.Fatal(err)
	}
	token, err := url.PathUnescape(strings.TrimPrefix(address, "/user_uploads/temporary/"))
	if err != nil {
		t.Fatal(err)
	}
	token, _, _ = strings.Cut(token, "/")
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 {
		t.Fatalf("token %q: %v", token, err)
	}
	sum := sha256.Sum256(raw)
	var ok bool
	if err := s.DB.QueryRow(ctx, `SELECT token_hash = $1 AND token_hash <> $2 AND length(token_hash) = 32
		AND expires_at > now() + interval '30 seconds' AND expires_at < now() + interval '90 seconds'
		FROM file_links`, sum[:], raw).Scan(&ok); err != nil || !ok {
		t.Fatalf("stored token ok=%v, %v", ok, err)
	}
	for range 2 {
		res, err := client.Get(srv.URL + address)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if res.StatusCode != http.StatusOK || string(body) != "hello notes\n" {
			t.Fatalf("temporary address = %d %q", res.StatusCode, body)
		}
	}
	if n := s.n("SELECT count(*) FROM file_links"); n != 1 {
		t.Fatalf("%d tokens after opening the file twice", n)
	}
	bad := "/user_uploads/temporary/" + token + "/other.txt"
	if res, err := client.Get(srv.URL + bad); err != nil {
		t.Fatal(err)
	} else if body, _ := io.ReadAll(res.Body); res.StatusCode != http.StatusBadRequest || !bytes.Contains(body, []byte("Invalid token")) || bytes.Contains(body, []byte("Invalid filename")) {
		t.Fatalf("wrong name = %d %q", res.StatusCode, body)
	} else {
		_ = res.Body.Close()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, srv.URL+"/user_uploads/temporary/not-a-token/notes.txt", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	head, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusBadRequest || len(head) != 0 || !strings.Contains(res.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("HEAD bad token = %d %q %q", res.StatusCode, res.Header.Get("Content-Type"), head)
	}
	if _, err := s.DB.Exec(ctx, "UPDATE file_links SET expires_at = now() - interval '1 second'"); err != nil {
		t.Fatal(err)
	}
	res, err = client.Get(srv.URL + address)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusBadRequest || s.n("SELECT count(*) FROM file_links") != 1 {
		t.Fatalf("expired token = %d, and %d rows", res.StatusCode, s.n("SELECT count(*) FROM file_links"))
	}
	if err := s.SweepUnused(ctx); err != nil {
		t.Fatal(err)
	}
	if n := s.n("SELECT count(*) FROM file_links"); n != 0 {
		t.Fatalf("%d tokens after cleanup", n)
	}

	address, err = s.issue(ctx, s.user, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(ctx, "UPDATE users SET active = false WHERE user_id = $1", s.user); err != nil {
		t.Fatal(err)
	}
	res, err = client.Get(srv.URL + address)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusBadRequest || !bytes.Contains(body, []byte("Invalid token")) {
		t.Fatalf("deactivated = %d %q", res.StatusCode, body)
	}
}

// arrive stores one finished upload and returns its id and path.
func (s *site) arrive(name, body string) (int64, string) {
	s.t.Helper()
	got, err := s.accept(s.t.Context(), s.user, 0, name, "text/plain", strings.NewReader(body))
	if err != nil {
		s.t.Fatal(err)
	}
	if _, err := s.finish(s.t.Context(), got); err != nil {
		s.t.Fatal(err)
	}
	return got.id, got.path
}

func (s *site) age(id int64, life string) {
	s.t.Helper()
	if _, err := s.DB.Exec(s.t.Context(), "UPDATE files SET created_at = now() - $1::interval WHERE id = $2", life, id); err != nil {
		s.t.Fatal(err)
	}
}

func (s *site) n(sql string, args ...any) int {
	s.t.Helper()
	var n int
	if err := s.DB.QueryRow(s.t.Context(), sql, args...).Scan(&n); err != nil {
		s.t.Fatal(err)
	}
	return n
}

func (s *site) inTx(fn func(pgx.Tx) error) error {
	s.t.Helper()
	tx, err := s.DB.Begin(s.t.Context())
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(s.t.Context()) }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(s.t.Context())
}

func (s *site) message(content string) int64 {
	s.t.Helper()
	tx, err := s.DB.Begin(s.t.Context())
	if err != nil {
		s.t.Fatal(err)
	}
	id := s.messageIn(tx, content)
	if err := tx.Commit(s.t.Context()); err != nil {
		s.t.Fatal(err)
	}
	return id
}

func (s *site) messageIn(tx pgx.Tx, content string) int64 {
	s.t.Helper()
	var conv, id int64
	if err := tx.QueryRow(s.t.Context(), "SELECT conversation_of(ARRAY[$1::bigint])", s.user).Scan(&conv); err != nil {
		s.t.Fatal(err)
	}
	if err := tx.QueryRow(s.t.Context(), "INSERT INTO messages (conversation_id, sender_id, content) VALUES ($1, $2, $3) RETURNING message_id", conv, s.user, content).Scan(&id); err != nil {
		s.t.Fatal(err)
	}
	return id
}
