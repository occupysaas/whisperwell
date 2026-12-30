package store_test

import (
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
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

// A database from before there were roles keeps its people and its history.
func TestUpgradeToRoles(t *testing.T) {
	t.Parallel()
	url, ctx := storetest.URL(t), t.Context()
	old, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = old.Close(ctx) }()
	first, err := os.ReadFile("migrations/0001_accounts.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		string(first),
		"CREATE TABLE schema_migrations (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())",
		"INSERT INTO schema_migrations (name) VALUES ('migrations/0001_accounts.sql')",
		"INSERT INTO users (email, display_name, password_hash, administrator, active) VALUES ('ada@example.com', 'Ada', 'x', true, true), ('mei@example.com', 'Mei', 'x', false, true), ('dora@example.com', 'Dora', 'x', true, false)",
		"INSERT INTO groups (name) VALUES ('Crew'), ('@role: @Pilots'), ('pilots 2'), (' Pilots'), ('user:'), (repeat('é', 200))",
		"INSERT INTO group_members SELECT group_id, user_id FROM groups, users WHERE name = 'Crew'",
	} {
		if _, err := old.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	db, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var got string
	if err := db.QueryRow(ctx, `SELECT string_agg(display_name || ' ' || role || ' ' || administrator || ' ' || email_visibility || ' ' ||
		(SELECT string_agg(g.name, '+' ORDER BY g.name) FROM group_people p JOIN groups g USING (group_id) WHERE p.user_id = u.user_id), ', ' ORDER BY user_id) FROM users u WHERE active`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "Ada 200 true 3 Crew+role:administrators, Mei 400 false 3 Crew+role:fullmembers+role:members"; got != want {
		t.Errorf("people = %s\nwant %s", got, want)
	}
	if err := db.QueryRow(ctx, `SELECT string_agg(g.name || ' by ' || m.name, ', ' ORDER BY g.group_id) FROM groups g JOIN groups m ON m.group_id = g.can_manage_group WHERE NOT g.system`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	const by = " by role:administrators"
	if want := "Crew" + by + ", Pilots" + by + ", pilots 2" + by + ", Pilots 2" + by + ", group" + by + ", " + strings.Repeat("é", 90) + by; got != want {
		t.Errorf("groups = %s\nwant %s", got, want)
	}
	// Everyone from before channels is in the first one.
	if err := db.QueryRow(ctx, `SELECT string_agg(c.name || ' ' || s.user_id, ', ' ORDER BY s.user_id) FROM subscriptions s JOIN channels c USING (channel_id) WHERE s.active`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "general 1, general 2, general 3"; got != want {
		t.Errorf("subscriptions = %s, want %s", got, want)
	}
	// And reads all of it, unless their account is turned off.
	if err := db.QueryRow(ctx, `SELECT string_agg(user_id || ' after ' || after, ', ' ORDER BY user_id) FROM channel_times WHERE until IS NULL`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "1 after 0, 2 after 0"; got != want {
		t.Errorf("times = %s, want %s", got, want)
	}
	if _, err := db.Exec(ctx, "UPDATE users SET administrator = true"); err == nil {
		t.Error("administrator can still be written, and could disagree with the role")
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
			"; UPDATE users SET password_hash = 'other-hash' WHERE server_bot IS NULL; UPDATE users SET role = 100 WHERE server_bot IS NULL; UPDATE users SET role = 300 WHERE server_bot IS NULL; UPDATE users SET can_create_users = true WHERE server_bot IS NULL; UPDATE users SET active = false WHERE server_bot IS NULL" +
			"; INSERT INTO groups (name, can_add_members_group, can_join_group, can_leave_group, can_manage_group, can_mention_group, can_remove_members_group) SELECT 'Crew', n, n, n, n, n, n FROM system_group('role:nobody') AS n; INSERT INTO group_members SELECT group_id, user_id FROM groups, users WHERE name = 'Crew' AND server_bot IS NULL" +
			"; UPDATE sign_in_settings SET passwords = false; INSERT INTO account_domains VALUES ('example.com', 'main')" +
			"; INSERT INTO provider_groups SELECT 'crew', group_id FROM groups WHERE name = 'Crew'" +
			"; INSERT INTO oidc_links SELECT 'https://id.example.com', 'subject', user_id FROM users WHERE server_bot IS NULL; COMMIT",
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
	const want = "users created Bo, users passwordSet Bo, users promoted Bo, users demoted Bo, users changed Bo, users disabled Bo, groups created Crew, group_members added Crew, " +
		"sign_in_settings changed , account_domains created example.com, provider_groups added Crew, oidc_links added Bo"
	if got != want {
		t.Errorf("history = %s\nwant %s", got, want)
	}
	if leaks {
		t.Error("the history has a hash or an address")
	}
	if err := db.QueryRow(ctx, "SELECT email FROM users WHERE server_bot IS NULL").Scan(&email); err != nil || email != "bo@example.com" {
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
