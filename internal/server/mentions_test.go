package server

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/markup"
)

func TestRenderMentions(t *testing.T) {
	s, a, b, n, id := newPeopleSite(t)
	c := s.newChannel(a, "Tea")
	s.putIn(c, s.ada, s.mei, id)
	preview := func(body string) string {
		return a.zulip(200, "POST", "/messages/render", form("content", body)).at("rendered").(string)
	}
	body := "**hello** @**|" + id + "** #**Tea**"
	html := preview(body)
	if !strings.Contains(html, "Noam Levy") || !strings.Contains(html, "<strong>hello</strong>") {
		t.Fatal(html)
	}
	equal(t, "preview", n.find(`[["is","mentioned"]]`), "")
	m := a.say(c, "Plan", body)
	equal(t, "raw", n.zulip(200, "GET", "/messages/"+m+"?apply_markdown=false", "").at("message", "content"), body)
	equal(t, "lower case", preview("**hello** @**noam levy** #**Tea**"), html)
	equal(t, "saved", n.zulip(200, "GET", "/messages/"+m, "").at("message", "content"), html)
	equal(t, "mentions", n.find(`[["is","mentioned"]]`), m)
	equal(t, "unread", fmt.Sprint(n.zulip(200, "POST", "/register", form("event_types", "[]", "fetch_event_types", `["message","update_message_flags"]`)).at("unread_msgs", "mentions")), "["+m+"]")
	equal(t, "follow", s.one("SELECT policy::text FROM user_topics WHERE user_id=$1 AND channel_id=$2", id, c), "3")
	last := a.say(c, "plan", "More") // topics differ only in letters, not in capitals
	equal(t, "topic", strings.Contains(preview("#**tea>PLAN**"), "/topic/PLAN/with/"+last+`"`), true)
	hidden := s.newChannel(a, "Secret")
	s.exec("UPDATE channels SET private = true WHERE channel_id = $1", hidden)
	s.exec("DELETE FROM subscriptions WHERE channel_id = $1", hidden)
	equal(t, "administrator outside", strings.Contains(preview("#**Secret**"), "href"), false)
	s.exec("DELETE FROM messages WHERE message_id = $1", last)
	silent := a.say(c, "Plan", "> @**Noam Levy**\n\n`@**Noam Levy**`\n\n```quote\n@**Noam Levy**\n```")
	equal(t, "negative", n.find(`[{"operator":"is","operand":"mentioned","negated":true},{"operator":"channel","operand":"Tea"}]`), silent)
	inner := s.newGroup(a, "Inner", "members=["+id+"]")
	outer := s.newGroup(a, "Outer", "subgroups=["+inner+"]")
	s.exec("INSERT INTO user_mutes(user_id,muted) VALUES($1,$2)", id, s.mei)
	g := b.say(c, "Group", "@*Outer* @*Inner* @**all**")
	equal(t, "muted", fmt.Sprint(n.zulip(200, "GET", "/messages/"+g, "").at("message", "flags")), "[read mentioned stream_wildcard_mentioned wildcard_mentioned]")
	s.exec("UPDATE groups SET can_mention_group=system_group('role:nobody') WHERE group_id=$1", outer)
	b.refused("You are not allowed to mention user group 'Outer'.", "POST", "/messages", form("type", "channel", "to", c, "topic", "Plan", "content", "@*Outer*"))
	a.refused("Unable to render message", "POST", "/messages/render", form("content", strings.Repeat(">", 100)+"x"))
	a.refused("Unable to render message", "POST", "/messages", form("type", "channel", "to", c, "topic", "Limit", "content", strings.Repeat(">", 100)+"x"))
	equal(t, "no partial sends", s.count("SELECT count(*) FROM messages WHERE channel_id IS NOT NULL"), 3)
	old := s.one("INSERT INTO messages(channel_id,sender_id,topic,content) VALUES($1,$2,'Old','<b> **hello**') RETURNING message_id::text", c, s.ada)
	equal(t, "legacy", n.zulip(200, "GET", "/messages/"+old, "").at("message", "content"), "<p>&lt;b&gt; **hello**</p>")
	bot := s.one("SELECT user_id::text FROM users WHERE server_bot='notices'")
	equal(t, "hidden", strings.Contains(preview("@**|"+bot+"**"), "data-user-id"), false)
}

func TestMentionThreshold(t *testing.T) {
	s, a, b, _, _ := newPeopleSite(t)
	c := s.newChannel(a, "Tea")
	s.putIn(c, s.mei)
	for i := 1; i <= 15; i++ {
		id := s.addUser(fmt.Sprintf("member%d@example.com", i), fmt.Sprintf("Member %d", i), auth.Member)
		s.putIn(c, id)
		s.exec("INSERT INTO messages(channel_id,sender_id,topic,content) VALUES($1,$2,'Plan','Hi')", c, id)
		if i == 14 {
			b.say(c, "Plan", "@**all** @**topic**")
		}
	}
	for name, kind := range map[string]string{"all": "channel", "topic": "topic"} {
		b.refused("You do not have permission to use "+kind+" wildcard mentions in this "+kind+".", "POST", "/messages", form("type", "channel", "to", c, "topic", "Plan", "content", "@**"+name+"**"))
	}
	equal(t, "rollback", s.one("SELECT count(*)::text FROM messages WHERE channel_id=$1", c), "16")
	s.putIn(c, s.ada)
	a.say(c, "Plan", "@**all** @**topic**")
	s.exec("UPDATE permissions SET can_mention_many_users_group=system_group('role:everyone')")
	b.say(c, "Plan", "@**all** @**topic**")
}

// Whoever can't read the older messages of a channel doesn't learn how many people wrote them.
func TestMentionHiddenAuthors(t *testing.T) {
	s, a, b, _, _ := newPeopleSite(t)
	c := s.newChannel(a, "Secret", "invite_only", "true", "history_public_to_subscribers", "false")
	for i := range 16 {
		id := s.addUser(fmt.Sprintf("member%d@example.com", i), fmt.Sprintf("Member %d", i), auth.Member)
		s.putIn(c, id)
		s.exec("INSERT INTO messages(channel_id,sender_id,topic,content) VALUES($1,$2,'Plan','Hi')", c, id)
	}
	s.putIn(c, s.ada, s.mei)
	a.say(c, "Plan", "Welcome")
	m := b.say(c, "plan", "@**topic**")
	equal(t, "told", s.one("SELECT string_agg(user_id::text, ',' ORDER BY user_id) FROM message_flags WHERE message_id=$1 AND 'topic_wildcard_mentioned'=ANY(flags)", m),
		s.one("SELECT string_agg(user_id::text, ',' ORDER BY user_id) FROM users WHERE user_id IN ($1,$2)", s.ada, s.mei))
	s.exec("UPDATE channels SET shared_history=true WHERE channel_id=$1", c)
	b.refused("You do not have permission to use topic wildcard mentions in this topic.", "POST", "/messages", form("type", "channel", "to", c, "topic", "Plan", "content", "@**topic**"))
}

func TestMentionSimilarGroups(t *testing.T) {
	s, a, _, n, id := newPeopleSite(t)
	c := s.newChannel(a, "Tea")
	s.putIn(c, s.ada, id)
	s.newGroup(a, "Ops", "members=["+id+"]")
	a.say(c, "Plan", "@*ops*")
	equal(t, "one group", len(strings.Fields(n.find(`[["is","mentioned"]]`))), 1)
	s.newGroup(a, "ops")
	a.say(c, "Plan", "@*Ops* @*ops*")
	equal(t, "neither", len(strings.Fields(n.find(`[["is","mentioned"]]`))), 1)
}

// Not parallel, because it changes what all the tests share.
func TestUnsafeHTML(t *testing.T) {
	s, a, _, _, _ := newPeopleSite(t)
	c := s.newChannel(a, "Tea")
	s.putIn(c, s.ada)
	m := a.say(c, "Plan", "**hello**")
	content := func() any { return a.zulip(200, "GET", "/messages/"+m, "").at("message", "content") }
	equal(t, "HTML", content(), "<p><strong>hello</strong></p>")
	defer func(old []int32) { markup.Unsafe = old }(markup.Unsafe)
	markup.Unsafe = []int32{markup.Version}
	equal(t, "as written", content(), "<p>**hello**</p>")
}

func TestMentionFollowing(t *testing.T) {
	s, a, b, n, id := newPeopleSite(t)
	bot := s.one(`INSERT INTO users (email, display_name, password_hash, bot_type, bot_owner_id)
 VALUES ('helper-bot@example.com', 'Helper', '', 1, $1) RETURNING user_id::text`, s.mei)
	c := s.newChannel(a, "Tea")
	d := s.newChannel(a, "Lunch")
	for _, channel := range []string{c, d} {
		s.putIn(channel, s.ada, s.mei, id, bot)
	}
	s.exec(`UPDATE users SET settings='{"automatically_follow_topics_policy":4}' WHERE user_id IN ($1,$2)`, s.ada, s.mei)
	s.exec(`UPDATE users SET settings='{"automatically_follow_topics_where_mentioned":false}' WHERE user_id=$1`, id)
	s.exec("SELECT set_topic($1,$2,'Plan',1::smallint)", s.mei, c)
	text := "@**|" + s.ada + "** @**|" + s.mei + "** @**Noam Levy** @**Helper**"
	var wg sync.WaitGroup
	wg.Go(func() { a.say(c, "Plan", text) })
	wg.Go(func() { b.say(d, "Plan", text) })
	wg.Wait()
	equal(t, "policies", s.one("SELECT string_agg(policy::text,',' ORDER BY channel_id,user_id) FROM user_topics"), "3,1,3,3")
	equal(t, "bot", s.one("SELECT count(*)::text FROM message_flags WHERE user_id=$1", bot), "2")
	n.zulip(200, "POST", "/messages/flags/narrow", form("anchor", "oldest", "num_before", "0", "num_after", "1", "narrow", `[["is","mentioned"]]`, "op", "add", "flag", "starred"))
	equal(t, "flag limit", s.count("SELECT count(*) FROM message_flags WHERE 'starred'=ANY(flags)"), 1)
	equal(t, "still mentioned", len(strings.Fields(n.find(`[["is","mentioned"]]`))), 2)
}

func TestMentionVisibility(t *testing.T) {
	s, a, _, n, id := newPeopleSite(t)
	guest := s.addUser("guest@example.com", "Noam Levy", auth.Guest)
	hidden := s.newChannel(a, "Secret", "invite_only", "true")
	s.putIn(hidden, s.ada)
	g := s.signIn("guest@example.com")
	html := g.zulip(200, "POST", "/messages/render", form("content", "#**Secret** @**Noam Levy**")).at("rendered").(string)
	if strings.Contains(html, "data-") || strings.Contains(html, "href") {
		t.Fatal(html)
	}
	m := a.tell(id+","+guest, "@**Noam Levy** @**|"+id+"** @**topic**")
	equal(t, "ambiguous", g.find(`[["is","mentioned"]]`), "")
	equal(t, "number", n.find(`[["is","mentioned"]]`), m)
	all := a.tell(id+","+guest, "@**everyone**")
	equal(t, "direct", g.find(`[["is","mentioned"]]`), all)
	a.say(hidden, "Plan", "@**|"+id+"**")
	equal(t, "no access", n.find(`[["is","mentioned"]]`), m+" "+all)
}
