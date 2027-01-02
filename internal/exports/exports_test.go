package exports

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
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
	"github.com/occupysaas/whisperwell/internal/imports"
	"github.com/occupysaas/whisperwell/internal/store/storetest"
)

// The people and private places of the export from a real Zulip.
const (
	ada, ines, mei, noam = 14, 15, 16, 17
	secretPlans          = 8 // private, and new people don't see what was before
	board                = 9 // private
)

func take(t *testing.T, folder string) *pgxpool.Pool {
	t.Helper()
	db := storetest.New(t)
	one := imports.Import{DB: db, Files: &files.Service{DB: db}, Folder: folder, Out: io.Discard, Password: func(string) (string, error) { return "a made-up password", nil }}
	if err := one.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	return db
}

// give exports and unpacks. all is the text of every file.
func give(t *testing.T, db *pgxpool.Pool, kind Kind) (folder, all string) {
	t.Helper()
	var b bytes.Buffer
	if err := (&Export{DB: db, Files: &files.Service{DB: db}, Kind: kind}).Write(t.Context(), &b); err != nil {
		t.Fatal(err)
	}
	zip, err := gzip.NewReader(&b)
	if err != nil {
		t.Fatal(err)
	}
	to, r := t.TempDir(), tar.NewReader(zip)
	var text strings.Builder
	for {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			return filepath.Join(to, "whisperwell-export"), text.String()
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		if !filepath.IsLocal(h.Name) {
			t.Fatalf("%s is outside of the folder", h.Name)
		}
		name := filepath.Join(to, h.Name)
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, data, 0o600); err != nil {
			t.Fatal(err)
		}
		text.WriteString(h.Name + "\n")
		text.Write(data)
	}
}

func run(t *testing.T, db *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := db.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(sql, err)
	}
}

// everything is what the tables have, without what is random or the time of the import.
func everything(t *testing.T, db *pgxpool.Pool) []string {
	t.Helper()
	rows, err := db.Query(t.Context(), `SELECT relname FROM pg_class WHERE relkind = 'r' AND relnamespace = 'public'::regnamespace
		AND relname NOT IN ('imports', 'schema_migrations', 'event_log', 'events') ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, name := range tables {
		drop := "file_id,started_at,password_hash,revision,reaction_id,submessage_id,added"
		if name == "files" {
			drop += ",id"
		}
		if name == "user_pictures" {
			drop += ",name" // random
		}
		if name == "bot_services" {
			drop += ",token,secret" // new ones, as the old ones are secrets
		}
		rows, err := db.Query(t.Context(), fmt.Sprintf(`SELECT (to_jsonb(t) - '{%s}'::text[])::text FROM %s t ORDER BY 1`, drop, pgx.Identifier{name}.Sanitize()))
		if err != nil {
			t.Fatal(err)
		}
		lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range lines {
			if name == "users" { // stand-ins for Zulip's own bots, and ours, are made by the import
				line = regexp.MustCompile(`(@whisperwell\.invalid".*"created_at": ")[^"]*`).ReplaceAllString(line, "$1")
			}
			all = append(all, name+" "+line)
		}
	}
	return all
}

func same(t *testing.T, before, after []string) {
	t.Helper()
	for what, pair := range map[string][2][]string{"lost": {before, after}, "new": {after, before}} {
		for _, line := range pair[0] {
			if !slices.Contains(pair[1], line) {
				t.Errorf("%s: %.1500s", what, line)
			}
		}
	}
}

// Whoever moves to another server with a full export has everything there.
func TestThereAndBack(t *testing.T) {
	t.Parallel()
	first := take(t, "../imports/testdata/zulip-13.5")
	// What Zulip's export doesn't have, and what happened here since.
	run(t, first, "UPDATE message_settings SET message_retention_days = 400")
	run(t, first, "UPDATE channels SET message_retention_days = -1 WHERE channel_id = $1", board)
	run(t, first, "UPDATE user_defaults SET settings = settings || '{\"resolved_topic_notice_auto_read_policy\": \"always\", \"twenty_four_hour_time\": true}'")
	run(t, first, `UPDATE users SET email_visibility = 5, settings = settings || '{"resolved_topic_notice_auto_read_policy": "never", "allow_private_data_export": true}',
		edited_settings = ARRAY(SELECT unnest(edited_settings || '{resolved_topic_notice_auto_read_policy,allow_private_data_export,default_language,starred_message_counts}') ORDER BY 1) WHERE user_id = $1`, noam)
	run(t, first, "UPDATE users SET language = 'pl' WHERE user_id = $1", noam)
	// A bot like this comes along turned off.
	run(t, first, `WITH bot AS (UPDATE users SET bot_type = 3, bot_owner_id = $1 WHERE user_id = (SELECT min(user_id) FROM users WHERE NOT active AND email NOT LIKE '%whisperwell.invalid') RETURNING user_id)
		INSERT INTO bot_services SELECT user_id, 'https://tools.example.com/hook', 2, NULL, 'token words', 'secret words' FROM bot`, noam)
	folder, text := give(t, first, Full)
	if strings.Contains(text, "token words") || strings.Contains(text, "secret words") {
		t.Error("the export has the secrets of a bot")
	}
	second := take(t, folder)
	before, after := everything(t, first), everything(t, second)
	if len(before) < 200 {
		t.Fatalf("only %d rows", len(before))
	}
	same(t, before, after)
	// And once more, so that nothing grows on the way.
	folder, _ = give(t, second, Full)
	same(t, after, everything(t, take(t, folder)))
}

func texts(t *testing.T, db *pgxpool.Pool, sql string, args ...any) []string {
	t.Helper()
	rows, err := db.Query(t.Context(), sql, args...)
	if err != nil {
		t.Fatal(err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// Nothing private is anywhere in an export from the app, unless someone agreed who can read it.
func TestPrivateDataStays(t *testing.T) {
	t.Parallel()
	db := take(t, "../imports/testdata/zulip-13.5")
	run(t, db, "UPDATE messages SET content = 'text' || message_id || 'end', rendered_content = '<p>text' || message_id || 'end</p>' WHERE message_id NOT IN (SELECT message_id FROM submessages)")
	run(t, db, "UPDATE message_history SET content = 'old' || message_id || 'end', rendered_content = '<p>old' || message_id || 'end</p>'")
	run(t, db, "UPDATE channels SET name = 'place' || channel_id || 'end', description = 'about' || channel_id || 'end'")
	run(t, db, "UPDATE users SET email_visibility = 1 + user_id % 5")
	// Administrators can't agree for others.
	run(t, db, "UPDATE user_defaults SET settings = settings || '{\"allow_private_data_export\": true}'")
	run(t, db, "UPDATE users SET edited_settings = '{}', settings = settings || '{\"allow_private_data_export\": true}'")

	// The answer of the app itself to who may read what.
	mayRead := func(people ...int64) []string {
		return texts(t, db, `SELECT DISTINCT 'text' || m.message_id || 'end' FROM unnest($1::bigint[]) p(id) CROSS JOIN LATERAL may_read(p.id, ARRAY(SELECT message_id FROM messages)) r(id) JOIN messages m ON m.message_id = r.id
			LEFT JOIN channels c ON c.channel_id = m.channel_id LEFT JOIN subscriptions s ON s.channel_id = m.channel_id AND s.user_id = p.id AND s.active
			WHERE (c.channel_id IS NULL OR NOT c.private OR s.user_id IS NOT NULL) AND m.message_id NOT IN (SELECT message_id FROM submessages)`, people)
	}
	open := texts(t, db, "SELECT 'text' || message_id || 'end' FROM messages JOIN channels USING (channel_id) WHERE NOT private AND message_id NOT IN (SELECT message_id FROM submessages)")
	every := texts(t, db, "SELECT 'text' || message_id || 'end' FROM messages WHERE message_id NOT IN (SELECT message_id FROM submessages)")
	check := func(what, all string, allowed []string) {
		t.Helper()
		for _, text := range every {
			if in, may := strings.Contains(all, text), slices.Contains(allowed, text); in != may {
				t.Errorf("%s: %s is in it: %t, allowed: %t", what, text, in, may)
			}
		}
	}
	if len(open) == 0 || len(open) == len(every) {
		t.Fatal("the test needs private and public messages")
	}
	hidden := texts(t, db, "SELECT email FROM users WHERE bot_type IS NULL AND NOT sees_address(200, email_visibility)")
	shown := texts(t, db, "SELECT email FROM users WHERE server_bot IS NULL AND active AND sees_address(200, email_visibility)")
	if len(hidden) == 0 || len(shown) == 0 {
		t.Fatal("the test needs people who hide their address, and others")
	}
	addresses := func(what, all string) {
		t.Helper()
		for _, one := range hidden {
			if strings.Contains(all, one) {
				t.Errorf("%s: the hidden address %s is in it", what, one)
			}
		}
		for _, one := range shown {
			if !strings.Contains(all, one) {
				t.Errorf("%s: the address %s isn't in it", what, one)
			}
		}
	}
	const agreed = "SELECT user_id::text FROM users WHERE " + Agreed
	for _, kind := range []Kind{Public, Consent} { // nobody agreed yet
		folder, all := give(t, db, kind)
		check(string(kind), all, open)
		addresses(string(kind), all)
		for _, private := range []string{fmt.Sprintf("place%dend", secretPlans), fmt.Sprintf("about%dend", board), `"flags_mask"`} {
			if strings.Contains(all, private) {
				t.Errorf("%s: %s is in it", kind, private)
			}
		}
		if who := texts(t, take(t, folder), agreed); len(who) > 0 {
			t.Errorf("%s: after the import, %s agreed", kind, who)
		}
	}
	if folder, _ := give(t, db, Full); len(texts(t, take(t, folder), agreed)) > 0 {
		t.Error("after a full export and an import, someone agreed")
	}

	run(t, db, "UPDATE users SET edited_settings = '{allow_private_data_export}' WHERE user_id = $1", ines)
	folder, all := give(t, db, Consent)
	allowed := slices.Compact(slices.Sorted(slices.Values(append(mayRead(ines), open...))))
	if len(allowed) == len(open) || len(allowed) == len(every) {
		t.Fatalf("Ines reads %d messages of %d, %d of them public", len(allowed), len(every), len(open))
	}
	check("Ines agreed", all, allowed)
	// Her bot stays on. What others write to it, or in its channels, isn't hers to give away.
	var note, bot int64
	if err := db.QueryRow(t.Context(), `SELECT m.message_id, p.user_id FROM messages m JOIN conversation_people p USING (conversation_id) JOIN users u USING (user_id)
		WHERE u.active AND NOT u.administrator AND u.bot_type IS NULL AND u.server_bot IS NULL AND 'text' || m.message_id || 'end' <> ALL ($1) AND m.message_id NOT IN (SELECT message_id FROM submessages) ORDER BY 1, 2 LIMIT 1`, allowed).Scan(&note, &bot); err != nil {
		t.Fatal(err)
	}
	run(t, db, "UPDATE users SET bot_type = 1, bot_owner_id = $2 WHERE user_id = $1", bot, ines)
	_, all = give(t, db, Consent)
	check(fmt.Sprintf("Ines has a bot that got message %d", note), all, allowed)
	run(t, db, "UPDATE users SET bot_type = NULL, bot_owner_id = NULL WHERE user_id = $1", bot)
	// Her address stays hidden if it is from administrators.
	run(t, db, "UPDATE users SET email_visibility = 4 WHERE user_id = $1", ines)
	if _, hides := give(t, db, Consent); strings.Contains(hides, texts(t, db, "SELECT email FROM users WHERE user_id = $1", ines)[0]) {
		t.Error("the address that Ines hides is in it")
	} else if !regexp.MustCompile(`"id":` + fmt.Sprint(ines) + `,[^{}]*"is_active":false`).MatchString(hides) {
		t.Error("Ines is active with an address that nobody knows")
	}
	run(t, db, "UPDATE users SET email_visibility = 3 WHERE user_id = $1", ines)
	folder, all = give(t, db, Consent)
	addresses("Ines agreed", all)
	// Only her own notes, and they give her the same on the new server.
	if got := regexp.MustCompile(`"user_profile":(\d+),"message"`).FindAllStringSubmatch(all, -1); len(got) == 0 || slices.ContainsFunc(got, func(m []string) bool { return m[1] != fmt.Sprint(ines) }) {
		t.Errorf("notes of others are in it, or none: %d", len(got))
	}
	there := take(t, folder)
	const what = "SELECT string_agg(id::text, ' ' ORDER BY id) FROM may_read($1, ARRAY(SELECT message_id FROM messages)) r(id) JOIN messages m ON m.message_id = r.id LEFT JOIN channels c USING (channel_id) WHERE c.private IS DISTINCT FROM false"
	if a, b := texts(t, db, what, ines), texts(t, there, what, ines); !slices.Equal(a, b) {
		t.Errorf("Ines read %s, and now %s", a, b)
	}

	// Whoever is gone reads nothing any more.
	run(t, db, "UPDATE users SET active = false WHERE user_id = $1", ines)
	_, all = give(t, db, Consent)
	check("Ines is gone", all, open)
}

// Older versions stay out if the organization hides them, and always what was in a channel
// that isn't in the export.
func TestOlderVersions(t *testing.T) {
	t.Parallel()
	db := take(t, "../imports/testdata/zulip-13.5")
	var public, message int64
	if err := db.QueryRow(t.Context(), "SELECT channel_id, max(message_id) FROM messages JOIN channels USING (channel_id) WHERE NOT private GROUP BY 1 ORDER BY 2 DESC LIMIT 1").Scan(&public, &message); err != nil {
		t.Fatal(err)
	}
	run(t, db, "DELETE FROM message_history")
	// Written in a private channel, changed there, moved out, changed again.
	run(t, db, `INSERT INTO message_history (message_id, editor, edited, channel_id, topic, content, rendered_content, rendered_content_version, new_channel, new_topic, changed_content) VALUES
		($1, $2, 1, $3, 'private topic', 'first private', '', 0, NULL, NULL, true),
		($1, $2, 2, $3, 'private topic', 'second private', '', 0, $4, 'open topic', false),
		($1, $2, 3, $4, 'open topic', 'was open', '', 0, NULL, NULL, true),
		($1, $2, 4, $4, 'open topic', 'was open later', '', 0, NULL, 'newest topic', false)`, message, ada, secretPlans, public)
	for policy, want := range map[string]string{"all": "was open,open topic", "moves": "open topic", "none": ""} {
		run(t, db, "UPDATE message_settings SET message_edit_history_visibility_policy = $1", policy)
		_, all := give(t, db, Public)
		var got []string
		for _, text := range []string{"first private", "second private", "private topic", "was open", "open topic"} {
			if strings.Contains(all, text) {
				got = append(got, text)
			}
		}
		if strings.Join(got, ",") != want {
			t.Errorf("%s: %q are in it, not %q", policy, got, want)
		}
	}
	if _, all := give(t, db, Full); !strings.Contains(all, "first private") {
		t.Error("the full export doesn't have all versions")
	}
}
