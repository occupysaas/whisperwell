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
	"time"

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
	// A bot that answers from another server is turned off, and stays that after a stop.
	folder := changed(t, "realm.json", func(all map[string]any) {
		for _, one := range rowsOf(all, "zerver_userprofile") {
			if is(one["id"], "16") {
				one["bot_type"], one["bot_owner"] = 3, 14
			}
		}
		all["zerver_service"] = []any{map[string]any{"id": 1, "name": "x", "user_profile": 16, "base_url": "http://tools.example.com/", "token": "old words", "interface": 2}}
	})
	uncounted(t, folder, "realm", "zerver_service")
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
	for _, db := range []*pgxpool.Pool{whole, parts} {
		var got string
		if err := db.QueryRow(t.Context(), `UPDATE bot_services s SET token = '', secret = '' FROM bot_services old JOIN users USING (user_id) WHERE old.user_id = s.user_id
			RETURNING concat_ws(' ', s.user_id, active, old.address, old.format, length(old.token), old.token <> 'old words', length(old.secret))`).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != "16 f http://tools.example.com/ 2 32 t 38" {
			t.Errorf("the bot has %s", got)
		}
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
	rewrite(t, to, file, change)
	return to
}

func rewrite(t *testing.T, folder, file string, change func(map[string]any)) {
	t.Helper()
	name := filepath.Join(folder, file)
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

// uncounted takes the number of rows of a table out of stats.json, so that a test can change it.
func uncounted(t *testing.T, folder, file, table string) {
	t.Helper()
	rewrite(t, folder, "stats.json", func(all map[string]any) { delete(all[file].(map[string]any), table) })
}

func is(value any, number string) bool { return fmt.Sprint(value) == number }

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
		{"a version with a text", "migration_status.json", func(all map[string]any) { all["zulip_version"] = "9.1 " + secret }, `Zulip "9.1"`},
		{"a number that is a text", "realm.json", func(all map[string]any) {
			rowsOf(all, "zerver_stream")[0]["id"] = secret
		}, "id of number ? has the wrong type"},
		{"a file that isn't listed", "stats.json", func(all map[string]any) { delete(all, "messages-000001") }, "the export isn't complete"},
		{"a gap between files", "stats.json", func(all map[string]any) { all["messages-000003"] = map[string]any{"zerver_message": 5} }, "the export isn't complete"},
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
	const mei = 16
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
	rewrite(t, from, "realm.json", func(all map[string]any) {
		for _, one := range rowsOf(all, "zerver_userprofile") {
			if is(one["id"], "16") {
				one["long_term_idle"], one["last_active_message_id"] = true, 42
			}
		}
	})
	uncounted(t, from, "messages-000001", "zerver_usermessage")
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

const secretPlans = 8 // private, and new people don't see what was before

func readable(t *testing.T, db *pgxpool.Pool, person int64) (ids string) {
	t.Helper()
	err := db.QueryRow(t.Context(), `SELECT coalesce(string_agg(m.message_id::text, ' ' ORDER BY m.message_id), '') FROM messages m
		JOIN readable($1) r USING (channel_id) WHERE channel_id = $2 AND m.arrival > r.after AND m.arrival <= coalesce(r.until, m.arrival)`, person, secretPlans).Scan(&ids)
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

// Someone starred an old message while a channel was public. In Zulip they still may read it
// after the channel became private.
func TestNotesAboutOldMessages(t *testing.T) {
	t.Parallel()
	const ines = 15
	db := storetest.New(t)
	from := changed(t, "messages-000001.json", func(all map[string]any) {
		one := map[string]any{}
		for name, value := range rowsOf(all, "zerver_usermessage")[0] {
			one[name] = value
		}
		one["id"], one["user_profile"], one["message"], one["flags_mask"] = 99999, ines, 42, historical|2|seen
		all["zerver_usermessage"] = append(all["zerver_usermessage"].([]any), one)
	})
	uncounted(t, from, "messages-000001", "zerver_usermessage")
	if err := newImport(db, from).Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, want := readable(t, db, ines), "42 44 57"; got != want {
		t.Errorf("Ines can read %s, not %s", got, want)
	}
}

// Zulip's log of joining and leaving can begin after someone joined.
func TestAwayBeforeTheLog(t *testing.T) {
	t.Parallel()
	const ines = 15
	db := storetest.New(t)
	from := changed(t, "realm.json", func(all map[string]any) {
		for _, one := range rowsOf(all, "zerver_userprofile") {
			if is(one["id"], "15") {
				one["long_term_idle"], one["last_active_message_id"] = true, 42
			}
		}
		log := []any{}
		for _, one := range rowsOf(all, "zerver_realmauditlog") {
			if !is(one["modified_user"], "15") || !is(one["modified_stream"], "8") || !is(one["event_type"], "301") {
				log = append(log, one)
			}
		}
		all["zerver_realmauditlog"] = log
	})
	places := map[string]bool{}
	rewrite(t, from, "messages-000001.json", func(all map[string]any) {
		for _, one := range rowsOf(all, "zerver_message") {
			if is(one["recipient"], "20") {
				places[fmt.Sprint(one["id"])] = true
			}
		}
		kept := []any{}
		for _, one := range rowsOf(all, "zerver_usermessage") {
			if !is(one["user_profile"], "15") || !places[fmt.Sprint(one["message"])] {
				kept = append(kept, one)
			}
		}
		all["zerver_usermessage"] = kept
	})
	uncounted(t, from, "messages-000001", "zerver_usermessage")
	uncounted(t, from, "realm", "zerver_realmauditlog")
	if err := newImport(db, from).Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, want := readable(t, db, ines), "44 57"; got != want {
		t.Errorf("Ines can read %s, not %s", got, want)
	}
}

// While someone types the password, no server can start. If they give up, one can.
func TestServerDuringTheImport(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	unfinished := func() bool {
		yes, err := Unfinished(t.Context(), db)
		if err != nil {
			t.Fatal(err)
		}
		return yes
	}
	one := newImport(db, folder)
	during := false
	var other error
	one.Password = func(string) (string, error) {
		other = newImport(db, folder).Run(t.Context())
		during = unfinished()
		return "", io.EOF
	}
	if err := one.Run(t.Context()); err == nil || !during || unfinished() {
		t.Errorf("Run = %v, unfinished was %t during it and is %t", err, during, unfinished())
	}
	if other == nil || !strings.Contains(other.Error(), "another import is running") {
		t.Errorf("a second import at the same time: %v", other)
	}
	if err := newImport(db, folder).Run(t.Context()); err != nil {
		t.Errorf("the next try: %v", err)
	}
}

// After a stop among the files, the folder can be another copy, if the first was damaged.
func TestFilesAgain(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	one := newImport(db, folder)
	one.stopAfter = 1
	if err := one.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"3/d3/MeXExwYRmhN7y_kwG4RnMrbA/notes.txt", "3/d3/MeXExwYRmhN7y_kwG4RnMrbB/gone.txt"} {
		if err := one.Files.Imported(t.Context(), 14, "a.txt", path, "text/plain", time.Now(), strings.NewReader("damaged")); err != nil {
			t.Fatal(err)
		}
	}
	if err := newImport(db, folder).Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	var damaged int
	var wrong int64
	if err := db.QueryRow(t.Context(), "SELECT (SELECT count(*) FROM file_pieces WHERE data = 'damaged'), (SELECT used FROM file_space) - (SELECT sum(size) FROM files)").Scan(&damaged, &wrong); err != nil {
		t.Fatal(err)
	}
	if damaged != 0 || wrong != 0 {
		t.Errorf("%d damaged files, and %d bytes counted wrongly", damaged, wrong)
	}
}

// Whoever still waits to become a full member in Zulip can't open what is for full members.
func TestWaitingMembers(t *testing.T) {
	t.Parallel()
	const noam, board = 17, 9
	for name, since := range map[string]float64{"waiting": float64(time.Now().Unix() - 3600), "full": 1e9} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			db := storetest.New(t)
			err := newImport(db, changed(t, "realm.json", func(all map[string]any) {
				rowsOf(all, "zerver_realm")[0]["waiting_period_threshold"] = 3650
				for _, one := range rowsOf(all, "zerver_userprofile") {
					if is(one["id"], "17") {
						one["date_joined"] = since
					}
				}
				for _, one := range rowsOf(all, "zerver_stream") {
					if is(one["id"], "9") {
						one["can_subscribe_group"] = 21 // full members
					}
				}
			})).Run(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			var opens bool
			if err := db.QueryRow(t.Context(), "SELECT coalesce((SELECT can_open FROM channels_for($1) WHERE channel_id = $2), false)", noam, board).Scan(&opens); err != nil {
				t.Fatal(err)
			}
			if opens != (name == "full") {
				t.Errorf("Noam can open it: %t", opens)
			}
		})
	}
}

// A file is only for those who read a message that names it.
func TestFilesOfOtherMessages(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	from := changed(t, "attachment.json", func(all map[string]any) { rowsOf(all, "zerver_attachment")[0]["messages"] = []int{38, 41} })
	if err := newImport(db, from).Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	var tied string
	if err := db.QueryRow(t.Context(), "SELECT string_agg(message_id::text, ' ' ORDER BY message_id) FROM message_files").Scan(&tied); err != nil || tied != "38 39" {
		t.Errorf("files are tied to %s: %v", tied, err)
	}
}

// Our own exports from before link previews don't say whether the organization wants them.
func TestLinkPreviewSetting(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		set  func(realm map[string]any)
		want bool
	}{
		{"missing", func(r map[string]any) { delete(r, "inline_url_embed_preview") }, false},
		{"on", func(r map[string]any) { r["inline_url_embed_preview"] = true }, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			db := storetest.New(t)
			folder := changed(t, "realm.json", func(all map[string]any) { tt.set(rowsOf(all, "zerver_realm")[0]) })
			if err := newImport(db, folder).Run(t.Context()); err != nil {
				t.Fatal(err)
			}
			var on bool
			if err := db.QueryRow(t.Context(), "SELECT inline_url_embed_preview FROM message_settings").Scan(&on); err != nil || on != tt.want {
				t.Errorf("on is %v: %v", on, err)
			}
		})
	}
}

func TestRulesForOldMessages(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	from := changed(t, "realm.json", func(all map[string]any) {
		rowsOf(all, "zerver_realm")[0]["message_retention_days"] = 30
		for i, days := range []any{7, -1, nil} {
			rowsOf(all, "zerver_stream")[i]["message_retention_days"] = days
		}
	})
	if err := newImport(db, from).Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(t.Context(), "SELECT settle_retention()"); err != nil {
		t.Fatal(err)
	}
	var rules, waiting string
	err := db.QueryRow(t.Context(), `SELECT (SELECT string_agg(coalesce(message_retention_days::text, '-'), ' ' ORDER BY message_retention_days) FROM (SELECT DISTINCT message_retention_days FROM channels) c),
		(SELECT string_agg(DISTINCT days || ' ' || (starts_at > now() + interval '23 hours'), ', ') FROM retention)`).Scan(&rules, &waiting)
	if err != nil {
		t.Fatal(err)
	}
	if rules != "-1 7 -" || waiting != "30 true, 7 true" {
		t.Errorf("rules %q, and what waits %q", rules, waiting)
	}
}

// Messages are counted where they were written, and deleting one takes it off there, also
// if it was moved in Zulip.
func TestCountsAfterDeleting(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	if err := newImport(db, folder).Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		"UPDATE messages SET sent_at = sent_at - interval '40 days'", "UPDATE channel_days SET day = day - 40",
		"UPDATE channels SET message_retention_days = 30", "SELECT settle_retention()", "UPDATE retention SET starts_at = now() - interval '1 hour'",
		"SELECT delete_old(channel_id, 500) FROM channels",
	} {
		if _, err := db.Exec(t.Context(), sql); err != nil {
			t.Fatal(sql, err)
		}
	}
	var moved, left, wrong int
	err := db.QueryRow(t.Context(), "SELECT (SELECT count(*) FROM channel_days), (SELECT count(*) FROM messages WHERE channel_id IS NOT NULL), (SELECT count(*) FROM channel_days WHERE messages <> 0)").Scan(&moved, &left, &wrong)
	if err != nil || moved == 0 || left != 0 || wrong != 0 {
		t.Errorf("%d days, %d messages left, %d days with a wrong count: %v", moved, left, wrong, err)
	}
}

// The quick count says the same as looking at each message for each person.
func TestUnreadCount(t *testing.T) {
	db := storetest.New(t)
	if err := newImport(db, folder).Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	seen := map[int64]bool{}
	for _, change := range []string{"SELECT", "DELETE FROM read_ranges WHERE user_id % 2 = 0", "UPDATE read_ranges SET last = last - 1 WHERE last > first",
		"UPDATE subscriptions SET active = false WHERE user_id % 3 = 0", "DELETE FROM read_ranges"} {
		if _, err := db.Exec(t.Context(), change); err != nil {
			t.Fatal(err)
		}
		var quick, slow int64
		err := db.QueryRow(t.Context(), `SELECT (`+unreadCount+`), (SELECT count(*) FROM messages m JOIN (SELECT user_id, channel_id * 2 AS place FROM subscriptions WHERE active
			UNION ALL SELECT user_id, conversation_id * 2 + 1 FROM conversation_people) i ON i.place = coalesce(m.channel_id * 2, m.conversation_id * 2 + 1)
			WHERE NOT in_a_range(i.user_id, i.place, m.message_id))`).Scan(&quick, &slow)
		if err != nil {
			t.Fatal(err)
		}
		if quick != slow {
			t.Errorf("%s: %d, want %d", change, quick, slow)
		}
		seen[slow] = true
	}
	if len(seen) != 5 {
		t.Errorf("the changes don't change enough: %v", seen)
	}
}
