package store_test

import (
	"strings"
	"sync"
	"testing"

	"github.com/occupysaas/whisperwell/internal/store"
	"github.com/occupysaas/whisperwell/internal/store/storetest"
)

func TestServersCanStartTogether(t *testing.T) {
	t.Parallel()
	url := storetest.URL(t)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			db, err := store.Open(t.Context(), url)
			if err != nil {
				t.Error(err)
				return
			}
			db.Close()
		})
	}
	wg.Wait()
}

func TestOpenRefusesNewerDatabase(t *testing.T) {
	t.Parallel()
	url := storetest.URL(t)
	db, err := store.Open(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if current, err := store.Current(t.Context(), db); err != nil || !current {
		t.Errorf("current = %v, %v, want true", current, err)
	}
	if _, err := db.Exec(t.Context(), "INSERT INTO schema_migrations (name) VALUES ('migrations/9999_later.sql')"); err != nil {
		t.Fatal(err)
	}
	if current, err := store.Current(t.Context(), db); err != nil || current {
		t.Errorf("current = %v, %v, want false", current, err)
	}
	again, err := store.Open(t.Context(), url)
	if err == nil {
		again.Close()
		t.Fatal("opened a database from a newer version")
	}
	if !strings.Contains(err.Error(), "newer Whisperwell") {
		t.Errorf("error = %v, want it to mention a newer Whisperwell", err)
	}
}

// Every table that people and administrators change needs its trigger, and the
// history itself must not be changed.
func TestAuditHistory(t *testing.T) {
	t.Parallel()
	db, ctx := storetest.New(t), t.Context()
	for _, sql := range []string{
		"BEGIN; SELECT set_config('whisperwell.actor', '7', true), set_config('whisperwell.actor_name', 'Ada', true), set_config('whisperwell.origin', 'api', true)" +
			"; INSERT INTO users (email, display_name, password_hash) VALUES ('Bo@Example.com', 'Bo', 'secret-hash')" +
			"; UPDATE users SET password_hash = 'other-hash'; UPDATE users SET administrator = true; UPDATE users SET active = false" +
			"; INSERT INTO groups (name) VALUES ('Crew'); INSERT INTO group_members SELECT group_id, user_id FROM groups, users WHERE name = 'Crew'" +
			"; UPDATE sign_in_settings SET passwords = false; INSERT INTO account_domains VALUES ('example.com', 'main')" +
			"; INSERT INTO provider_groups SELECT 'crew', group_id FROM groups WHERE name = 'Crew'" +
			"; INSERT INTO oidc_links SELECT 'https://id.example.com', 'subject', user_id FROM users; COMMIT",
	} {
		if _, err := db.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	var got, email string
	var leaks bool
	if err := db.QueryRow(ctx, `SELECT string_agg(object_type || ' ' || action || ' ' || object_name, ', ' ORDER BY id),
			bool_or(changes::text LIKE '%hash%' OR changes::text LIKE '%@%') FROM audit_entries WHERE actor = '7' AND actor_name = 'Ada'`).Scan(&got, &leaks); err != nil {
		t.Fatal(err)
	}
	const want = "users created Bo, users passwordSet Bo, users promoted Bo, users disabled Bo, groups created Crew, group_members added Crew, " +
		"sign_in_settings changed , account_domains created example.com, provider_groups added Crew, oidc_links added Bo"
	if got != want {
		t.Errorf("history = %s\nwant %s", got, want)
	}
	if leaks {
		t.Error("the history has a hash or an address")
	}
	if err := db.QueryRow(ctx, "SELECT email FROM users").Scan(&email); err != nil || email != "bo@example.com" {
		t.Errorf("email = %q, %v", email, err)
	}
	for _, sql := range []string{"DELETE FROM audit_entries", "UPDATE audit_entries SET actor = ''", "TRUNCATE audit_entries"} {
		if _, err := db.Exec(ctx, sql); err == nil {
			t.Errorf("%s worked", sql)
		}
	}
	if _, err := db.Exec(ctx, "SELECT expire_audit()"); err != nil {
		t.Error(err)
	}
}
