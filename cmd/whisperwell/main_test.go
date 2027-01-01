package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/occupysaas/whisperwell/internal/store/storetest"
)

func TestRunServesUntilCancelled(t *testing.T) {
	t.Setenv("WHISPERWELL_ADDR", "127.0.0.1:0")
	t.Setenv("WHISPERWELL_DATABASE_URL", storetest.URL(t))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	served := false
	err := run(ctx, func(address string) {
		// The listener is open already, so this waits until run serves.
		go func() {
			defer cancel()
			res, err := http.Get(address + "/healthz")
			if err != nil {
				t.Error(err)
				return
			}
			defer func() { _ = res.Body.Close() }()
			served = res.StatusCode == http.StatusOK
		}()
	})
	if err != nil {
		t.Fatalf("run = %v, want a clean stop", err)
	}
	if !served {
		t.Error("the server didn't answer")
	}
}

func TestRunRefusesBadSettings(t *testing.T) {
	tests := []struct{ name, addr, database, url, want string }{
		{"address", "not an address", "postgres://localhost/x", "", "listen"},
		{"no database", "127.0.0.1:0", "", "", "WHISPERWELL_DATABASE_URL"},
		{"site with a path", "127.0.0.1:0", "postgres://localhost/x", "https://example.com/whisperwell", "WHISPERWELL_URL"},
		{"site without a scheme", "127.0.0.1:0", "postgres://localhost/x", "example.com", "WHISPERWELL_URL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("WHISPERWELL_ADDR", tt.addr)
			t.Setenv("WHISPERWELL_DATABASE_URL", tt.database)
			t.Setenv("WHISPERWELL_URL", tt.url)
			err := run(t.Context(), func(string) { t.Error("it started") })
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("run = %v, want an error about %s", err, tt.want)
			}
		})
	}
}

func TestUnencrypted(t *testing.T) {
	t.Parallel()
	for site, want := range map[string]bool{
		"": false, "https://whisperwell.example.com": false, "http://localhost:8080": false, "http://127.0.0.1:8080": false, "http://[::1]:8080": false,
		"http://whisperwell.example.com": true, "http://192.168.1.5:8080": true, "http://localhost.example.com": true,
	} {
		if got := unencrypted(site); got != want {
			t.Errorf("unencrypted(%q) = %v, want %v", site, got, want)
		}
	}
}

func TestRunRefusesIncompleteProvider(t *testing.T) {
	t.Setenv("WHISPERWELL_ADDR", "127.0.0.1:0")
	t.Setenv("WHISPERWELL_DATABASE_URL", storetest.URL(t))
	t.Setenv("WHISPERWELL_URL", "https://whisperwell.example.com")
	t.Setenv("WHISPERWELL_OIDC_PROVIDERS", "partners")
	t.Setenv("WHISPERWELL_OIDC_PARTNERS_ISSUER", "https://login.example.org")
	t.Setenv("WHISPERWELL_OIDC_PARTNERS_CLIENT_SECRET", "hidden")
	err := run(t.Context(), func(string) { t.Error("it started") })
	if err == nil || !strings.Contains(err.Error(), "WHISPERWELL_OIDC_PARTNERS_CLIENT_ID") || strings.Contains(err.Error(), "hidden") {
		t.Errorf("run = %v, want an error about the client ID without the secret", err)
	}
}

func TestAddUser(t *testing.T) {
	t.Setenv("WHISPERWELL_DATABASE_URL", storetest.URL(t))
	add := func(password string, args ...string) error {
		file := filepath.Join(t.TempDir(), "password")
		if err := os.WriteFile(file, []byte(password+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		in, err := os.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = in.Close() }()
		return addUser(t.Context(), args, in, io.Discard)
	}
	if err := add("a long password", "-email", "ada@example.com", "-name", "Ada", "-admin"); err != nil {
		t.Fatal(err)
	}
	tests := []struct{ name, password, email, display, want string }{
		{"same email in capitals", "a long password", "ADA@example.com", "Ada", "another account"},
		{"short password", "short", "b@example.com", "B", "at least 12"},
		{"bad email", "a long password", "Ada <a@example.com>", "B", "email address"},
		{"no name", "a long password", "b@example.com", " ", "Name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := add(tt.password, "-email", tt.email, "-name", tt.display)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("addUser = %v, want an error about %q", err, tt.want)
			}
		})
	}
}

func TestDemo(t *testing.T) {
	t.Setenv("WHISPERWELL_DATABASE_URL", storetest.URL(t))
	fill := func() (string, error) {
		file := filepath.Join(t.TempDir(), "password")
		if err := os.WriteFile(file, []byte("a long password\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		in, err := os.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = in.Close() }()
		var out strings.Builder
		err = fillDemo(t.Context(), in, &out)
		return out.String(), err
	}
	if out, err := fill(); err != nil || !strings.Contains(out, "ada@example.com") {
		t.Fatalf("fillDemo = %q, %v", out, err)
	}
	if _, err := fill(); err == nil || !strings.Contains(err.Error(), "empty database") {
		t.Errorf("fillDemo again = %v, want a refusal", err)
	}
}

func TestImportZulip(t *testing.T) {
	t.Setenv("WHISPERWELL_DATABASE_URL", storetest.URL(t))
	file := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(file, []byte("a long password\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	do := func(args ...string) (string, error) {
		in, err := os.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = in.Close() }()
		var out strings.Builder
		err = importZulip(t.Context(), args, in, &out)
		return out.String(), err
	}
	const export = "../../internal/imports/testdata/zulip-13.5"
	if _, err := do(); err == nil || !strings.Contains(err.Error(), "name one folder") {
		t.Errorf("without a folder: %v", err)
	}
	if _, err := do("-owner", "nobody@example.com", export); err == nil || !strings.Contains(err.Error(), "no active owner with that address") {
		t.Errorf("another owner: %v", err)
	}
	out, err := do("-owner", "ada@example.com", export)
	if err != nil || !strings.Contains(out, "A password for ada@example.com") || !strings.Contains(out, "29  messages") {
		t.Errorf("importZulip = %q, %v", out, err)
	}
	if _, err := do(export); err == nil {
		t.Error("a second import went through")
	}

	// A server doesn't start on half of an import.
	db, err := openStore(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(t.Context(), "UPDATE imports SET finished_at = NULL"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WHISPERWELL_ADDRESS", "127.0.0.1:0")
	if err := run(t.Context(), func(string) { t.Error("the server started") }); err == nil || !strings.Contains(err.Error(), "isn't finished") {
		t.Errorf("run = %v", err)
	}
}

func TestExport(t *testing.T) {
	t.Setenv("WHISPERWELL_DATABASE_URL", storetest.URL(t))
	name := filepath.Join(t.TempDir(), "export.tar.gz")
	out, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = out.Close() }()
	if err := export(t.Context(), name, out); err != nil {
		t.Fatal(err)
	}
	made, err := os.Stat(name)
	if err != nil || made.Mode().Perm() != 0o600 || made.Size() == 0 {
		t.Errorf("made %v, %v", made, err)
	}
	if err := export(t.Context(), name, out); !errors.Is(err, os.ErrExist) {
		t.Errorf("over an older one: %v", err)
	}
	// On the standard output there is the archive and nothing else.
	if err := out.Truncate(0); err != nil {
		t.Fatal(err)
	}
	if _, err := out.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	if err := export(t.Context(), "-", out); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out.Name())
	if err != nil || len(data) < 2 || data[0] != 0x1f || data[1] != 0x8b {
		t.Errorf("the output begins with %.20q, %v", data, err)
	}
	// Nothing stays of one that failed.
	stopped, stop := context.WithCancel(t.Context())
	stop()
	other := name + "2"
	if err := export(stopped, other, out); err == nil {
		t.Error("it went on without a database")
	}
	if _, err := os.Stat(other); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("half a file: %v", err)
	}
}
