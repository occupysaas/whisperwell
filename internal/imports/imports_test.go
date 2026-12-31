package imports

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/whisperwell/internal/files"
	"github.com/occupysaas/whisperwell/internal/store/storetest"
)

const folder = "testdata/zulip-13.5"

func newImport(db *pgxpool.Pool, from string) *Import {
	return &Import{DB: db, Files: &files.Service{DB: db}, Folder: from, Out: io.Discard, Password: func(string) (string, error) { return "a made-up password", nil }}
}

// everything is what the tables have, without what is random or the time of the import.
func everything(t *testing.T, db *pgxpool.Pool) string {
	t.Helper()
	rows, err := db.Query(t.Context(), `SELECT relname FROM pg_class WHERE relkind = 'r' AND relnamespace = 'public'::regnamespace
		AND relname NOT IN ('imports', 'schema_migrations', 'event_log', 'user_pictures') ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, name := range tables {
		var text string
		err := db.QueryRow(t.Context(), fmt.Sprintf(`SELECT coalesce(string_agg(line, E'\n' ORDER BY line), '') FROM
			(SELECT (to_jsonb(t) - '{id,file_id,started_at,password_hash,revision,reaction_id,submessage_id,added}'::text[])::text AS line FROM %s t) x`, pgx.Identifier{name}.Sanitize())).Scan(&text)
		if err != nil {
			t.Fatal(err)
		}
		if name == "users" { // our stand-ins for Zulip's own bots are made now
			text = regexp.MustCompile(`(@whisperwell\.invalid".*"created_at": ")[^"]*`).ReplaceAllString(text, "$1")
		}
		fmt.Fprintf(&b, "%s\n%s\n", name, text)
	}
	return b.String()
}

// An import that stops after each step ends as one that doesn't.
func TestGoingOn(t *testing.T) {
	t.Parallel()
	whole, parts := storetest.New(t), storetest.New(t)
	if err := newImport(whole, folder).Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	for n := range 6 {
		if unfinished, err := Unfinished(t.Context(), parts); err != nil || unfinished != (n > 0) {
			t.Fatalf("after %d steps, unfinished is %t: %v", n, unfinished, err)
		}
		one := newImport(parts, folder)
		one.stopAfter = 1
		if err := one.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if unfinished, err := Unfinished(t.Context(), parts); err != nil || unfinished {
		t.Fatalf("it isn't finished: %v", err)
	}
	if a, b := everything(t, whole), everything(t, parts); a != b {
		x, y := strings.Split(a, "\n"), strings.Split(b, "\n")
		for _, line := range x {
			if !slices.Contains(y, line) {
				t.Errorf("only at once: %s", line)
			}
		}
		for _, line := range y {
			if !slices.Contains(x, line) {
				t.Errorf("only in steps: %s", line)
			}
		}
	}
	err := newImport(parts, folder).Run(t.Context())
	if err == nil || !strings.Contains(err.Error(), "it's finished") {
		t.Errorf("a second import: %v", err)
	}
}

// The triggers that are off during the import would make the same tables. So whatever they
// keep has to agree with what they would make from the rest now.
func TestWhatTriggersKeep(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	if err := newImport(db, folder).Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	for what, sql := range map[string]string{
		"people of conversations": `SELECT count(*) FROM (SELECT conversation_id, unnest(people) FROM conversations EXCEPT SELECT conversation_id, user_id FROM conversation_people) x`,
		"others in conversations": `SELECT count(*) FROM (SELECT conversation_id, user_id FROM conversation_people EXCEPT SELECT conversation_id, unnest(people) FROM conversations) x`,
		"readers":                 "SELECT count(*) FROM users FULL JOIN readers USING (user_id) WHERE users.email IS NULL OR readers IS NULL",
		"times of people inside": `SELECT count(*) FROM subscriptions s JOIN users u USING (user_id) WHERE (s.active AND u.active) <>
			EXISTS (SELECT FROM channel_times t WHERE t.user_id = s.user_id AND t.channel_id = s.channel_id AND t.until IS NULL)`,
		"times one in another": `SELECT count(*) FROM channel_times a JOIN channel_times b USING (user_id, channel_id) WHERE a.after < b.after AND coalesce(a.until, 1e18) > b.after`,
		"ranges without an unread message between them": `SELECT count(*) FROM (SELECT *, lead(first) OVER (PARTITION BY user_id, place ORDER BY first) AS next FROM read_ranges) r
			WHERE next IS NOT NULL AND NOT any_between(place, last, next)`,
		"ranges of people who aren't there": `SELECT count(*) FROM read_ranges r WHERE place % 2 = 0 AND NOT EXISTS (SELECT FROM subscriptions s WHERE s.user_id = r.user_id AND s.channel_id = r.place / 2 AND s.active)`,
		"space of files":                    "SELECT used - (SELECT sum(size) FROM files WHERE path IS NOT NULL) FROM file_space",
		"days":                              "SELECT (SELECT sum(messages) FROM channel_days) - (SELECT count(*) FROM messages WHERE channel_id IS NOT NULL)",
		"events":                            "SELECT count(*) FROM events",
		"triggers off":                      "SELECT count(*) FROM pg_trigger WHERE NOT tgisinternal AND tgenabled = 'D'",
		"next message":                      "SELECT nextval('message_numbers') - max(message_id) - 1 FROM messages",
	} {
		var n int64
		if err := db.QueryRow(t.Context(), sql).Scan(&n); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if n != 0 {
			t.Errorf("%s: %d", what, n)
		}
	}
	// New rows get numbers after Zulip's.
	if _, err := db.Exec(t.Context(), "INSERT INTO users (email, display_name, password_hash) VALUES ('new@example.com', 'New', '')"); err != nil {
		t.Error(err)
	}
	if _, err := db.Exec(t.Context(), "SELECT conversation_of(ARRAY[14, 19]::bigint[])"); err != nil {
		t.Error(err)
	}
}

// changed is a copy of the export with something else in one of its files.
func changed(t *testing.T, file string, change func(map[string]any)) string {
	t.Helper()
	to := t.TempDir()
	if err := os.CopyFS(to, os.DirFS(folder)); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(to, file)
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	all := map[string]any{}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if err := d.Decode(&all); err != nil {
		t.Fatal(err)
	}
	change(all)
	if data, err = json.Marshal(all); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return to
}

func rowsOf(all map[string]any, table string) []map[string]any {
	rows := []map[string]any{}
	for _, one := range all[table].([]any) {
		rows = append(rows, one.(map[string]any))
	}
	return rows
}

func TestBrokenExports(t *testing.T) {
	t.Parallel()
	const secret = "A made-up secret"
	for _, one := range []struct {
		name, file string
		change     func(map[string]any)
		says       string
	}{
		{"another version", "migration_status.json", func(all map[string]any) { all["zulip_version"] = "12.0" }, `Zulip "12.0"`},
		{"a missing field", "realm.json", func(all map[string]any) { delete(rowsOf(all, "zerver_stream")[0], "invite_only") }, "zerver_stream: invite_only of number 6 is missing"},
		{"a wrong type", "messages-000001.json", func(all map[string]any) { rowsOf(all, "zerver_message")[0]["content"] = []string{secret} }, "content of number 31 has the wrong type"},
		{"a missing row", "messages-000001.json", func(all map[string]any) { all["zerver_message"] = all["zerver_message"].([]any)[1:] }, "The export isn't complete"},
		{"nobody's message", "messages-000001.json", func(all map[string]any) { rowsOf(all, "zerver_message")[8]["sender"] = 999 }, "a person who isn't in the export"},
		{"a place that isn't there", "messages-000001.json", func(all map[string]any) { rowsOf(all, "zerver_message")[8]["recipient"] = 999 }, "recipient of number 39 isn't in the export"},
		{"a group that isn't there", "realm.json", func(all map[string]any) { rowsOf(all, "zerver_stream")[1]["can_send_message_group"] = 999 }, "a group that isn't in the export"},
		{"a name that is too long", "realm.json", func(all map[string]any) {
			rowsOf(all, "zerver_stream")[1]["name"] = secret + strings.Repeat("x", 60)
		}, "channels_name_check"},
		{"no owner", "realm.json", func(all map[string]any) { rowsOf(all, "zerver_userprofile")[0]["role"] = 200 }, "no active owner"},
	} {
		t.Run(one.name, func(t *testing.T) {
			t.Parallel()
			err := newImport(storetest.New(t), changed(t, one.file, one.change)).Run(t.Context())
			if err == nil || !strings.Contains(err.Error(), one.says) {
				t.Errorf("it says %v, not %s", err, one.says)
			}
			if err != nil && strings.Contains(err.Error(), secret) {
				t.Errorf("the error has data of the export: %v", err)
			}
		})
	}
}

// A file outside of the folder isn't read, whatever the export says.
func TestFilesElsewhere(t *testing.T) {
	t.Parallel()
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{"up": "../../../../../../../../etc/passwd", "link": "3/97/mT6HXeEZTyhOCQpwyYlb3eM3/link"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			db := storetest.New(t)
			from := changed(t, "attachment.json", func(all map[string]any) { rowsOf(all, "zerver_attachment")[0]["path_id"] = path })
			if err := os.Symlink(secret, filepath.Join(from, "uploads/3/97/mT6HXeEZTyhOCQpwyYlb3eM3/link")); err != nil {
				t.Fatal(err)
			}
			err := newImport(db, from).Run(t.Context())
			if name == "link" && err == nil {
				t.Error("a link to another folder was followed")
			}
			var n int
			if err := db.QueryRow(t.Context(), "SELECT count(*) FROM file_pieces WHERE data = 'secret' OR data LIKE 'root:%'").Scan(&n); err != nil || n != 0 {
				t.Errorf("%d files from elsewhere: %v", n, err)
			}
		})
	}
}

// Zulip stops keeping notes for people who are away for weeks, and adds them when they come
// back. Until then the log says what they got.
func TestSomeoneWhoWasAway(t *testing.T) {
	t.Parallel()
	const mei, secretPlans = 16, 8
	db := storetest.New(t)
	from := changed(t, "messages-000001.json", func(all map[string]any) {
		kept := []any{}
		for _, one := range rowsOf(all, "zerver_usermessage") {
			message, _ := one["message"].(json.Number).Int64()
			direct := one["flags_mask"].(json.Number).String() >= "2048"
			if one["user_profile"].(json.Number).String() != "16" || message <= 42 || direct {
				kept = append(kept, one)
			}
		}
		all["zerver_usermessage"] = kept
	})
	for file, change := range map[string]func(map[string]any){
		"realm.json": func(all map[string]any) {
			for _, one := range rowsOf(all, "zerver_userprofile") {
				if one["id"].(json.Number).String() == "16" {
					one["long_term_idle"], one["last_active_message_id"] = true, 42
				}
			}
		},
		"stats.json": func(all map[string]any) { delete(all["messages-000001"].(map[string]any), "zerver_usermessage") },
	} {
		name := filepath.Join(from, file)
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		all := map[string]any{}
		d := json.NewDecoder(bytes.NewReader(data))
		d.UseNumber()
		if err := d.Decode(&all); err != nil {
			t.Fatal(err)
		}
		change(all)
		if data, err = json.Marshal(all); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := newImport(db, from).Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	var got, missed string
	err := db.QueryRow(t.Context(), `SELECT
		(SELECT string_agg(m.message_id::text, ' ' ORDER BY m.message_id) FROM messages m JOIN readable($1) r USING (channel_id) WHERE channel_id = $2 AND m.arrival > r.after AND m.arrival <= coalesce(r.until, m.arrival)),
		(SELECT string_agg(message_id::text, ' ' ORDER BY message_id) FROM unread_messages($1, 0, 1000) WHERE channel_id = $2)`, mei, secretPlans).Scan(&got, &missed)
	if err != nil {
		t.Fatal(err)
	}
	if want := "42 44 55 57"; got != want {
		t.Errorf("Mei can read %s, not %s", got, want)
	}
	if want := "42 44 55 57"; missed != want {
		t.Errorf("unread are %s, not %s", missed, want)
	}
}

// An export can be changed before it's imported, so what a browser would follow or draw is
// checked as if someone had typed it.
func TestValuesAreChecked(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	from := changed(t, "realm.json", func(all map[string]any) {
		for _, one := range rowsOf(all, "zerver_customprofilefieldvalue") {
			one["value"] = "javascript:alert(1)"
		}
		for _, one := range rowsOf(all, "zerver_customprofilefield") {
			one["field_type"], one["field_data"] = 5, ""
		}
		for _, one := range rowsOf(all, "zerver_subscription") {
			one["color"] = "red;background:url(//example.com)"
		}
	})
	if err := newImport(db, from).Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	var fields, values, colors int
	err := db.QueryRow(t.Context(), "SELECT (SELECT count(*) FROM profile_fields), (SELECT count(*) FROM profile_values), (SELECT count(*) FROM subscriptions WHERE color LIKE 'red%')").Scan(&fields, &values, &colors)
	if err != nil || fields == 0 || values != 0 || colors != 0 {
		t.Errorf("%d fields, %d values, %d colors: %v", fields, values, colors, err)
	}
}
