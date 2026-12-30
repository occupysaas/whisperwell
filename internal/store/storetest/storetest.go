// Package storetest gives tests a database of their own.
package storetest

import (
	"context"
	"crypto/rand"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/whisperwell/internal/store"
)

// URL creates an empty database, dropped when the test ends, and returns its
// address. WHISPERWELL_TEST_DATABASE_URL names a server where databases may be
// created. Without it the test fails, so that CI can't skip these tests.
func URL(t *testing.T) string {
	t.Helper()
	return create(t, "")
}

// New returns a new, migrated database.
func New(t *testing.T) *pgxpool.Pool {
	t.Helper()
	migrated.Do(func() {
		name := "template_" + strings.ToLower(rand.Text())
		admin(t, "CREATE DATABASE "+name)
		db, err := store.Open(t.Context(), address(t, name))
		if err != nil {
			t.Fatal(err)
		}
		db.Close()
		template = name
	})
	if template == "" {
		t.Fatal("the migrations failed: see the first test")
	}
	db, err := store.Open(t.Context(), create(t, " TEMPLATE "+template))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db
}

// Running the migrations takes longer than copying a database. So each package
// runs them once and copies the result. It stays on the server, which CI
// throws away.
var (
	migrated sync.Once
	template string
)

func create(t *testing.T, like string) string {
	t.Helper()
	name := "test_" + strings.ToLower(rand.Text())
	admin(t, "CREATE DATABASE "+name+like)
	t.Cleanup(func() { admin(t, "DROP DATABASE "+name+" WITH (FORCE)") })
	return address(t, name)
}

func address(t *testing.T, name string) string {
	t.Helper()
	server := os.Getenv("WHISPERWELL_TEST_DATABASE_URL")
	if server == "" {
		t.Fatal("WHISPERWELL_TEST_DATABASE_URL is not set. These tests run in GitHub Actions: see CONTRIBUTING.md.")
	}
	u, err := url.Parse(server)
	if err != nil {
		t.Fatal("WHISPERWELL_TEST_DATABASE_URL is not a URL")
	}
	if name != "" {
		u.Path = "/" + name
	}
	return u.String()
}

func admin(t *testing.T, sql string) {
	t.Helper()
	ctx := context.Background() // t.Context() has ended when Cleanup runs
	conn, err := pgx.Connect(ctx, address(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, sql); err != nil {
		t.Fatal(err)
	}
}
