package main

import (
	"io"
	"strings"
	"testing"

	"github.com/occupysaas/whisperwell/internal/s3/s3test"
	"github.com/occupysaas/whisperwell/internal/store/storetest"
)

func TestCheckFiles(t *testing.T) {
	t.Setenv("WHISPERWELL_DATABASE_URL", storetest.URL(t))
	db, err := openStore(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	bucket := s3test.New(t)
	t.Setenv("WHISPERWELL_S3_URL", bucket.URL)
	t.Setenv("WHISPERWELL_S3_REGION", s3test.Region)
	t.Setenv("WHISPERWELL_S3_ACCESS_KEY", s3test.AccessKey)
	t.Setenv("WHISPERWELL_S3_SECRET_KEY", s3test.SecretKey)

	var author int64
	if err := db.QueryRow(t.Context(), "INSERT INTO users (email, display_name, password_hash) VALUES ('ada@example.com', 'Ada', '') RETURNING user_id").Scan(&author); err != nil {
		t.Fatal(err)
	}
	add := func(name, key string) {
		t.Helper()
		var id int64
		if err := db.QueryRow(t.Context(), `INSERT INTO files (uploaded_by, name, mime_type, size, created_at)
			VALUES ($1, $2, 'text/plain', 4, now()) RETURNING id`, author, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(t.Context(), `INSERT INTO file_objects (key, file_id, size, content_type)
			VALUES ($1, $2, 4, 'text/plain')`, key, id); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(t.Context(), "UPDATE files SET storage_key = $2 WHERE id = $1", id, key); err != nil {
			t.Fatal(err)
		}
	}
	add("present.txt", "present-key")
	add("missing.txt", "missing-key")
	bucket.Put("present-key", "text/plain", []byte("here"))

	var out strings.Builder
	err = checkFiles(t.Context(), &out)
	if err == nil || !strings.Contains(err.Error(), "1 of 2") {
		t.Errorf("checkFiles = %v, want one of two missing", err)
	}
	if !strings.Contains(out.String(), "missing.txt") || strings.Contains(out.String(), "present.txt") {
		t.Errorf("checkFiles printed %q", out.String())
	}
	bucket.Put("missing-key", "text/plain", []byte("here"))
	out.Reset()
	if err := checkFiles(t.Context(), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "All 2 files are in storage.") {
		t.Errorf("checkFiles printed %q", out.String())
	}
}

func TestCheckFilesNeedsStorage(t *testing.T) {
	t.Setenv("WHISPERWELL_DATABASE_URL", storetest.URL(t))
	t.Setenv("WHISPERWELL_S3_URL", "")
	t.Setenv("WHISPERWELL_S3_REGION", "")
	t.Setenv("WHISPERWELL_S3_ACCESS_KEY", "")
	t.Setenv("WHISPERWELL_S3_SECRET_KEY", "")
	if err := checkFiles(t.Context(), io.Discard); err == nil || !strings.Contains(err.Error(), "WHISPERWELL_S3_URL") {
		t.Errorf("checkFiles = %v, want an error about WHISPERWELL_S3_URL", err)
	}
}

func TestS3KeepDays(t *testing.T) {
	for _, tt := range []struct {
		text string
		want int
		bad  bool
	}{
		{"", 7, false}, {"10", 10, false}, {"0", 0, true}, {"-1", 0, true}, {"x", 0, true},
	} {
		t.Setenv("WHISPERWELL_S3_KEEP_DAYS", tt.text)
		got, err := s3KeepDays()
		if tt.bad != (err != nil) || got != tt.want {
			t.Errorf("WHISPERWELL_S3_KEEP_DAYS=%q gives %d, %v; want %d, bad=%v", tt.text, got, err, tt.want, tt.bad)
		}
	}
}

func TestWholeMiB(t *testing.T) {
	for _, tt := range []struct {
		text string
		want int
		set  bool
		bad  bool
	}{
		{"", 0, false, false}, {"0", 0, true, false}, {"100", 100, true, false}, {"-1", 0, false, true}, {"x", 0, false, true},
	} {
		t.Setenv("WHISPERWELL_MAX_FILE_MIB", tt.text)
		got, err := wholeMiB("WHISPERWELL_MAX_FILE_MIB")
		if tt.bad != (err != nil) || (got != nil) != tt.set || (got != nil && *got != tt.want) {
			t.Errorf("WHISPERWELL_MAX_FILE_MIB=%q gives %v, %v; want %d set=%v bad=%v", tt.text, got, err, tt.want, tt.set, tt.bad)
		}
	}
}
