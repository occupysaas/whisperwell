package server

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/messages"
	"github.com/occupysaas/whisperwell/internal/people"
)

func (s *site) deleteOld() {
	s.t.Helper()
	posts := &messages.Service{DB: s.db, People: &people.Service{DB: s.db, Auth: &auth.Service{DB: s.db}}}
	if err := posts.DeleteOld(s.t.Context()); err != nil {
		s.t.Fatal(err)
	}
}

// age makes messages older, and wait ends the day before a stricter rule counts.
func (s *site) age(days int, ids ...string) {
	s.t.Helper()
	s.exec("UPDATE messages SET sent_at = sent_at - make_interval(days => $1) WHERE message_id = ANY ($2::text[]::bigint[])", days, ids)
	s.exec("DELETE FROM channel_days")
	s.exec("INSERT INTO channel_days SELECT channel_id, (sent_at AT TIME ZONE 'UTC')::date, count(*) FROM messages WHERE channel_id IS NOT NULL GROUP BY 1, 2")
}

func (s *site) wait() {
	s.t.Helper()
	s.exec("UPDATE retention SET starts_at = starts_at - interval '25 hours'")
}

func (s *site) left() string {
	s.t.Helper()
	return s.one("SELECT coalesce(string_agg(content, ' ' ORDER BY message_id), '') FROM messages")
}

func TestRetentionRules(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, _ := newPeopleSite(t)
	s.addUser("ines@example.com", "Ines Duarte", auth.Administrator)
	ines := s.signIn("ines@example.com")
	tea := s.newChannel(ada, "Tea")
	rule := func(days string) string { return form("message_retention_days", days) }
	for _, days := range []string{"30", `"unlimited"`} {
		ines.refused("Must be an organization owner", "PATCH", "/realm", rule(days))
		ines.refused("Must be an organization owner", "PATCH", "/streams/"+tea, rule(days))
	}
	ines.want(403, "GET", "/whisperwell/1/retention", "")
	ada.want(400, "GET", "/whisperwell/1/retention?days=0", "")
	for _, days := range []string{"0", "-1", `"soon"`, `"realm_default"`, "3000000000"} {
		ada.refused("Bad value for 'message_retention_days': "+strings.Trim(days, `"`), "PATCH", "/realm", rule(days))
	}
	starts := func(place string) bool {
		return ada.want(200, "GET", "/whisperwell/1/retention"+place, "").at("startsAt") != nil
	}
	realm := func() string {
		return fmt.Sprint(mei.zulip(200, "POST", "/register", form("event_types", "[]", "fetch_event_types", `["realm"]`)).at("realm_message_retention_days"))
	}
	channel := func() string {
		return fmt.Sprint(mei.zulip(200, "GET", "/streams/"+tea, "").at("stream", "message_retention_days"))
	}
	equal(t, "at first", realm()+" "+channel(), "-1 <nil>")
	q := mei.zulip(200, "POST", "/register", form("event_types", `["realm","stream"]`))
	queue, last := q.at("queue_id").(string), number(q.at("last_event_id"))

	ada.zulip(200, "PATCH", "/realm", rule("30"))
	events, last := mei.nextEvents(queue, last)
	equal(t, "the organization's event", fmt.Sprint(events[0].(map[string]any)["op"], events[0].(map[string]any)["property"], events[0].(map[string]any)["value"]), "updatemessage_retention_days30")
	equal(t, "both wait", fmt.Sprint(starts(""), starts("?channel="+tea)), "true true")
	ada.zulip(200, "PATCH", "/streams/"+tea, rule(`"unlimited"`))
	events, _ = mei.nextEvents(queue, last)
	equal(t, "the channel's event", fmt.Sprint(events[0].(map[string]any)["property"], events[0].(map[string]any)["value"]), "message_retention_days-1")
	equal(t, "values", realm()+" "+channel(), "30 -1")
	equal(t, "what keeps more counts at once", fmt.Sprint(starts(""), starts("?channel="+tea)), "true false")
	s.wait()
	equal(t, "after a day", starts(""), false)
	ada.zulip(200, "PATCH", "/realm", rule("60"))
	equal(t, "more days", starts(""), false)
	ada.zulip(200, "PATCH", "/realm", rule("20"))
	equal(t, "fewer days", starts(""), true)
	ada.zulip(200, "PATCH", "/streams/"+tea, rule(`"realm_default"`))
	equal(t, "as the organization, a day later", channel()+fmt.Sprint(starts("?channel="+tea)), "<nil>true")
	equal(t, "in the log", s.count("SELECT count(*) FROM audit_entries WHERE changes::text LIKE '%message_retention_days%'"), 5)
	made := s.newChannel(ada, "Short", "message_retention_days", "7")
	equal(t, "a new one", fmt.Sprint(mei.zulip(200, "GET", "/streams/"+made, "").at("stream", "message_retention_days")), "7")
}

func TestDeleteOld(t *testing.T) {
	t.Parallel()
	s, ada, mei, noam, noamID := newPeopleSite(t)
	tea, forever := s.newChannel(ada, "Tea"), s.newChannel(ada, "Forever", "message_retention_days", `"unlimited"`)
	secret := s.newChannel(ada, "Secret", "invite_only", "true", "history_public_to_subscribers", "false")
	for _, channel := range []string{tea, forever, secret} {
		s.putIn(channel, s.ada, s.mei)
	}
	s.putIn(tea, noamID)
	picture, _ := uploaded(t, mei.postFiles(200, filePart{"a.txt", "text/plain", []byte("once")}))
	both, _ := uploaded(t, mei.postFiles(200, filePart{"b.txt", "text/plain", []byte("twice")}))
	direct := func(text string) string {
		return number(mei.zulip(200, "POST", "/messages", form("type", "direct", "to", "["+s.ada+"]", "content", text)).at("id"))
	}
	old := []string{
		mei.say(tea, "Plan", "a"), mei.say(tea, "Plan", "b"), mei.say(tea, "Other", "[c]("+picture+")"), mei.say(tea, "Other", "[d]("+both+")"),
		mei.say(secret, "Plan", "e"), direct("f"), mei.say(forever, "Plan", "g"),
	}
	s.putIn(secret, noamID)
	old = append(old, mei.say(secret, "Plan", "h"))
	mei.say(tea, "Plan", "[i]("+both+")")
	direct("j")
	s.age(40, old...)
	all := s.left()

	register := func(c *client, more ...string) (string, string) {
		q := c.zulip(200, "POST", "/register", form(append([]string{"event_types", `["delete_message","attachment"]`}, more...)...))
		return q.at("queue_id").(string), number(q.at("last_event_id"))
	}
	meis, meiLast := register(mei, "client_capabilities", `{"bulk_message_deletion":true}`)
	noams, noamLast := register(noam)
	ada.zulip(200, "PATCH", "/realm", form("message_retention_days", "30"))
	equal(t, "how many", fmt.Sprint(ada.want(200, "GET", "/whisperwell/1/retention?days=30", "").at("messages")), "7")
	equal(t, "in a channel", fmt.Sprint(ada.want(200, "GET", "/whisperwell/1/retention?days=30&channel="+secret, "").at("messages")), "2")
	s.deleteOld()
	equal(t, "not on the first day", s.left(), all)
	s.wait()
	s.deleteOld()
	equal(t, "what stays", s.left(), "g [i]("+both+") j")

	told := func(c *client, queue, last string) string {
		events, _ := c.nextEvents(queue, last)
		out := []string{}
		for _, e := range events {
			one := e.(map[string]any)
			if one["type"] == "attachment" {
				out = append(out, fmt.Sprint(one["op"]))
				continue
			}
			ids := fmt.Sprint(one["message_ids"], one["message_id"])
			for i, id := range old {
				ids = strings.ReplaceAll(ids, id, string("abcdefgh"[i]))
			}
			out = append(out, strings.ReplaceAll(fmt.Sprint(one["message_type"], one["topic"], ids), "<nil>", "-"))
		}
		return strings.Join(out, "; ")
	}
	time.Sleep(time.Second) // each batch arrives on its own
	equal(t, "Mei hears", told(mei, meis, meiLast), "streamOther[c d] -; streamPlan[a b] -; remove; update; streamPlan[e] -; streamPlan[h] -; private-[f] -")
	equal(t, "Noam hears", told(noam, noams, noamLast), "streamOther- c; streamOther- d; streamPlan- a; streamPlan- b; streamPlan- h")
	equal(t, "files", s.one("SELECT string_agg(name, ' ') FROM files"), "b.txt")
	equal(t, "counts", s.one("SELECT string_agg(n::text, ' ' ORDER BY channel_id) FROM (SELECT channel_id, sum(messages) AS n FROM channel_days GROUP BY channel_id) d"), "1 1 0")
	equal(t, "not in the log", s.count("SELECT count(*) FROM audit_entries WHERE category = 'messages'"), 0)
}

// More than one batch, one message that is being changed, and two servers at once.
func TestDeleteOldInBatches(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, _ := newPeopleSite(t)
	tea := s.newChannel(ada, "Tea", "message_retention_days", "30")
	s.putIn(tea, s.mei)
	s.wait()
	held := mei.say(tea, "Plan", "held")
	s.exec("INSERT INTO messages (sender_id, channel_id, topic, content, rendered_content, rendered_content_version, sent_at) SELECT $1, $2, 'Plan', 'x', '<p>x</p>', 1, now() - interval '40 days' FROM generate_series(1, 1200)", s.mei, tea)
	s.age(40, held)
	tx, err := s.db.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), "SELECT FROM messages WHERE message_id = $1 FOR UPDATE", held); err != nil {
		t.Fatal(err)
	}
	other := make(chan struct{})
	go func() { defer close(other); s.deleteOld() }()
	s.deleteOld()
	<-other
	equal(t, "the one in use stays", s.left(), "held")
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.deleteOld()
	equal(t, "the next time", s.left(), "")
}

// A deletion that began before the owner took a rule back, and only then gets its turn.
func TestDeleteOldAfterTheRuleChanged(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, _ := newPeopleSite(t)
	tea := s.newChannel(ada, "Tea", "message_retention_days", "30")
	s.putIn(tea, s.mei)
	s.wait()
	s.age(40, mei.say(tea, "Plan", "old"))
	tx, err := s.db.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := tx.Exec(t.Context(), "SELECT now()"); err != nil {
		t.Fatal(err)
	}
	ada.zulip(200, "PATCH", "/streams/"+tea, form("message_retention_days", `"unlimited"`))
	var deleted int
	if err := tx.QueryRow(t.Context(), "SELECT delete_old($1, 500)", tea).Scan(&deleted); err != nil || deleted != 0 {
		t.Errorf("deleted %d messages by the old rule: %v", deleted, err)
	}
}
