package s3

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/occupysaas/whisperwell/internal/s3/s3test"
)

func clientFor(t *testing.T, address string) *Client {
	t.Helper()
	c, err := New(Config{URL: address, Region: s3test.Region, AccessKey: s3test.AccessKey, SecretKey: s3test.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRoundTrip(t *testing.T) {
	t.Parallel()
	for _, style := range []struct {
		name    string
		address func(*s3test.Server) string
	}{
		{"path style", func(s *s3test.Server) string { return s.URL }},
		{"virtual-hosted style", func(s *s3test.Server) string { return s.VirtualURL }},
	} {
		t.Run(style.name, func(t *testing.T) {
			t.Parallel()
			server := s3test.New(t)
			client := clientFor(t, style.address(server))
			ctx := t.Context()
			data := []byte("hello, world")
			if err := client.Store(ctx, "notes.txt", "text/plain", int64(len(data)), bytes.NewReader(data)); err != nil {
				t.Fatal(err)
			}
			obj, ok := server.Object("notes.txt")
			if !ok || obj.ContentType != "text/plain" || !bytes.Equal(obj.Data, data) {
				t.Fatalf("stored object = %+v, %v", obj, ok)
			}
			if exists, err := client.Exists(ctx, "notes.txt"); err != nil || !exists {
				t.Fatalf("exists = %v, %v", exists, err)
			}
			read, err := client.Read(ctx, "notes.txt", "")
			if err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(read)
			read.Close()
			if err != nil || !bytes.Equal(got, data) {
				t.Fatalf("read = %q, %v", got, err)
			}
			part, err := client.Read(ctx, "notes.txt", "bytes=2-4")
			if err != nil {
				t.Fatal(err)
			}
			got, err = io.ReadAll(part)
			part.Close()
			if err != nil || string(got) != "llo" {
				t.Fatalf("range = %q, %v", got, err)
			}
			if err := client.Delete(ctx, "notes.txt"); err != nil {
				t.Fatal(err)
			}
			if _, ok := server.Object("notes.txt"); ok {
				t.Fatal("the object is still there after delete")
			}
			if exists, err := client.Exists(ctx, "notes.txt"); err != nil || exists {
				t.Fatalf("exists after delete = %v, %v", exists, err)
			}
			if err := client.Delete(ctx, "notes.txt"); err != nil {
				t.Fatalf("second delete = %v", err)
			}
			if _, err := client.Read(ctx, "notes.txt", ""); err == nil {
				t.Fatal("a deleted object could still be read")
			} else {
				var e *Error
				if !errors.As(err, &e) || e.Status != http.StatusNotFound || e.Code != "NoSuchKey" {
					t.Fatalf("read after delete = %v", err)
				}
			}
		})
	}
}

func TestKeyEncoding(t *testing.T) {
	t.Parallel()
	server := s3test.New(t)
	client := clientFor(t, server.URL)
	ctx := t.Context()
	for _, key := range []string{"two words.txt", "café/два файла.txt", "test$file.text"} {
		data := []byte("for " + key)
		if err := client.Store(ctx, key, "text/plain", int64(len(data)), bytes.NewReader(data)); err != nil {
			t.Fatalf("store %q: %v", key, err)
		}
		obj, ok := server.Object(key)
		if !ok || !bytes.Equal(obj.Data, data) {
			t.Fatalf("object %q = %+v, %v", key, obj, ok)
		}
		if exists, err := client.Exists(ctx, key); err != nil || !exists {
			t.Fatalf("exists %q = %v, %v", key, exists, err)
		}
		read, err := client.Read(ctx, key, "")
		if err != nil {
			t.Fatalf("read %q: %v", key, err)
		}
		got, err := io.ReadAll(read)
		read.Close()
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("read %q = %q, %v", key, got, err)
		}
		if err := client.Delete(ctx, key); err != nil {
			t.Fatalf("delete %q: %v", key, err)
		}
	}
}

func TestWrongSignature(t *testing.T) {
	t.Parallel()
	server := s3test.New(t)
	ctx := t.Context()
	data := []byte("hello")
	if err := clientFor(t, server.URL).Store(ctx, "notes.txt", "text/plain", int64(len(data)), bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		cfg  Config
	}{
		{"wrong secret", Config{URL: server.URL, Region: s3test.Region, AccessKey: s3test.AccessKey, SecretKey: "wrong-secret"}},
		{"wrong access key", Config{URL: server.URL, Region: s3test.Region, AccessKey: "wrong-key", SecretKey: s3test.SecretKey}},
		{"wrong region", Config{URL: server.URL, Region: "eu-west-1", AccessKey: s3test.AccessKey, SecretKey: s3test.SecretKey}},
	} {
		t.Run(c.name, func(t *testing.T) {
			client, err := New(c.cfg)
			if err != nil {
				t.Fatal(err)
			}
			_, err = client.Read(ctx, "notes.txt", "")
			var e *Error
			if !errors.As(err, &e) || e.Status != http.StatusForbidden || e.Code != "SignatureDoesNotMatch" {
				t.Fatalf("read = %v", err)
			}
			if strings.Contains(err.Error(), c.cfg.SecretKey) || strings.Contains(err.Error(), c.cfg.AccessKey) {
				t.Errorf("the error names a credential: %v", err)
			}
			err = client.Store(ctx, "other.txt", "text/plain", int64(len(data)), bytes.NewReader(data))
			if !errors.As(err, &e) || e.Status != http.StatusForbidden || e.Code != "SignatureDoesNotMatch" {
				t.Fatalf("store = %v", err)
			}
			if _, ok := server.Object("other.txt"); ok {
				t.Fatal("the wrong signature stored an object")
			}
		})
	}
}

func TestStorageErrors(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, answer, code string
		status             int
	}{
		{"forbidden", "403", "AccessDenied", http.StatusForbidden},
		{"server error", "500", "InternalError", http.StatusInternalServerError},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			server := s3test.New(t)
			server.Fail(c.answer)
			client := clientFor(t, server.URL)
			err := client.Store(t.Context(), "notes.txt", "text/plain", 5, strings.NewReader("hello"))
			var e *Error
			if !errors.As(err, &e) || e.Status != c.status || e.Code != c.code || e.Message == "" {
				t.Fatalf("store = %v", err)
			}
			if strings.Contains(err.Error(), s3test.SecretKey) || strings.Contains(err.Error(), s3test.AccessKey) {
				t.Errorf("the error names a credential: %v", err)
			}
		})
	}
}

func TestFailAfterSuccess(t *testing.T) {
	t.Parallel()
	server := s3test.New(t)
	client := clientFor(t, server.URL)
	ctx := t.Context()
	data := []byte("hello")
	server.Fail("", "500")
	if err := client.Store(ctx, "notes.txt", "text/plain", int64(len(data)), bytes.NewReader(data)); err != nil {
		t.Fatalf("the first request failed: %v", err)
	}
	exists, err := client.Exists(ctx, "notes.txt")
	var e *Error
	if !errors.As(err, &e) || e.Status != http.StatusInternalServerError {
		t.Fatalf("the second request = %v, %v", exists, err)
	}
	if exists {
		t.Error("exists answered true on an error")
	}
}

func TestDrop(t *testing.T) {
	t.Parallel()
	server := s3test.New(t)
	server.Fail("drop")
	client := clientFor(t, server.URL)
	err := client.Store(t.Context(), "notes.txt", "text/plain", 5, strings.NewReader("hello"))
	if err == nil {
		t.Fatal("a dropped connection gave no error")
	}
	var e *Error
	if errors.As(err, &e) {
		t.Errorf("a dropped connection gave an HTTP error: %v", err)
	}
}

func TestStoreChecks(t *testing.T) {
	t.Parallel()
	server := s3test.New(t)
	client := clientFor(t, server.URL)
	ctx := t.Context()
	if err := client.Store(ctx, "notes.txt", "text/plain", 5, strings.NewReader("hello!")); err == nil {
		t.Error("a file with too many bytes was stored")
	}
	if _, ok := server.Object("notes.txt"); ok {
		t.Error("the file was stored")
	}
	if err := client.Store(ctx, "", "text/plain", 0, strings.NewReader("")); err == nil {
		t.Error("a file with an empty key was stored")
	}
	if _, err := client.Read(ctx, "", ""); err == nil {
		t.Error("an empty key was read")
	}
}

func TestRedirectNotFollowed(t *testing.T) {
	t.Parallel()
	var target atomic.Int64
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		target.Add(1)
	}))
	t.Cleanup(elsewhere.Close)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL, http.StatusFound)
	}))
	t.Cleanup(server.Close)
	client := clientFor(t, server.URL+"/bucket")
	err := client.Store(t.Context(), "notes.txt", "text/plain", 5, strings.NewReader("hello"))
	var e *Error
	if !errors.As(err, &e) || e.Status != http.StatusFound {
		t.Fatalf("store = %v", err)
	}
	if target.Load() != 0 {
		t.Fatal("the client followed the redirect")
	}
}

func TestSize(t *testing.T) {
	t.Parallel()
	server := s3test.New(t)
	client := clientFor(t, server.URL)
	ctx := t.Context()
	data := []byte("hello")
	if err := client.Store(ctx, "notes.txt", "text/plain", int64(len(data)), bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	if size, found, err := client.Size(ctx, "notes.txt"); err != nil || !found || size != int64(len(data)) {
		t.Fatalf("size = %d, %v, %v", size, found, err)
	}
	if size, found, err := client.Size(ctx, "missing.txt"); err != nil || found || size != 0 {
		t.Fatalf("missing size = %d, %v, %v", size, found, err)
	}
	server.Fail("500")
	if _, _, err := client.Size(ctx, "notes.txt"); err == nil {
		t.Fatal("a failed size request gave no error")
	}
}

func TestNew(t *testing.T) {
	t.Parallel()
	if c, err := New(Config{}); c != nil || err != nil {
		t.Errorf("New with no settings = %v, %v", c, err)
	}
	if _, err := New(Config{Region: "us-east-1"}); err == nil {
		t.Error("New with only a region gave no error")
	}
	good := Config{URL: "https://s3.example.com/bucket", Region: "us-east-1", AccessKey: "key", SecretKey: "secret"}
	if _, err := New(good); err != nil {
		t.Errorf("path style: %v", err)
	}
	good.URL = "https://bucket.s3.example.com"
	if _, err := New(good); err != nil {
		t.Errorf("virtual-hosted style: %v", err)
	}
	for _, address := range []string{
		"http://s3.example.com/bucket",
		"ftp://s3.example.com/bucket",
		"https://s3.example.com/a/b",
		"https://user@s3.example.com/bucket",
		"https://s3.example.com/bucket?x=1",
	} {
		good.URL = address
		if _, err := New(good); err == nil {
			t.Errorf("%s gave no error", address)
		}
	}
	good.URL = "http://127.0.0.1:9000/bucket"
	if _, err := New(good); err != nil {
		t.Errorf("loopback: %v", err)
	}
}

func TestIgnoredRange(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "whole object") }))
	t.Cleanup(server.Close)
	client := clientFor(t, server.URL)
	if body, err := client.Read(t.Context(), "a", "bytes=6-8"); err == nil {
		body.Close()
		t.Error("the start of the object was taken for its middle")
	}
	body, err := client.Read(t.Context(), "a", "bytes=0-4")
	if err != nil {
		t.Fatal(err)
	}
	body.Close()
}
