package files

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"testing/iotest"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/whisperwell/internal/s3"
	"github.com/occupysaas/whisperwell/internal/s3/s3test"
	"github.com/occupysaas/whisperwell/internal/store/storetest"
)

// site is a database with one person, and a bucket that files can move to.
type site struct {
	*Service
	t      *testing.T
	user   int64
	bucket *s3test.Server
}

func client(t *testing.T, url string) *s3.Client {
	t.Helper()
	c, err := s3.New(s3.Config{URL: url, Region: s3test.Region, AccessKey: s3test.AccessKey, SecretKey: s3test.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func newSite(t *testing.T) *site {
	t.Helper()
	db := storetest.New(t)
	s := &site{t: t, bucket: s3test.New(t)}
	s.Service = &Service{DB: db, Store: client(t, s.bucket.URL), KeepDays: 7}
	if err := db.QueryRow(t.Context(), "INSERT INTO users (email, display_name, password_hash) VALUES ('ada@example.com', 'Ada', '') RETURNING user_id").Scan(&s.user); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s *site) add(name, content string) int64 {
	s.t.Helper()
	id, err := s.Add(s.t.Context(), s.user, name, "text/plain", strings.NewReader(content), 8<<20)
	if err != nil {
		s.t.Fatal(err)
	}
	return id
}

func (s *site) read(id int64) string {
	s.t.Helper()
	f, err := s.Open(s.t.Context(), id)
	if err != nil {
		s.t.Fatal(err)
	}
	data, err := io.ReadAll(f)
	if err != nil {
		s.t.Fatal(err)
	}
	return string(data)
}

func (s *site) count(want int, what string) {
	s.t.Helper()
	count(s.t, s.DB, want, what)
}

func count(t *testing.T, db *pgxpool.Pool, want int, what string) {
	t.Helper()
	var n int
	if err := db.QueryRow(t.Context(), "SELECT count(*) FROM "+what).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != want {
		t.Errorf("%d %s, want %d", n, what, want)
	}
}

func (s *site) exec(sql string) {
	s.t.Helper()
	if _, err := s.DB.Exec(s.t.Context(), sql); err != nil {
		s.t.Fatal(err)
	}
}

func (s *site) move() {
	s.t.Helper()
	if err := s.MoveDue(s.t.Context()); err != nil {
		s.t.Fatal(err)
	}
}

func (s *site) sweep() {
	s.t.Helper()
	if err := s.Sweep(s.t.Context()); err != nil {
		s.t.Fatal(err)
	}
}

func (s *site) objects(want int) {
	s.t.Helper()
	if n := len(s.bucket.Objects()); n != want {
		s.t.Errorf("%d objects in the bucket, want %d", n, want)
	}
}

func TestFilesMove(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	content := strings.Repeat("0123456789abcdef", 160<<10) // two and a half pieces
	id := s.add(`C:\notes\long.txt`, content)
	f, err := s.Open(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if f.Name != "long.txt" || f.Type != "text/plain" || f.Size != int64(len(content)) {
		t.Errorf("file = %q %q %d", f.Name, f.Type, f.Size)
	}
	// The file moves while someone reads it.
	start := make([]byte, 100)
	if _, err := io.ReadFull(f, start); err != nil {
		t.Fatal(err)
	}
	s.move()
	s.objects(1)
	s.count(0, "file_pieces")
	rest, err := io.ReadAll(f)
	if err != nil || string(start)+string(rest) != content {
		t.Errorf("read %d bytes, %v, want the whole file", len(start)+len(rest), err)
	}
	if s.read(id) != content {
		t.Error("the file changed in the bucket")
	}
	if _, err := f.Seek(-3, io.SeekEnd); err != nil {
		t.Fatal(err)
	}
	if end, err := io.ReadAll(f); err != nil || string(end) != "def" {
		t.Errorf("the end = %q, %v", end, err)
	}
}

func TestRefusedUploadsLeaveNothing(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	for name, tt := range map[string]struct {
		src  io.Reader
		want error
	}{
		"too large": {bytes.NewReader(make([]byte, 3<<20)), ErrTooLarge},
		"broken":    {io.MultiReader(bytes.NewReader(make([]byte, 1<<20)), iotest.ErrReader(io.ErrUnexpectedEOF)), ErrBroken},
	} {
		if _, err := s.Add(t.Context(), s.user, "a", "text/plain", tt.src, 2<<20); !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, want %v", name, err, tt.want)
		}
	}
	s.count(0, "files")
	s.count(0, "file_pieces")
	if _, err := s.Open(t.Context(), 1); !errors.Is(err, ErrMissing) {
		t.Errorf("Open = %v, want ErrMissing", err)
	}

	// One whose server stopped can't be opened, and goes after a day.
	s.exec("INSERT INTO files (uploaded_by, name, started_at) SELECT user_id, name, now() - age FROM users, (VALUES ('old', interval '25 hours'), ('new', interval '0')) f (name, age) WHERE server_bot IS NULL")
	if err := s.Forget(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.count(1, "files")
}

func TestTypes(t *testing.T) {
	t.Parallel()
	png := "\x89PNG\r\n\x1a\n"
	for _, tt := range []struct{ start, declared, want string }{
		{png, "text/html", "image/png"},
		{"<html>", "image/png", "application/octet-stream"}, // not an image, whatever the sender says
		{"hello", "", "text/plain"},
		{"PK", "application/vnd.oasis.opendocument.text", "application/vnd.oasis.opendocument.text"},
	} {
		if got := typeOf([]byte(tt.start), tt.declared); got != tt.want {
			t.Errorf("typeOf(%q, %q) = %q, want %q", tt.start, tt.declared, got, tt.want)
		}
	}
	if got := cleanName("../a\u202egnp.exe\n"); got != "agnp.exe" {
		t.Errorf("cleanName = %q", got)
	}
	if got := cleanName(strings.Repeat("a", 300) + ".txt"); len(got) != 255 || !strings.HasSuffix(got, ".txt") {
		t.Errorf("a long name became %q", got)
	}
}

// An export can be larger than the memory that a move takes.
func TestExportsStayInTheDatabase(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	id := s.add("export.tar.gz", "all of it")
	s.exec("INSERT INTO exports (kind, requested_by, started_at, file_id) SELECT 'public', uploaded_by, now(), id FROM files")
	s.add("a.txt", "hello")
	s.move()
	s.objects(1)
	s.count(1, "files WHERE storage_key IS NULL")
	if got := s.read(id); got != "all of it" {
		t.Errorf("content = %q", got)
	}
}

func TestStorageFailureKeepsFileInDatabase(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	id := s.add("a.txt", "hello")
	// The object arrives, but the check that it did fails.
	s.bucket.Fail("", "500")
	if err := s.MoveDue(t.Context()); err == nil {
		t.Fatal("a failed check gave no error")
	}
	s.count(1, "file_pieces")
	s.count(1, "files WHERE storage_key IS NULL")
	if got := s.read(id); got != "hello" {
		t.Errorf("content = %q", got)
	}
	s.move()
	s.objects(1)
	s.count(0, "file_pieces")

	// A store that fails leaves nothing in the bucket.
	second := s.add("b.txt", "world")
	s.bucket.Fail("500")
	if err := s.MoveDue(t.Context()); err == nil {
		t.Fatal("a failed store gave no error")
	}
	s.objects(1)
	s.move()
	s.objects(2)
	if got := s.read(second); got != "world" {
		t.Errorf("content = %q", got)
	}
}

func TestHalfMovedObjectIsDeletedLater(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	id := s.add("a.txt", "half")
	s.bucket.Fail("", "500")
	if err := s.MoveDue(t.Context()); err == nil {
		t.Fatal("a failed check gave no error")
	}
	s.exec("UPDATE file_objects SET created_at = now() - interval '6 days'")
	s.sweep()
	s.objects(1)
	s.exec("UPDATE file_objects SET created_at = now() - interval '8 days'")
	s.sweep()
	s.objects(0)
	s.count(0, "file_objects")
	s.move()
	if got := s.read(id); got != "half" {
		t.Errorf("content = %q", got)
	}
}

func TestDeletedFilesWaitSevenDays(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	id := s.add("a.txt", "bye")
	s.move()
	if err := s.Delete(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(t.Context(), id); !errors.Is(err, ErrMissing) {
		t.Errorf("deleting again = %v, want ErrMissing", err)
	}
	s.exec("UPDATE file_objects SET orphaned_at = now() - interval '6 days'")
	s.sweep()
	s.objects(1)
	s.exec("UPDATE file_objects SET orphaned_at = now() - interval '8 days'")
	s.bucket.Fail("500")
	if err := s.Sweep(t.Context()); err == nil {
		t.Fatal("a failed delete gave no error")
	}
	s.count(1, "file_objects")
	s.sweep()
	s.objects(0)
	s.count(0, "file_objects")
}

func TestTwoServersMoveFiles(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	contents := []string{"one", "two", "three", "four", "five"}
	for _, content := range contents {
		s.add(content, content)
	}
	second := &Service{DB: s.DB, Store: client(t, s.bucket.URL), KeepDays: 7}
	var wg sync.WaitGroup
	for _, service := range []*Service{s.Service, second} {
		wg.Go(func() {
			if err := service.MoveDue(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	s.objects(len(contents))
	s.count(0, "file_pieces")
	s.count(len(contents), "file_objects WHERE file_id IS NOT NULL AND orphaned_at IS NULL")
}
