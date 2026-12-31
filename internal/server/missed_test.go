package server

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/mail"
	"github.com/occupysaas/whisperwell/internal/mail/mailtest"
	"github.com/occupysaas/whisperwell/internal/notifications"
)

// missing is a site where Mei, who is away, misses what Ada writes.
type missing struct {
	*site
	ada, mei *client
	smtp     *mailtest.Server
	sender   *mail.Sender
	channel  string
}

func newMissing(t *testing.T) *missing {
	s := newSite(t)
	smtp, sender := withMail(s)
	m := &missing{site: s, ada: s.signIn("ada@example.com"), mei: s.signIn("mei@example.com"), smtp: smtp, sender: sender}
	for _, who := range []*client{m.ada, m.mei} {
		who.zulip(200, "POST", "/users/me/subscriptions", form("subscriptions", `[{"name":"Lobby"}]`))
	}
	m.channel = s.one("SELECT channel_id::text FROM channels WHERE name = 'Lobby'")
	m.work()
	return m
}

// work is what the server does every few seconds.
func (m *missing) work() {
	m.t.Helper()
	if err := (&notifications.Service{DB: m.db, Mail: m.sender, Site: mailSite}).Once(m.t.Context()); err != nil {
		m.t.Fatal(err)
	}
}

// later makes everything that waits due, and works.
func (m *missing) later() {
	m.t.Helper()
	m.work()
	m.exec("UPDATE missed_messages SET due = now() WHERE taken IS NULL")
	m.work()
}

func (m *missing) say(topic, text string) string {
	return fmt.Sprint(m.ada.zulip(200, "POST", "/messages", strings.Join([]string{"type=channel", form("to", m.channel), form("topic", topic), form("content", text)}, "&")).at("id"))
}

func (m *missing) write(text string) string {
	return fmt.Sprint(m.ada.zulip(200, "POST", "/messages", strings.Join([]string{"type=direct", form("to", "["+m.site.mei+"]"), form("content", text)}, "&")).at("id"))
}

// body is the text of an email.
func (m *missing) body(n int) string {
	m.t.Helper()
	_, text, _ := mailtest.Read(m.t, m.smtp.Messages()[n].Data)
	return text
}

func (m *missing) waiting() string { return m.one("SELECT count(*)::text FROM missed_messages") }

func (m *missing) set(name, value string) {
	m.t.Helper()
	m.mei.zulip(200, "PATCH", "/settings", form(name, value))
}

func TestMissedDirect(t *testing.T) {
	t.Parallel()
	m := newMissing(t)
	first := m.write("Lunch at **noon**?")
	m.write("Or <later>?")
	m.work()
	equal(t, "before two minutes", len(m.smtp.Messages()), 0)
	equal(t, "wait", m.one("SELECT (max(due) - now() BETWEEN interval '110 seconds' AND interval '121 seconds' AND min(due) = max(due))::text FROM missed_messages"), "true")
	m.later()
	equal(t, "one for both", len(m.smtp.Messages()), 1)
	got := m.body(0)
	equal(t, "to", m.smtp.Messages()[0].To, "mei@example.com")
	for _, want := range []string{"Ada Bello:\nLunch at noon?", "Ada Bello:\nOr <later>?", mailSite + "/direct/" + m.site.ada + "?near=" + first} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %s", want, got)
		}
	}
	equal(t, "left", m.waiting(), "0")
	m.later()
	equal(t, "once", len(m.smtp.Messages()), 1)
}

// TestMissedRules has the same cases as the web app's rules.test.ts.
func TestMissedRules(t *testing.T) {
	t.Parallel()
	m := newMissing(t)
	mention := "@**Mei Tanaka**"
	for i, c := range []struct {
		name, text string
		settings   map[string]string
		own        map[string]string
		policy     string // of the topic
		want       bool
	}{
		{name: "usual message", text: "Hi"},
		{name: "mention", text: mention, want: true},
		{name: "mention, off", text: mention, settings: map[string]string{"enable_offline_email_notifications": "false"}},
		{name: "mention, muted topic", text: mention, policy: "1", want: true},
		{name: "mention, muted channel", text: mention, own: map[string]string{"is_muted": "true"}, want: true},
		{name: "all", text: "@**all**", want: true},
		{name: "topic, not in it", text: "@**topic**"},
		{name: "all, off", text: "@**all**", settings: map[string]string{"wildcard_mentions_notify": "false"}},
		{name: "all, here only", text: "@**all**", settings: map[string]string{"wildcard_mentions_notify": "false"}, own: map[string]string{"wildcard_mentions_notify": "true"}, want: true},
		{name: "all, not here", text: "@**all**", own: map[string]string{"wildcard_mentions_notify": "false"}},
		{name: "all, muted topic", text: "@**all**", policy: "1"},
		{name: "all, muted channel", text: "@**all**", own: map[string]string{"is_muted": "true"}},
		{name: "all, followed", text: "@**all**", policy: "3", settings: map[string]string{"wildcard_mentions_notify": "false", "enable_followed_topic_email_notifications": "false"}, want: true},
		{name: "followed, muted channel", text: "Hi", policy: "3", own: map[string]string{"is_muted": "true"}, want: true},
		{name: "followed, off", text: "Hi", policy: "3", settings: map[string]string{"enable_followed_topic_email_notifications": "false"}},
		{name: "every message", text: "Hi", settings: map[string]string{"enable_stream_email_notifications": "true"}, want: true},
		{name: "every message, not here", text: "Hi", settings: map[string]string{"enable_stream_email_notifications": "true"}, own: map[string]string{"email_notifications": "false"}},
		{name: "every message here", text: "Hi", own: map[string]string{"email_notifications": "true"}, want: true},
		{name: "every message here, muted topic", text: "Hi", policy: "1", own: map[string]string{"email_notifications": "true"}},
		{name: "every message here, muted channel", text: "Hi", own: map[string]string{"is_muted": "true", "email_notifications": "true"}},
		{name: "every message here, unmuted topic", text: "Hi", policy: "2", own: map[string]string{"is_muted": "true", "email_notifications": "true"}, want: true},
	} {
		m.exec("UPDATE users SET settings = '{\"automatically_follow_topics_where_mentioned\": false}' WHERE user_id = $1", m.site.mei)
		m.exec("UPDATE subscriptions SET muted = false, email_notifications = NULL, wildcard_mentions_notify = NULL WHERE user_id = $1", m.site.mei)
		topic := fmt.Sprint("Case ", i)
		for name, value := range c.settings {
			m.set(name, value)
		}
		for name, value := range c.own {
			m.mei.zulip(200, "PATCH", "/users/me/subscriptions/"+m.channel, form("property", name)+"&"+form("value", value))
		}
		if c.policy != "" {
			m.mei.zulip(200, "POST", "/user_topics", strings.Join([]string{form("stream_id", m.channel), form("topic", topic), form("visibility_policy", c.policy)}, "&"))
		}
		before := len(m.smtp.Messages())
		m.say(topic, c.text)
		m.later()
		equal(t, c.name, len(m.smtp.Messages()) > before, c.want)
	}
}

// TestMissedMeanwhile changes something while the email waits.
func TestMissedMeanwhile(t *testing.T) {
	t.Parallel()
	m := newMissing(t)
	for name, change := range map[string]func(id string){
		"read":    func(id string) { m.mei.zulip(200, "POST", "/messages/flags", "messages=["+id+"]&op=add&flag=read") },
		"deleted": func(id string) { m.ada.zulip(200, "DELETE", "/messages/"+id, "") },
		"off": func(string) {
			m.set("enable_offline_email_notifications", "false")
			m.set("enable_followed_topic_email_notifications", "false") // she follows where she is mentioned
		},
		"left": func(string) {
			m.mei.zulip(200, "DELETE", "/users/me/subscriptions", form("subscriptions", `["Lobby"]`))
		},
		"account off": func(string) { m.exec("UPDATE users SET active = false WHERE user_id = $1", m.site.mei) },
	} {
		id := m.say("Plan", "@**Mei Tanaka**")
		m.work()
		equal(t, name+" waits", m.waiting(), "1")
		change(id)
		m.later()
		equal(t, name, len(m.smtp.Messages()), 0)
		equal(t, name+" left", m.waiting(), "0")
		m.exec("UPDATE users SET active = true WHERE user_id = $1", m.site.mei)
		m.mei = m.signIn("mei@example.com")
		m.mei.zulip(200, "POST", "/users/me/subscriptions", form("subscriptions", `[{"name":"Lobby"}]`))
		m.set("enable_offline_email_notifications", "true")
		m.set("enable_followed_topic_email_notifications", "true")
	}
}

func TestMissedWhileThere(t *testing.T) {
	t.Parallel()
	m := newMissing(t)
	m.mei.zulip(200, "POST", "/users/me/presence", "status=active&ping_only=true")
	m.write("Hello")
	m.later()
	equal(t, "she is there", len(m.smtp.Messages()), 0)
	equal(t, "waits", m.waiting(), "1")
	m.exec("UPDATE presence SET last_active = now() - interval '3 minutes'")
	m.later()
	equal(t, "she left", len(m.smtp.Messages()), 1)
	m.exec("UPDATE presence SET last_active = now()")
	m.write("Again")
	m.work()
	m.exec("UPDATE missed_messages SET since = now() - interval '61 minutes'")
	m.later()
	equal(t, "after an hour", m.waiting(), "0")
	equal(t, "nothing more", len(m.smtp.Messages()), 1)
}

func TestMissedWithoutText(t *testing.T) {
	t.Parallel()
	m := newMissing(t)
	secret := func(name string) {
		t.Helper()
		m.say("Hidden plan", "@**Mei Tanaka** the code")
		m.later()
		n := len(m.smtp.Messages())
		if n == 0 {
			t.Fatal("no email")
		}
		whole := m.smtp.Messages()[n-1].Data + m.body(n-1)
		for _, word := range []string{"Ada", "Lobby", "Hidden", "the code"} {
			if strings.Contains(whole, word) {
				t.Errorf("%s: %q in %s", name, word, whole)
			}
		}
	}
	m.set("message_content_in_email_notifications", "false")
	secret("by the person")
	m.set("message_content_in_email_notifications", "true")
	m.ada.zulip(200, "PATCH", "/realm", "message_content_allowed_in_email_notifications=false")
	secret("by the organization")
	m.mei.zulip(400, "PATCH", "/realm", "message_content_allowed_in_email_notifications=true")
}

func TestMissedStop(t *testing.T) {
	t.Parallel()
	m := newMissing(t)
	m.mei.zulip(200, "PATCH", "/users/me/subscriptions/"+m.channel, form("property", "email_notifications")+"&value=true")
	m.write("Hello")
	m.later()
	link := regexp.MustCompile(`/email/stop/[0-9a-f]{64}`).FindString(m.body(0))
	if link == "" || !strings.Contains(m.smtp.Messages()[0].Data, "List-Unsubscribe-Post: List-Unsubscribe=One-Click") {
		t.Fatalf("no link in %s", m.smtp.Messages()[0].Data)
	}
	nobody := m.anonymous()
	press := func(status int, path, body string) {
		t.Helper()
		answer, err := http.Post(nobody.site.url+path, "application/x-www-form-urlencoded", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		_ = answer.Body.Close()
		equal(t, path+" "+body, answer.StatusCode, status)
	}
	const click = "List-Unsubscribe=One-Click"
	press(404, "/email/stop/"+strings.Repeat("0", 64), click)
	press(400, link, "")
	equal(t, "still on", m.one("SELECT count(*)::text FROM users WHERE settings ? 'enable_offline_email_notifications'"), "0")
	press(204, link, click)
	m.write("More")
	m.say("Plan", "@**Mei Tanaka**")
	m.later()
	equal(t, "stopped", len(m.smtp.Messages()), 1)
	press(204, link, click)
}

func TestMissedMailFails(t *testing.T) {
	t.Parallel()
	m := newMissing(t)
	m.smtp.Answer("RCPT", "451 try later")
	m.write("Hello")
	m.later()
	equal(t, "waits for another try", m.one("SELECT tries || ' ' || (taken IS NULL) || ' ' || (due > now() + interval '50 seconds') FROM missed_messages"), "1 true true")
	m.smtp.Answer("RCPT", "ok")
	m.later()
	equal(t, "arrives", len(m.smtp.Messages()), 1)
	m.smtp.Answer("RCPT", "550 no such person")
	m.write("Refused")
	m.later()
	equal(t, "refused for good", m.waiting(), "0")
	m.smtp.Answer("RCPT", "451 try later")
	m.write("Too long")
	m.work()
	m.exec("UPDATE missed_messages SET since = now() - interval '25 hours'")
	m.later()
	equal(t, "gives up after a day", m.waiting(), "0")
}

func TestMissedServers(t *testing.T) {
	t.Parallel()
	m := newMissing(t)
	for i := range 6 {
		m.say(fmt.Sprint("Topic ", i), "@**Mei Tanaka**")
	}
	m.work()
	m.exec("UPDATE missed_messages SET due = now()")
	done := make(chan error)
	for range 3 {
		go func() { done <- (&notifications.Service{DB: m.db, Mail: m.sender, Site: mailSite}).Once(t.Context()) }()
	}
	for range 3 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	equal(t, "one for each topic", len(m.smtp.Messages()), 6)
	// A server that stopped while sending may have sent it.
	m.write("Cut off")
	m.work()
	m.exec("UPDATE missed_messages SET taken = now() - interval '16 minutes'")
	m.work()
	equal(t, "not sent twice", len(m.smtp.Messages()), 6)
	equal(t, "forgotten", m.waiting(), "0")
}

// TestMissedArrivesLate adds a message while another server decides about earlier ones.
func TestMissedArrivesLate(t *testing.T) {
	t.Parallel()
	m := newMissing(t)
	m.write("Early")
	m.work()
	m.exec("UPDATE missed_messages SET due = now()")
	// The rule waits here, so that the message below comes in the middle.
	m.exec("ALTER FUNCTION emails_wanted RENAME TO emails_wanted_now")
	m.exec(`CREATE FUNCTION emails_wanted(person bigint, wanted bigint[]) RETURNS SETOF bigint LANGUAGE plpgsql AS $$
		BEGIN PERFORM pg_advisory_xact_lock(281); RETURN QUERY SELECT * FROM emails_wanted_now(person, wanted); END $$`)
	hold, err := m.db.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Rollback(context.Background())
	if _, err := hold.Exec(t.Context(), "SELECT pg_advisory_xact_lock(281)"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- (&notifications.Service{DB: m.db, Mail: m.sender, Site: mailSite}).Once(t.Context()) }()
	for m.one("SELECT count(*)::text FROM pg_locks WHERE locktype = 'advisory' AND objid = 281 AND NOT granted AND database = (SELECT oid FROM pg_database WHERE datname = current_database())") == "0" {
		time.Sleep(5 * time.Millisecond)
	}
	m.write("Late")
	m.exec("SELECT note_missed(10)")
	if err := hold.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	m.later()
	var all string
	for i := range m.smtp.Messages() {
		all += m.body(i)
	}
	equal(t, "early", strings.Count(all, "Early"), 1)
	equal(t, "late", strings.Count(all, "Late"), 1)
}

func TestEmailTextSettingIsLive(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	queue := mei.zulip(200, "POST", "/register", form("event_types", `["realm"]`)).at("queue_id").(string)
	ada.zulip(200, "PATCH", "/realm", "message_content_allowed_in_email_notifications=false")
	told, _ := mei.nextEvents(queue, "-1")
	event := told[0].(object)
	equal(t, "event", fmt.Sprintln(len(told), event["op"], event["property"], event["value"]), "1 update message_content_allowed_in_email_notifications false\n")
}

// TestMissedOwnTime has a message that waits while another one is due.
func TestMissedOwnTime(t *testing.T) {
	t.Parallel()
	m := newMissing(t)
	m.write("First")
	m.work()
	m.exec("UPDATE missed_messages SET due = now(), tries = 1")
	m.write("Second")
	m.exec("SELECT note_missed(10)")
	m.work()
	equal(t, "one email", len(m.smtp.Messages()), 1)
	if strings.Contains(m.body(0), "Second") {
		t.Error("sent before its time")
	}
	equal(t, "waits", m.waiting(), "1")
}

// TestMissedLongWait fails to send after a wait of a day, and later the person is there.
func TestMissedLongWait(t *testing.T) {
	t.Parallel()
	m := newMissing(t)
	m.set("email_notifications_batching_period_seconds", "86400")
	m.write("Hello")
	m.work()
	equal(t, "wait", m.one("SELECT (due > now() + interval '23 hours')::text FROM missed_messages"), "true")
	m.exec("UPDATE missed_messages SET due = now(), since = now()")
	m.smtp.Answer("RCPT", "451 try later")
	m.work()
	equal(t, "another try", m.waiting(), "1")
	m.smtp.Answer("RCPT", "ok")
	m.later()
	equal(t, "arrives", len(m.smtp.Messages()), 1)
}

// TestMissedReadWhileSending reads a second conversation while the first email is sent.
func TestMissedReadWhileSending(t *testing.T) {
	t.Parallel()
	m := newMissing(t)
	m.say("One", "@**Mei Tanaka**")
	m.say("Two", "@**Mei Tanaka**")
	m.work()
	m.exec("UPDATE missed_messages SET due = now()")
	// As if she read everything as soon as the server had decided.
	m.exec(`CREATE FUNCTION read_all() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
		UPDATE users SET settings = '{"enable_offline_email_notifications": false, "enable_followed_topic_email_notifications": false}' WHERE user_id = OLD.user_id; RETURN NULL; END $$`)
	m.exec("CREATE TRIGGER read_all AFTER DELETE ON missed_messages FOR EACH ROW EXECUTE FUNCTION read_all()")
	m.work()
	equal(t, "only the first", len(m.smtp.Messages()), 1)
	equal(t, "left", m.waiting(), "0")
}

// TestMissedBehindSomeone has a person with much to send, whom another server works on.
func TestMissedBehindSomeone(t *testing.T) {
	t.Parallel()
	m := newMissing(t)
	kim := m.addUser("kim@example.com", "Kim Lee", auth.Member)
	for i := range 3 {
		m.say(fmt.Sprint("Topic ", i), "@**Mei Tanaka**")
	}
	m.exec("SELECT note_missed(10)")
	m.exec(`INSERT INTO missed_messages SELECT $1, message_id, now() - interval '1 hour', now() - interval '1 hour' FROM messages ON CONFLICT DO NOTHING`, m.site.mei)
	m.ada.zulip(200, "POST", "/messages", strings.Join([]string{"type=direct", form("to", "["+kim+"]"), form("content", "Hi Kim")}, "&"))
	m.exec("SELECT note_missed(10)")
	m.exec("UPDATE missed_messages SET due = now() WHERE user_id = $1", kim)
	hold, err := m.db.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Rollback(context.Background())
	if _, err := hold.Exec(t.Context(), "SELECT FROM email_people WHERE user_id = $1 FOR NO KEY UPDATE", m.site.mei); err != nil {
		t.Fatal(err)
	}
	m.work()
	equal(t, "Kim's arrives", len(m.smtp.Messages()), 1)
}

// TestMissedWithoutMail has a second server that can't send email.
func TestMissedWithoutMail(t *testing.T) {
	t.Parallel()
	m := newMissing(t)
	m.write("Waits")
	m.work()
	m.write("New")
	old := m.write("Old")
	m.exec("UPDATE messages SET sent_at = now() - interval '2 hours' WHERE message_id = $1", old)
	if err := (&notifications.Service{DB: m.db}).Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	equal(t, "waiting", m.waiting(), "1")
	equal(t, "new", m.one("SELECT count(*)::text FROM new_messages"), "1")
}

// TestMissedAndDeleting deletes messages while the job looks at them.
func TestMissedAndDeleting(t *testing.T) {
	t.Parallel()
	m := newMissing(t)
	id := m.write("Gone soon")
	hold, err := m.db.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Rollback(context.Background())
	if _, err := hold.Exec(t.Context(), "SELECT FROM messages WHERE message_id = $1 FOR UPDATE", id); err != nil {
		t.Fatal(err)
	}
	// The job passes over it instead of waiting with a lock of its own.
	short, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var looked int
	if err := m.db.QueryRow(short, "SELECT note_missed(10)").Scan(&looked); err != nil {
		t.Fatal(err)
	}
	equal(t, "looked", looked, 0)
	if _, err := hold.Exec(t.Context(), "DELETE FROM messages WHERE message_id = $1", id); err != nil {
		t.Fatal(err)
	}
	if err := hold.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	m.later()
	equal(t, "nothing", len(m.smtp.Messages()), 0)
}
