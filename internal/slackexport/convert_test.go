package slackexport

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/whisperwell/internal/files"
	"github.com/occupysaas/whisperwell/internal/imports"
	"github.com/occupysaas/whisperwell/internal/markup"
	"github.com/occupysaas/whisperwell/internal/store/storetest"
)

// workspace is made up, after what Slack documents about its exports.
var workspace = map[string]string{
	"users.json": `[
		{"id":"U2","name":"mei","real_name":"Mei Tan","tz":"Asia/Singapore","profile":{"email":"Mei@example.com","title":"Editor","avatar_hash":"abc","image_original":"https://avatars.slack-edge.com/mei.png"}},
		{"id":"U1","name":"ada","real_name":"Ada Bello","is_admin":true,"is_owner":true,"is_primary_owner":true,"profile":{"email":"ada@example.com","phone":"555 0100"}},
		{"id":"U3","name":"noam","real_name":"Noam *Levi*","is_restricted":true,"profile":{"email":"noam@example.com"}},
		{"id":"U4","name":"old","real_name":"Mei before","deleted":true,"profile":{"email":"mei@example.com"}},
		{"id":"U5","name":"quiet","real_name":"No Address","profile":{}},
		{"id":"U6","name":"deploys","real_name":"Deploys","is_bot":true,"profile":{"bot_id":"B6"}}]`,
	"channels.json": `[
		{"id":"C1","name":"general","created":1700000000,"creator":"U1","is_general":true,"members":["U1","U2","U3","U5"],"purpose":{"value":"For <!everyone>"}},
		{"id":"C2","name":"old-plans","created":1700000000,"creator":"U2","is_archived":true,"members":[]}]`,
	"groups.json": `[{"id":"G1","name":"secret","created":1700000000,"creator":"U2","members":["U1","U2"]}]`,
	"mpims.json":  `[{"id":"G2","name":"mpdm-ada--mei--noam-1","members":["U1","U2","U3"]}]`,
	"dms.json":    `[{"id":"D1","members":["U1","U2"]},{"id":"D2","members":["U2","U4"]}]`,
	"general/2024-05-22.json": `[
		{"type":"message","subtype":"channel_join","user":"U1","text":"<@U1> has joined the channel","ts":"1716370000.000100"},
		{"type":"message","user":"U1","text":"Who has the *keys*, <@U2>?\nSee <https://example.com/a?b=1&amp;c=2|the list>","ts":"1716370001.000100","thread_ts":"1716370001.000100","reply_count":2,
			"reactions":[{"name":"thumbsup","users":["U2","U4"]},{"name":"+1::skin-tone-3","users":["U2","U3"]},{"name":"our-logo","users":["U2"]}]},
		{"type":"message","user":"U2","text":"I do","ts":"1716370003.000100","thread_ts":"1716370001.000100"},
		{"type":"message","bot_id":"B9","username":"Builds","subtype":"bot_message","text":"","ts":"1716370002.000100","attachments":[{"title":"Build 7","title_link":"https://ci.example.com/7","text":"*passed*","fields":[{"title":"Took","value":41}]}]},
		{"type":"message","user":"U7","user_profile":{"real_name":"Elsewhere"},"text":"Hi <!here>","ts":"1716370004.000100"}]`,
	"general/2024-05-23.json": `[
		{"type":"message","user":"U3","text":"Found them","ts":"1716450000.000100","thread_ts":"1716370001.000100","subtype":"thread_broadcast"},
		{"type":"message","user":"U3","text":"Late","ts":"1716450001.000100","thread_ts":"1716000000.000100"},
		{"type":"message","user":"U2","text":"","ts":"1716450002.000100","files":[
			{"name":"plan [1].txt","title":"The plan","mimetype":"text/plain","url_private":"https://files.slack.com/files-pri/T1-F1/plan.txt?t=key","size":5,"timestamp":1716450002,"user":"U2"},
			{"name":"gone.txt","mimetype":"text/plain","url_private":"https://files.slack.com/files-pri/T1-F2/gone.txt?t=key"},
			{"name":"sheet","url_private":"https://docs.example.com/sheet","mode":"external"},
			{"mode":"tombstone"}]}]`,
	"secret/2024-05-22.json":                `[{"type":"message","user":"U2","text":"Only for <@U1>","ts":"1716370001.500000"}]`,
	"mpdm-ada--mei--noam-1/2024-05-22.json": `[{"type":"message","user":"U3","text":"The three of us","ts":"1716370009.000000"}]`,
	"D1/2024-05-22.json":                    `[{"type":"message","user":"U1","text":"Just us","ts":"1716370010.000000","subtype":"me_message"}]`,
	"D2/2024-05-22.json":                    `[{"type":"message","user":"U2","text":"A note to myself","ts":"1716370011.000000"}]`,
	"canvases.json":                         `{"something":"else"}`,
	"unknown/2024-05-22.json":               `[{"type":"message","user":"U1","text":"Whose is this?","ts":"1716370012.000000"}]`,
}

func packed(t *testing.T, with map[string]string) string {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, name := range slices.Sorted(maps.Keys(with)) {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, with[name]); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(t.TempDir(), "export.zip")
	if err := os.WriteFile(name, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return name
}

type slack func(address string) (status int, kind, body string)

func (s slack) RoundTrip(r *http.Request) (*http.Response, error) {
	status, kind, body := s(r.URL.String())
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {kind}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

const dot = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

// converted is a folder, and what the command said.
func converted(t *testing.T, with map[string]string, noFiles bool) (folder, said string) {
	t.Helper()
	z, err := zip.OpenReader(packed(t, with))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = z.Close() }()
	a, err := read(&z.Reader)
	if err != nil {
		t.Fatal(err)
	}
	folder = t.TempDir()
	root, err := os.OpenRoot(folder)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	var out strings.Builder
	c := newConverter(Conversion{NoFiles: noFiles, Out: &out}, a, root)
	c.http.Transport = slack(func(address string) (int, string, string) {
		switch {
		case noFiles:
			t.Errorf("asked for %s", address)
		case strings.Contains(address, "/plan.txt"):
			return 200, "text/plain", "plan!"
		case strings.HasSuffix(address, "/mei.png"):
			data, _ := base64.StdEncoding.DecodeString(dot)
			return 200, "image/png", string(data)
		}
		return 200, "text/html; charset=utf-8", "Sign in to Slack"
	})
	if err := c.run(t.Context()); err != nil {
		t.Fatal(err)
	}
	return folder, out.String()
}

func imported(t *testing.T, folder string) *pgxpool.Pool {
	t.Helper()
	db := storetest.New(t)
	one := imports.Import{DB: db, Files: &files.Service{DB: db}, Folder: folder, Out: io.Discard, Password: func(string) (string, error) { return "a made-up password", nil }}
	if err := one.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	return db
}

func lines(t *testing.T, db *pgxpool.Pool, sql string) string {
	t.Helper()
	rows, err := db.Query(t.Context(), sql)
	if err != nil {
		t.Fatal(err)
	}
	all, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(all, "\n")
}

func TestConvertAndImport(t *testing.T) {
	folder, said := converted(t, workspace, false)
	db := imported(t, folder)
	for what, c := range map[string]struct{ sql, want string }{
		"people": {"SELECT concat_ws(' ', user_id, email, display_name, role, active, bot_type, nullif(time_zone, '')) FROM users WHERE user_id < 100 AND server_bot IS NULL AND email NOT LIKE '%@whisperwell.invalid' ORDER BY user_id",
			`1 ada@example.com Ada Bello 100 t
2 mei@example.com Mei Tan 400 t Asia/Singapore
3 noam@example.com Noam Levi 600 t
4 slack-u5@slack-import.invalid No Address 400 f
5 slack-u6@slack-import.invalid Deploys 400 f 1
6 slack-b9@slack-import.invalid Builds 400 f 1
7 slack-u7@slack-import.invalid Elsewhere 400 f`},
		"channels": {"SELECT concat_ws('|', name, description, private, shared_history, archived, is_default, (SELECT string_agg(user_id::text, ',' ORDER BY user_id) FROM subscriptions s WHERE s.channel_id = c.channel_id)) FROM channels c ORDER BY channel_id",
			"general|For @**all**|f|t|f|t|1,2,3,4\nold-plans||f|t|t|f\nsecret||t|t|f|f|1,2"},
		"conversations": {"SELECT people::text FROM conversations ORDER BY conversation_id", "{1,2,3}\n{1,2}\n{2}"},
		"messages": {"SELECT concat_ws('|', message_id, sender_id, channel_id, conversation_id, topic, regexp_replace(content, '/1/[0-9a-f]+/[A-Z2-7]{24}/', '/…/')) FROM messages ORDER BY message_id",
			`1|1|1|imported from Slack|Who has the **keys**, @**Mei Tan|2**?
See [the list](https://example.com/a?b=1&c=2)

*2 replies in* [2024-05-22 Who has the keys, @Mei Tan? See the list](#narrow/channel/1-general/topic/2024-05-22.20Who.20has.20the.20keys.2C.20.40Mei.20Tan.3F.20See.20the.20list)
2|2|3|imported from Slack|Only for @**Ada Bello|1**
3|6|1|imported from Slack|[Build 7](https://ci.example.com/7)

**passed**

**Took**
41
4|2|1|2024-05-22 Who has the keys, @Mei Tan? See the list|I do
5|7|1|imported from Slack|Hi @**all**
6|3|1|The three of us
7|1|2|/me Just us
8|2|3|A note to myself
9|3|1|2024-05-22 Who has the keys, @Mei Tan? See the list|Found them
10|3|1|2024-05-18 (the first message is missing)|Late
11|2|1|imported from Slack|[The plan](/user_uploads/…/plan-1-.txt)
*(gone.txt: this file didn't come along)*
[sheet](https://docs.example.com/sheet)
*(file: this file was deleted, or Slack doesn't give it out)*`},
		"times":     {"SELECT to_char(sent_at AT TIME ZONE 'UTC', 'YYYY-MM-DD HH24:MI:SS.MS') FROM messages WHERE message_id IN (1, 2)", "2024-05-22 09:26:41.000\n2024-05-22 09:26:41.500"},
		"reactions": {"SELECT concat_ws(' ', message_id, user_id, emoji_name, emoji_code) FROM reactions ORDER BY user_id", "1 2 +1 1f44d\n1 3 +1 1f44d"},
		"files":     {"SELECT concat_ws(' ', uploaded_by, name, size, (SELECT string_agg(message_id::text, ',') FROM message_files WHERE file_id = f.id)) FROM files f WHERE path IS NOT NULL", "2 plan [1].txt 5 11"},
		"fields":    {"SELECT concat_ws(' ', user_id, name, value) FROM profile_values JOIN profile_fields f ON f.id = field_id ORDER BY user_id", "1 Phone 555 0100\n2 Job title Editor"},
		"pictures":  {"SELECT user_id::text FROM user_pictures", "2"},
		"unread":    {"SELECT 'x' FROM messages m, readers r JOIN users u USING (user_id) WHERE u.active AND NOT EXISTS (SELECT FROM read_ranges g WHERE g.user_id = r.user_id AND g.place = coalesce(m.channel_id * 2, m.conversation_id * 2 + 1) AND m.message_id BETWEEN g.first AND g.last) AND EXISTS (SELECT FROM subscriptions s WHERE s.user_id = r.user_id AND s.channel_id = m.channel_id)", ""},
	} {
		if got := lines(t, db, c.sql); got != c.want {
			t.Errorf("%s:\n%s\nwant\n%s", what, got, c.want)
		}
	}
	for _, want := range []string{"2 public channels", "1 private channels", "1 group conversations", "2 direct conversations", "11 messages", "from 2024-05-22 to 2024-05-23",
		"1  folders with messages of a channel that the export doesn't list", "1  files that Slack no longer has", "1  files that were deleted", "1  reactions with an emoji that only Slack", "1  people without an address"} {
		if !strings.Contains(said, want) {
			t.Errorf("it doesn't say %q:\n%s", want, said)
		}
	}
}

func TestWithoutFiles(t *testing.T) {
	folder, said := converted(t, workspace, true)
	if !strings.Contains(said, "2  files\n") || !strings.Contains(said, "1  pictures of people\n") {
		t.Error(said)
	}
	if got := lines(t, imported(t, folder), "SELECT content FROM messages WHERE message_id = 11"); !strings.HasPrefix(got, "*(The plan: this file didn't come along)*") {
		t.Error(got)
	}
}

func TestNotAnExport(t *testing.T) {
	with := func(name, text string) map[string]string {
		w := maps.Clone(workspace)
		w[name] = text
		return w
	}
	for want, files := range map[string]map[string]string{
		"has no channels.json": {"users.json": "[]"},
		"no active owner":      with("users.json", `[{"id":"U1","is_owner":true,"profile":{}}]`),
		"general/2024-05-22.json isn't what Slack writes": with("general/2024-05-22.json", `{"Ada":"secret"}`),
	} {
		err := Conversion{Archive: packed(t, files), Folder: filepath.Join(t.TempDir(), "new"), NoFiles: true, Out: io.Discard}.Run(t.Context())
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: %v", want, err)
		}
	}
	if err := (Conversion{Archive: packed(t, workspace), Folder: t.TempDir(), NoFiles: true, Out: io.Discard}).Run(t.Context()); err == nil {
		t.Error("it wrote to a folder that exists")
	}
}

// Nothing in the archive decides where something is written, and only Slack is asked.
func TestOddNames(t *testing.T) {
	odd := maps.Clone(workspace)
	odd["../../outside/2024-05-22.json"] = `[]`
	odd["general/2024-05-24.json"] = `[
		{"type":"message","user":"U1","text":"","ts":"1716540000.000100","files":[
			{"name":"../../../etc/passwd","url_private":"https://files.slack.com/plan.txt"},
			{"name":"..","url_private":"https://files.slack.com/plan.txt"},
			{"name":"a","url_private":"https://files.slack.com.example.com/plan.txt"},
			{"name":"b","url_private":"javascript:alert(1)"},
			{"name":"c","url_private":"http://files.slack.com/plan.txt"}]},
		null,
		{"type":"message","user":"U1","text":"no time","ts":"soon"}]`
	folder, _ := converted(t, odd, false)
	var names []string
	err := filepath.WalkDir(filepath.Join(folder, "uploads", "1"), func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			names = append(names, filepath.Base(path))
		}
		return err
	})
	if slices.Sort(names); err != nil || strings.Join(names, " ") != "etc-passwd file plan-1-.txt" {
		t.Error(names, err)
	}
	got := lines(t, imported(t, folder), "SELECT content FROM messages ORDER BY message_id DESC LIMIT 1")
	if strings.Contains(got, "javascript") || !strings.Contains(got, "[a](https://files.slack.com.example.com/plan.txt)") || !strings.Contains(got, "(c: this file") {
		t.Error(got)
	}
}

func TestText(t *testing.T) {
	c := newConverter(Conversion{}, nil, nil)
	c.people["U1"] = &someone{id: 1, name: "Ada Bello"}
	c.byID["C1"] = &spot{channel: true, id: 7, name: "general"}
	for slack, want := range map[string]string{
		"*bold* _italic_ ~gone~": "**bold** *italic* ~~gone~~",
		"snake_case_name 2*3*4":  "snake_case_name 2*3*4",
		"*a* *b*":                "**a** **b**",
		"(*a*), _*b*_":           "(**a**), ***b***",
		"* not bold*":            "** not bold**",
		"`*code* &lt;a&gt; <http://a.example|a>`":     "`*code* <a> a`",
		"see ```if a &lt; b {\n  *x*\n}``` now":       "see \n```\nif a < b {\n  *x*\n}\n```\n now",
		"<@U1> in <#C1|general> and <#C9|other>":      "@**Ada Bello|1** in #**general** and #other",
		"<@U9|bo> <@U8>":                              "@bo @U8",
		"<!subteam^S1|@writers> <!date^1^{date}|May>": "@writers May",
		"<!subteam^S1>":                               "@S1",
		"<mailto:ada@example.com|ada@example.com>":    "ada@example.com",
		"<https://example.com/a_b_c> _x_":             "https://example.com/a_b_c *x*",
		"<https://example.com/(a)|a [b]>":             "[a (b)](https://example.com/%28a%29)",
		"&gt; quoted\nnot":                            "> quoted\n\nnot",
		"a\n&gt;&gt;&gt; b\nc":                        "a\n> b\n> c",
		"• one\n• two":                                "* one\n* two",
		"a \x000\x00 `b`":                             "a 0 `b`",
		"1 &lt; 2 &amp;&amp; 3":                       "1 < 2 && 3",
	} {
		if got, _, _ := c.text(slack); got != want {
			t.Errorf("%q:\n%q, want\n%q", slack, got, want)
		}
	}
}

func TestEmoji(t *testing.T) {
	for name := range codes {
		if _, _, ok := emoji(name); !ok {
			t.Errorf("%s isn't here", name)
		}
	}
	for name, want := range map[string]string{"thumbsup": "1f44d", "+1::skin-tone-3": "1f44d", "dog": "1f436", "dog2": "1f415", "point_up": "261d", "x": "274c", "flag-sg": "1f1f8-1f1ec", "tada": "1f389", "face_with_party_horn_and_party_hat": "1f973",
		"flag-zz": "", "flag-..": "", "our-logo": "", "": ""} {
		ours, code, ok := emoji(name)
		if !ok {
			code = ""
		}
		if code != want || ok && markup.EmojiCode(ours) != want {
			t.Errorf("%s: %s, %s", name, ours, code)
		}
	}
}

// What a review found, each in a message of its own.
func TestLessUsual(t *testing.T) {
	with := maps.Clone(workspace)
	with["users.json"] = `[
		{"id":"U1","real_name":"First","is_primary_owner":true,"is_owner":true,"profile":{}},
		{"id":"U2","real_name":"Ada Bello","is_owner":true,"profile":{"email":"ada@example.com"}},
		{"id":"U3","real_name":"Mei Tan","profile":{"email":"mei@example.com"}},
		{"id":"U6","real_name":"Deploys","is_bot":true,"profile":{"bot_id":"B6"}}]`
	with["channels.json"] = `[{"id":"C1","name":"announcements","is_general":true,"members":["U2","U3"]},{"id":"C2","name":"general","members":["U2"]}]`
	with["groups.json"], with["mpims.json"] = "[]", "[]"
	with["dms.json"] = `[{"id":"D1","members":["U2","U3"]}]`
	maps.DeleteFunc(with, func(name, _ string) bool { return strings.Contains(name, "/") })
	line := strings.Repeat("word ", 20) + "\\n"
	with["announcements/2024-05-22.json"] = `[
		{"user":"U2","text":"` + strings.Repeat(line, 220) + `<@U3>","ts":"1716370001.000000","reactions":[{"name":"eyes","users":["U9"]}],"files":[{"id":"F1","user":"U3","name":"a.txt","url_private":"https://files.slack.com/plan.txt"}]},
		{"user":"U3","text":"a reply","ts":"1716370002.000000","thread_ts":"1716370001.000000"},
		{"bot_id":"B6","text":"Deployment failed","ts":"1716370003.000000","blocks":[
			{"type":"header","text":{"type":"plain_text","text":"Failed :x:"}},
			{"type":"section","text":{"type":"mrkdwn","text":"On *web-1*"},"fields":[{"type":"mrkdwn","text":"Took 3 s"}]},
			{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"Ask "},{"type":"user","user_id":"U3"},{"type":"text","text":" <now> ","style":{"bold":true}}]},
				{"type":"rich_text_list","style":"ordered","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"Stop"}]},{"type":"rich_text_section","elements":[{"type":"link","url":"https://example.com","text":"Read"}]}]},
				{"type":"rich_text_preformatted","elements":[{"type":"text","text":"a *b*"}]}]},
			{"type":"actions","elements":[{"type":"button","text":{"type":"plain_text","text":"Retry"}}]}]},
		{"user":"U3","text":"typed","ts":"1716370004.000000","blocks":[{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"typed"}]}]}]},
		{"user":"U3","text":"","ts":"1716370005.000000","files":[{"id":"F2","mode":"tombstone"}]},
		{"user":"U3","text":"","ts":"1716370006.000000","files":[{"id":"F3","title":"Sheet","mode":"external","external_url":"https://docs.example.com/s"}]},
		{"user":"U2","text":"See","ts":"1716370007.000000","files":[{"id":"F1","user":"U3","name":"a.txt","url_private":"https://files.slack.com/plan.txt"}]}]`
	with["D1/2024-05-22.json"] = `[{"user":"U2","text":"Between us","ts":"1716370008.000000"}]`
	folder, _ := converted(t, with, false)
	db := imported(t, folder)
	for what, c := range map[string]struct{ sql, want string }{
		"owner":     {"SELECT email FROM users WHERE password_hash <> ''", "ada@example.com"},
		"default":   {"SELECT name FROM channels WHERE is_default", "announcements"},
		"bot":       {"SELECT string_agg(DISTINCT display_name, ',') FROM users JOIN messages ON sender_id = user_id WHERE bot_type IS NOT NULL", "Deploys"},
		"long":      {"SELECT concat_ws(' ', message_id, length(content) BETWEEN 1000 AND 10000, content LIKE '%a.txt](/user_uploads/%', content LIKE '%1 reply in%', content LIKE '%Mei Tan|%') FROM messages WHERE message_id < 4 ORDER BY 1", "1 t f f f\n2 t f f f\n3 t t t t"},
		"all words": {"SELECT sum(regexp_count(split_part(content, '*1 reply in*', 1), 'word'))::text FROM messages WHERE message_id < 4", "4400"},
		"reactions": {"SELECT concat_ws(' ', message_id, display_name) FROM reactions JOIN users USING (user_id)", "1 Slack U9"},
		"reply":     {"SELECT topic FROM messages WHERE content = 'a reply'", "2024-05-22 word word word word word word word word word wor…"},
		"app": {"SELECT content FROM messages WHERE message_id = 5", `**Failed :cross_mark:**

On **web-1**

Took 3 s

Ask @**Mei Tan|3** **<now>**
1. Stop
2. [Read](https://example.com)

` + "```\na *b*\n```"},
		"typed":       {"SELECT content FROM messages WHERE message_id = 6", "typed"},
		"gone":        {"SELECT content FROM messages WHERE message_id = 7", "*(file: this file was deleted, or Slack doesn't give it out)*"},
		"elsewhere":   {"SELECT content FROM messages WHERE message_id = 8", "[Sheet](https://docs.example.com/s)"},
		"same file":   {"SELECT concat_ws(' ', display_name, (SELECT string_agg(message_id::text, ',' ORDER BY message_id) FROM message_files WHERE file_id = f.id)) FROM files f JOIN users ON user_id = uploaded_by WHERE path IS NOT NULL", "Mei Tan 3,9"},
		"mentions":    {"SELECT string_agg(concat_ws(' ', user_id, message_id), ',' ORDER BY message_id, user_id) FROM message_flags WHERE 'mentioned' = ANY(flags)", "3 3,3 5"},
		"all is read": {"SELECT concat_ws(' ', count(*), count(*) FILTER (WHERE in_a_range(user_id, conversation_id * 2 + 1, message_id))) FROM messages JOIN conversation_people USING (conversation_id)", "2 2"},
	} {
		if got := lines(t, db, c.sql); got != c.want {
			t.Errorf("%s:\n%s\nwant\n%s", what, got, c.want)
		}
	}
}

func TestPieces(t *testing.T) {
	code := "before\n```\n" + strings.Repeat("x y z\n", 3000) + "```"
	all := pieces(code)
	for _, p := range all {
		if n := len([]rune(p)); n > maxContent || strings.Count(p, "```")%2 != 0 {
			t.Errorf("%d characters, %d fences", n, strings.Count(p, "```"))
		}
	}
	if got := strings.Count(strings.Join(all, ""), "x y z"); len(all) != 2 || got != 3000 {
		t.Errorf("%d pieces with %d lines", len(all), got)
	}
	if all := pieces(strings.Repeat("é", 25000)); len(all) != 3 || len([]rune(strings.Join(all, ""))) != 25000 {
		t.Errorf("%d pieces", len(all))
	}
}

func TestDivided(t *testing.T) {
	if all := divided(strings.Repeat("a", maxContent), nil, ""); len(all) != 1 {
		t.Errorf("%d messages for one that just fits", len(all))
	}
	// The code ends where the first message does.
	if all := pieces("```\n" + strings.Repeat("a", 9976) + "\n```\n" + strings.Repeat("b", 50)); len(all) != 2 || strings.Contains(all[1], "`") {
		t.Errorf("%d pieces, the last is %q", len(all), all[len(all)-1])
	}
	var links []link
	for range 100 {
		links = append(links, link{strings.Repeat("n", 60), &upload{path: strings.Repeat("p", 60), saved: &attached{}}})
	}
	all := divided(strings.Repeat("a", 4900), links, "*1 reply in* there")
	found := 0
	for _, p := range all {
		if n := len([]rune(p.text)); n > maxContent || strings.Count(p.text, "/user_uploads/") != len(p.uploads) {
			t.Errorf("%d characters, %d files", n, len(p.uploads))
		}
		found += len(p.uploads)
	}
	if found != 100 || !strings.HasSuffix(all[len(all)-1].text, "\n\n*1 reply in* there") {
		t.Errorf("%d files in %d messages", found, len(all))
	}
}

// One address of a file can have expired while another works.
func TestOtherAddress(t *testing.T) {
	with := maps.Clone(workspace)
	share := func(day, address string) string {
		return `{"user":"U2","text":"","ts":"17165` + day + `0000.000000","files":[{"id":"F9","name":"a.txt","url_private":"https://files.slack.com/` + address + `"}]}`
	}
	maps.DeleteFunc(with, func(name, _ string) bool { return strings.Contains(name, "/") })
	with["general/2024-05-22.json"] = "[" + share("1", "old") + "]"
	with["general/2024-05-23.json"] = "[" + share("2", "older") + "," + share("3", "plan.txt") + "]"
	folder, said := converted(t, with, false)
	if strings.Contains(said, filesGone) {
		t.Error(said)
	}
	if got := lines(t, imported(t, folder), "SELECT string_agg(message_id::text, ',' ORDER BY message_id) FROM message_files"); got != "2,3" {
		t.Error(got)
	}
}

// A full disk isn't a file that Slack no longer has.
func TestFullDisk(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	c := newConverter(Conversion{}, nil, root)
	c.http.Transport = slack(func(string) (int, string, string) { return 200, "text/plain", "text" })
	if err := c.fetch(t.Context(), "https://files.slack.com/a", "missing/a", false); err == nil || errors.Is(err, errGone) {
		t.Error(err)
	}
	w := &written{to: full{}}
	if _, err := io.Copy(w, strings.NewReader("text")); err == nil || w.err == nil {
		t.Error(err, w.err)
	}
}

type full struct{}

func (full) Write([]byte) (int, error) { return 0, errors.New("no space left") }
