package server

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// What someone set for topics, against a plain list: the filters, the first unread
// message and the count.
func TestTopicsAgainstAPlainList(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, _ := newPeopleSite(t)
	seed := uint64(time.Now().UnixNano())
	t.Logf("seed %d", seed)
	random := rand.New(rand.NewPCG(seed, 1))
	type message struct {
		id             int
		channel, topic string
		read           bool
	}
	channels, all := []string{}, []*message{}
	for i := range 3 {
		channels = append(channels, s.newChannel(ada, fmt.Sprint("Channel ", i)))
		s.putIn(channels[i], s.ada, s.mei)
	}
	for range 60 {
		m := &message{}
		to := []string{"type", "direct", "to", "[" + s.mei + "]"}
		if random.IntN(6) > 0 {
			m.channel, m.topic = channels[random.IntN(3)], []string{"plan", "lunch", "", "tea"}[random.IntN(4)]
			to = []string{"type", "stream", "to", m.channel, "topic", []string{m.topic, strings.ToUpper(m.topic)}[random.IntN(2)]}
		}
		m.id, _ = strconv.Atoi(number(ada.zulip(200, "POST", "/messages", form(append(to, "content", "x")...)).at("id")))
		all = append(all, m)
	}
	policies, silent := map[string]int{}, map[string]bool{}
	history := []string{}
	for range 60 {
		channel, topic := channels[random.IntN(3)], []string{"plan", "lunch", "", "tea"}[random.IntN(4)]
		switch random.IntN(6) {
		case 0:
			silent[channel] = random.IntN(2) == 0
			mei.zulip(200, "POST", "/users/me/subscriptions/properties", form("subscription_data", fmt.Sprintf(`[{"stream_id":%s,"property":"is_muted","value":%v}]`, channel, silent[channel])))
			history = append(history, fmt.Sprint(channel, " is muted: ", silent[channel]))
		case 1:
			m := all[random.IntN(len(all))]
			m.read = random.IntN(3) > 0
			mei.zulip(200, "POST", "/messages/flags", form("messages", fmt.Sprintf("[%d]", m.id), "op", map[bool]string{true: "add", false: "remove"}[m.read], "flag", "read"))
			history = append(history, fmt.Sprint(m.id, " is read: ", m.read))
		default:
			policies[channel+topic] = random.IntN(4)
			mei.zulip(200, "POST", "/user_topics", form("stream_id", channel, "topic", strings.ToUpper(topic), "visibility_policy", strconv.Itoa(policies[channel+topic])))
			history = append(history, fmt.Sprintf("%s %q: %d", channel, topic, policies[channel+topic]))
		}
		policy := func(m *message) int { return policies[m.channel+m.topic] }
		inMutedTopic := func(m *message) bool { return m.channel != "" && policy(m) == 1 }
		muted := func(m *message) bool { return inMutedTopic(m) || silent[m.channel] && policy(m) < 2 }
		those := func(which func(*message) bool) string {
			ids := []string{}
			for _, m := range all {
				if which(m) {
					ids = append(ids, strconv.Itoa(m.id))
				}
			}
			return strings.Join(ids, " ")
		}
		check := func(what, got, want string) {
			t.Helper()
			if got != want {
				t.Fatalf("%s: %s\nwant %s\n%s", what, got, want, strings.Join(history, "\n"))
			}
		}
		here := `{"operator":"channel","operand":` + channel + `}`
		isIt := func(operator, operand string, negated bool) string {
			return fmt.Sprintf(`{"operator":%q,"operand":%q,"negated":%v}`, operator, operand, negated)
		}
		for _, negated := range []bool{false, true} {
			for _, filter := range []struct {
				operator, operand string
				is                func(*message) bool
			}{
				{"is", "followed", func(m *message) bool { return m.channel != "" && policy(m) == 3 }},
				{"is", "muted", muted},
				{"in", "home", func(m *message) bool { return !muted(m) }},
			} {
				term := isIt(filter.operator, filter.operand, negated)
				check(term, mei.find("["+term+"]"), those(func(m *message) bool { return filter.is(m) != negated }))
				check(term+" here", mei.find("["+here+","+term+"]"), those(func(m *message) bool { return m.channel == channel && filter.is(m) != negated }))
				check(term+" unread", mei.find("["+term+`,["is","unread"]]`), those(func(m *message) bool { return !m.read && filter.is(m) != negated }))
			}
		}
		check("in:all", mei.find(`[["in","all"]]`), those(func(*message) bool { return true }))
		first := func(narrow string, which func(*message) bool) {
			t.Helper()
			want := strconv.Itoa(newestMessage)
			if at := slices.IndexFunc(all, which); at >= 0 {
				want = strconv.Itoa(all[at].id)
			}
			check("first unread of "+narrow, number(mei.zulip(200, "GET", "/messages?"+form("anchor", "first_unread", "num_before", "0", "num_after", "0", "narrow", narrow), "").at("anchor")), want)
		}
		first("[]", func(m *message) bool { return !m.read && !muted(m) })
		first("["+here+"]", func(m *message) bool { return !m.read && m.channel == channel && !inMutedTopic(m) })
		counts := mei.zulip(200, "POST", "/register", form("fetch_event_types", `["message","update_message_flags"]`, "event_types", "[]"))
		check("count", number(counts.at("unread_msgs", "count")), strconv.Itoa(len(strings.Fields(those(func(m *message) bool { return !m.read && !muted(m) })))))
	}
}

func TestTopicSettings(t *testing.T) {
	t.Parallel()
	s, ada, mei, noam, noamID := newPeopleSite(t)
	lobby, secret := s.newChannel(ada, "Lobby"), s.newChannel(ada, "Secret", "invite_only", "true")
	s.putIn(lobby, s.ada, s.mei, noamID)
	s.putIn(secret, s.ada, noamID)
	set := func(c *client, status int, channel, topic, policy string) object {
		t.Helper()
		return c.zulip(status, "POST", "/user_topics", form("stream_id", channel, "topic", topic, "visibility_policy", policy)).body.(object)
	}
	topics := func(c *client, more ...string) string {
		t.Helper()
		list := []string{}
		for _, one := range c.zulip(200, "POST", "/register", form(append([]string{"fetch_event_types", `["user_topic"]`, "event_types", "[]"}, more...)...)).at("user_topics").([]any) {
			list = append(list, fmt.Sprint(one.(object)["stream_id"], " ", one.(object)["topic_name"], " ", one.(object)["visibility_policy"]))
		}
		return strings.Join(list, ", ")
	}
	names := func(c *client) string {
		t.Helper()
		list := []string{}
		for _, one := range c.zulip(200, "POST", "/register", form("fetch_event_types", `["muted_topics"]`, "event_types", "[]")).at("muted_topics").([]any) {
			list = append(list, fmt.Sprint(one.([]any)[0], " ", one.([]any)[1]))
		}
		return strings.Join(list, ", ")
	}
	events := func() string { return s.one("SELECT count(*)::text FROM events WHERE kind = 'user_topic'") }

	set(mei, 200, lobby, "Plan", "1")
	set(mei, 200, lobby, "plan", "1") // the same, so nobody hears of it
	set(mei, 200, lobby, "Nothing", "0")
	equal(t, "events", events(), "1")
	equal(t, "one", topics(mei), lobby+" Plan 1")
	equal(t, "names", names(mei), "Lobby Plan")
	set(mei, 200, lobby, "PLAN", "3")
	set(mei, 200, lobby, "general chat", "1")
	equal(t, "two", topics(mei), lobby+" Plan 3, "+lobby+" general chat 1")
	equal(t, "without a name", topics(mei, "client_capabilities", `{"notification_settings_null":true,"empty_topic_name":true}`), lobby+" Plan 3, "+lobby+"  1")
	set(mei, 200, lobby, "", "0")
	mei.zulip(200, "PATCH", "/users/me/subscriptions/muted_topics", form("stream", "lobby", "topic", "Old", "op", "add"))
	equal(t, "names", names(mei), "Lobby Old")
	mei.zulip(200, "PATCH", "/users/me/subscriptions/muted_topics", form("stream_id", lobby, "topic", "old", "op", "remove"))
	equal(t, "names", names(mei), "")
	if _, ok := mei.zulip(200, "POST", "/register", form("fetch_event_types", `["muted_topics","user_topic"]`, "event_types", "[]")).body.(object)["muted_topics"]; ok {
		t.Error("the old list comes beside the new one")
	}

	mei.zulip(200, "PATCH", "/users/me/subscriptions/muted_topics", form("stream", "lobby", "topic", "Old", "op", "add"))
	s.exec("UPDATE channels SET archived = true WHERE channel_id = $1", lobby)
	equal(t, "names of archived ones", names(mei), "")
	equal(t, "topics of archived ones", topics(mei), lobby+" Plan 3, "+lobby+" Old 1")
	equal(t, "a list for each change", s.one("SELECT (count(*) - (SELECT count(*) FROM events WHERE kind = 'user_topic'))::text FROM events WHERE kind = 'muted_topics'"), "1")
	s.exec("UPDATE channels SET archived = false WHERE channel_id = $1", lobby)

	// A private channel is like one that doesn't exist.
	for _, channel := range []string{secret, "999999"} {
		for _, policy := range []string{"0", "1"} {
			equal(t, "unknown", fmt.Sprint(set(mei, 400, channel, "x", policy)["msg"]), "Invalid channel ID")
		}
	}
	for _, name := range []string{"Secret", "Nowhere"} {
		mei.refused("Invalid channel name '"+name+"'", "PATCH", "/users/me/subscriptions/muted_topics", form("stream", name, "topic", "x", "op", "add"))
		mei.refused("Topic is not muted", "PATCH", "/users/me/subscriptions/muted_topics", form("stream", name, "topic", "x", "op", "remove"))
	}
	set(mei, 400, lobby, "x", "4")
	set(mei, 400, lobby, strings.Repeat("é", 61), "1")

	// Whoever left can still take back what they set, but doesn't hear a new name.
	set(noam, 200, secret, "x", "1")
	equal(t, "names", names(noam), "Secret x")
	s.exec("UPDATE subscriptions SET active = false WHERE channel_id = $1 AND user_id = $2", secret, noamID)
	equal(t, "names", names(noam), "")
	heard := func() string {
		return s.one("SELECT count(*)::text FROM events WHERE kind = 'muted_topics' AND $1 = ANY(people)", noamID)
	}
	before := heard()
	s.exec("UPDATE channels SET name = 'Hidden' WHERE channel_id = $1", secret)
	equal(t, "what someone who left hears", heard(), before)
	s.exec("UPDATE channels SET name = 'Secret' WHERE channel_id = $1", secret)
	equal(t, "not another", fmt.Sprint(set(noam, 400, secret, "y", "1")["msg"]), "Invalid channel ID")
	noam.refused("Topic is not muted", "PATCH", "/users/me/subscriptions/muted_topics", form("stream", "Secret", "topic", "x", "op", "remove")) // nor what it's called
	set(noam, 200, secret, "x", "0")
	equal(t, "none", topics(noam), "")
}

func TestFollowingOwnTopics(t *testing.T) {
	t.Parallel()
	s, ada, mei, noam, noamID := newPeopleSite(t)
	lobby := s.newChannel(ada, "Lobby")
	secret := s.newChannel(ada, "Secret", "invite_only", "true", "history_public_to_subscribers", "false")
	s.putIn(lobby, s.ada, s.mei, noamID)
	s.putIn(secret, s.ada)
	send := func(c *client, channel, topic, want string) {
		t.Helper()
		answer := c.zulip(200, "POST", "/messages", form("type", "stream", "to", channel, "topic", topic, "content", "x")).body.(object)
		got := "nothing"
		if policy, ok := answer["automatic_new_visibility_policy"]; ok {
			got = fmt.Sprint(policy)
		}
		equal(t, "sending to "+topic, got, want)
	}
	send(mei, lobby, "Plan", "3")
	send(mei, lobby, "plan", "nothing")
	send(noam, lobby, "PLAN", "nothing")
	set := func(c *client, topic, policy string) {
		c.zulip(200, "POST", "/user_topics", form("stream_id", lobby, "topic", topic, "visibility_policy", policy))
	}
	set(noam, "Plan", "1")
	send(noam, lobby, "Plan", "nothing") // they muted it themselves
	s.exec("UPDATE subscriptions SET muted = true WHERE channel_id = $1 AND user_id = $2", lobby, noamID)
	send(noam, lobby, "Plan", "2")
	send(noam, lobby, "Plan", "nothing")
	set(noam, "Plan", "0")
	send(noam, lobby, "Plan", "2")
	send(noam, lobby, "Another", "3")
	send(noam, lobby, "Another", "nothing")
	mei.zulip(200, "POST", "/messages", form("type", "direct", "to", "["+noamID+"]", "content", "x"))

	// Someone who can't read the older messages started the topic, as far as they know.
	send(ada, secret, "Plan", "3")
	s.putIn(secret, s.mei)
	send(mei, secret, "Plan", "3")

	// Of several who start a topic at the same moment, one does.
	started := make(chan int)
	for _, c := range []*client{ada, mei, noam} {
		go func() {
			answer := c.zulip(200, "POST", "/messages", form("type", "stream", "to", lobby, "topic", "Race", "content", "x")).body.(object)
			if fmt.Sprint(answer["automatic_new_visibility_policy"]) == "3" {
				started <- 1
			} else {
				started <- 0
			}
		}()
	}
	equal(t, "who started it", <-started+<-started+<-started, 1)
}

// Someone mutes a topic while a message of theirs starts it.
func TestMutingWhileStartingATopic(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, _ := newPeopleSite(t)
	lobby := s.newChannel(ada, "Lobby")
	s.putIn(lobby, s.mei)
	tx, err := s.db.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := tx.Exec(t.Context(), "SELECT set_topic($1, $2, 'Plan', 1::smallint)", s.mei, lobby); err != nil {
		t.Fatal(err)
	}
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		mei.zulip(200, "POST", "/messages", form("type", "stream", "to", lobby, "topic", "plan", "content", "x"))
	}()
	for end := time.Now().Add(10 * time.Second); s.one("SELECT count(*)::text FROM pg_stat_activity WHERE datname = current_database() AND wait_event = 'advisory'") == "0"; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the message doesn't wait")
		}
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	<-sent
	equal(t, "still muted", s.one("SELECT string_agg(topic || ' ' || policy, ', ') FROM user_topics"), "Plan 1")
}

func TestRecentConversations(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, noamID := newPeopleSite(t)
	write := func(c *client, people ...string) string {
		return number(c.zulip(200, "POST", "/messages", form("type", "direct", "to", "["+strings.Join(people, ",")+"]", "content", "x")).at("id"))
	}
	write(ada, s.mei)
	group := write(ada, s.mei, noamID)
	pair := write(mei, s.ada)
	self := write(mei, s.mei)
	write(ada, noamID)
	got := []string{}
	for _, one := range mei.zulip(200, "POST", "/register", form("fetch_event_types", `["recent_private_conversations"]`, "event_types", "[]")).at("recent_private_conversations").([]any) {
		got = append(got, fmt.Sprintf("%v%v", one.(object)["user_ids"], one.(object)["max_message_id"]))
	}
	equal(t, "conversations", strings.Join(got, ", "), fmt.Sprintf("[]%s, [%s]%s, [%s %s]%s", self, s.ada, pair, s.ada, noamID, group))
}
