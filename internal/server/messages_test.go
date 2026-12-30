package server

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/occupysaas/whisperwell/internal/auth"
)

// say sends to a channel and returns the message's number.
func (c *client) say(channel, topic, text string) string {
	c.site.t.Helper()
	return number(c.zulip(200, "POST", "/messages", form("type", "channel", "to", channel, "topic", topic, "content", text)).at("id"))
}

// tell sends to people, whose numbers have commas between them.
func (c *client) tell(people, text string) string {
	c.site.t.Helper()
	return number(c.zulip(200, "POST", "/messages", form("type", "direct", "to", "["+people+"]", "content", text)).at("id"))
}

// find lists the numbers that a list of messages has.
func (c *client) find(narrow string, more ...string) string {
	c.site.t.Helper()
	values := append([]string{"anchor", "newest", "num_before", "100", "num_after", "0"}, more...)
	if narrow != "" {
		values = append(values, "narrow", narrow)
	}
	return strings.Join(c.zulip(200, "GET", "/messages?"+form(values...), "").numbers("messages", "id"), " ")
}

func (c *client) refused(want, method, path, body string) {
	c.site.t.Helper()
	if got := c.zulip(400, method, path, body).at("msg"); got != want {
		c.site.t.Errorf("%s %s %s: %q, want %q", method, path, body, got, want)
	}
}

func TestSendAndRead(t *testing.T) {
	t.Parallel()
	s, ada, mei, noam, noamID := newPeopleSite(t)
	id := s.newChannel(ada, "Tea & cake")
	s.putIn(id, s.mei)
	sent := mei.zulip(200, "POST", "/messages", form("type", "stream", "to", quotedOne("tea & CAKE"), "topic", " Lunch [1] ", "content", "\n Hello <b>\nthere\n\nBye \n", "client", "A program"))
	m := number(sent.at("id"))
	equal(t, "address", strings.HasSuffix(sent.at("message_url").(string), "/#narrow/channel/"+id+"-Tea-.26-cake/topic/Lunch.20.5B1.5D/near/"+m), true)
	equal(t, "link", strings.HasPrefix(sent.at("message_link").(string), "[#Tea &amp; cake > Lunch &#91;1&#93; @ 💬]("), true)

	got := ada.zulip(200, "GET", "/messages/"+m, "")
	equal(t, "HTML", got.at("message", "content").(string), "<p>Hello &lt;b&gt;<br>\nthere</p>\n<p>Bye</p>")
	equal(t, "text", got.at("raw_content").(string), " Hello <b>\nthere\n\nBye")
	equal(t, "topic", got.at("message", "subject").(string), "Lunch [1]")
	equal(t, "channel", got.at("message", "display_recipient").(string), "Tea & cake")
	equal(t, "program", got.at("message", "client").(string), "A program")
	equal(t, "flags of someone who wasn't there", fmt.Sprint(got.at("message", "flags")), "[read historical]")
	equal(t, "flags", fmt.Sprint(mei.zulip(200, "GET", "/messages/"+m, "").at("message", "flags")), "[]") // it doesn't say that someone wrote this

	long := mei.say(id, strings.Repeat("ä", 61), strings.Repeat("ö", 10001))
	got = mei.zulip(200, "GET", "/messages/"+long, "")
	equal(t, "long topic", got.at("message", "subject").(string), strings.Repeat("ä", 57)+"...")
	equal(t, "long text", got.at("raw_content").(string), strings.Repeat("ö", 10000-20)+"\n[message truncated]")

	// The topic without a name, for new programs and old ones.
	empty := []string{mei.say(id, "", "1"), mei.say(id, "(no topic)", "2"), mei.say(id, "general chat", "3")}
	equal(t, "without a name", mei.find(`[["channel","Tea & cake"],["topic","general chat"]]`), strings.Join(empty, " "))
	equal(t, "name for old programs", mei.zulip(200, "GET", "/messages/"+empty[0], "").at("message", "subject").(string), "general chat")
	equal(t, "name for new ones", mei.zulip(200, "GET", "/messages/"+empty[0]+"?allow_empty_topic_name=true", "").at("message", "subject").(string), "")

	// The spelling of the newest message counts, and each keeps its own.
	mei.say(id, "lunch [1]", "again")
	topics := mei.zulip(200, "GET", "/users/me/"+id+"/topics", "").at("topics").([]any)
	equal(t, "topics", len(topics), 3)
	equal(t, "newest spelling", topics[0].(map[string]any)["name"].(string), "lunch [1]")
	equal(t, "old spelling", mei.zulip(200, "GET", "/messages/"+m, "").at("message", "subject").(string), "Lunch [1]")

	direct := mei.tell(noamID+","+noamID, "psst")
	got = noam.zulip(200, "GET", "/messages/"+direct, "")
	equal(t, "between two", len(got.at("message", "display_recipient").([]any)), 2)
	equal(t, "kind", got.at("message", "type").(string), "private")
	equal(t, "alone", len(mei.zulip(200, "GET", "/messages/"+mei.tell(s.mei, "note"), "").at("message", "display_recipient").([]any)), 1)
	equal(t, "newest", number(noam.zulip(200, "GET", "/users/me", "").at("max_message_id")), direct)
	equal(t, "nothing received", number(s.signInNew("new@example.com").zulip(200, "GET", "/users/me", "").at("max_message_id")), "-1")

	for _, c := range [][]string{
		{"Message must not be empty", "type", "channel", "to", id, "topic", "x", "content", " \n "},
		{"Message must not contain null bytes", "type", "channel", "to", id, "topic", "x", "content", "a\x00b"},
		{"Missing topic", "type", "channel", "to", id, "content", "x"},
		{"Invalid character in topic, at position 2!", "type", "channel", "to", id, "topic", "a\nb", "content", "x"},
		{"Expected exactly one channel", "type", "channel", "to", "[1,2]", "topic", "x", "content", "x"},
		{"Channel 'No' does not exist", "type", "channel", "to", "No", "topic", "x", "content", "x"},
		{"Channel with ID '999' does not exist", "type", "channel", "to", "999", "topic", "x", "content", "x"},
		{"Message must have recipients", "type", "direct", "to", "[]", "content", "x"},
		{"Invalid user ID 999", "type", "direct", "to", "[999]", "content", "x"},
		{"Invalid email 'nobody@example.com'", "type", "direct", "to", "nobody@example.com", "content", "x"},
		// Mei doesn't see this address, so it looks the same.
		{"Invalid email 'noam@example.com'", "type", "direct", "to", `["noam@example.com"]`, "content", "x"},
		{"Recipient lists may contain emails or user IDs, but not both.", "type", "direct", "to", `[1,"a@example.com"]`, "content", "x"},
	} {
		mei.refused(c[0], "POST", "/messages", form(c[1:]...))
	}
	ada.zulip(200, "DELETE", "/users/"+noamID, "")
	answer := mei.zulip(400, "POST", "/messages", form("type", "direct", "to", "["+noamID+"]", "content", "x")).at("msg").(string)
	equal(t, "turned off", strings.Contains(answer, "user"+noamID+"@") && strings.HasSuffix(answer, "is no longer using Whisperwell."), true)
	for _, more := range [][]string{{"sender", "ada@example.com"}, {"sender", "mei@example.com"}, {"forged", "yes"}} {
		mei.refused("User not authorized for this query", "POST", "/messages", form(append([]string{"type", "channel", "to", id, "topic", "x", "content", "x"}, more...)...))
	}
}

func quotedOne(text string) string {
	data, _ := json.Marshal(text)
	return string(data)
}

func (s *site) signInNew(email string) *client {
	s.addUser(email, "New", auth.Member)
	return s.signIn(email)
}

// Who may send to which channel, and what the others are told.
func TestWhoSendsToAChannel(t *testing.T) {
	t.Parallel()
	s, ada, _, _, _ := newPeopleSite(t)
	const no, post, unauthorized = "Channel '%s' does not exist", "You do not have permission to post in this channel.", "Not authorized to send to channel '%s'"
	people := map[string]*client{}
	ids := map[string]string{}
	for name, role := range map[string]auth.Role{"admin": auth.Administrator, "member": auth.Member, "inside": auth.Member, "guest": auth.Guest, "guest inside": auth.Guest, "joiner": auth.Member} {
		email := strings.ReplaceAll(name, " ", "") + "@example.com"
		ids[name] = s.addUser(email, name, role)
		people[name] = s.signIn(email)
	}
	private := []string{"invite_only", "true", "can_subscribe_group", onlyPerson(ids["joiner"])}
	for _, c := range []struct {
		name string
		make []string
		want map[string]string
	}{
		{"Public", nil, map[string]string{"guest": no}},
		{"Shared", append(private, "history_public_to_subscribers", "true"), map[string]string{"guest": no, "member": no, "admin": unauthorized}},
		{"Protected", append(private, "history_public_to_subscribers", "false"), map[string]string{"guest": no, "member": no, "admin": unauthorized, "joiner": unauthorized}},
		{"News", []string{"can_send_message_group", onlyPerson(ids["inside"])}, map[string]string{"guest": no, "member": post, "admin": post, "guest inside": post, "joiner": post}},
		{"Old", private, map[string]string{"guest": no, "member": no, "admin": unauthorized, "inside": unauthorized, "guest inside": unauthorized, "joiner": unauthorized}},
	} {
		id := s.newChannel(ada, c.name, c.make...)
		s.putIn(id, ids["inside"], ids["guest inside"])
		if c.name == "Old" {
			ada.zulip(200, "DELETE", "/streams/"+id, "")
		}
		for who, client := range people {
			sending := form("type", "channel", "to", c.name, "topic", "x", "content", "x")
			want, refused := c.want[who]
			if !refused {
				client.zulip(200, "POST", "/messages", sending)
				continue
			}
			client.refused(strings.ReplaceAll(want, "%s", c.name), "POST", "/messages", sending)
			if want == no { // exactly as if it weren't there
				answer := client.zulip(400, "POST", "/messages", form("type", "channel", "to", id, "topic", "x", "content", "x"))
				equal(t, who+" by number", answer.at("msg").(string), "Channel with ID '"+id+"' does not exist")
				equal(t, who+" code", answer.at("code").(string), "STREAM_DOES_NOT_EXIST")
			}
		}
	}

	member, inside := people["member"], people["inside"]
	id := s.newChannel(ada, "Fixed", "can_create_topic_group", onlyPerson(ids["inside"]))
	const topics = "You do not have permission to create new topics in this channel."
	member.refused(topics, "POST", "/messages", form("type", "channel", "to", id, "topic", "Plan", "content", "x"))
	inside.say(id, "Plan", "x")
	member.say(id, "PLAN", "x")
	for _, c := range []struct{ policy, topic, want string }{
		{"disable_empty_topic", "", "Sending messages to the general chat is not allowed in this channel."}, {"empty_topic_only", "x", "Only the general chat topic is allowed in this channel."},
	} {
		id := s.newChannel(ada, c.policy, "topics_policy", c.policy)
		member.refused(c.want, "POST", "/messages", form("type", "channel", "to", id, "topic", c.topic, "content", "x"))
	}

	// A bot may do what its owner may, and learns no name by that.
	secret := s.newChannel(ada, "Secret", "invite_only", "true")
	bot := s.addUser("bot@example.com", "Bot", auth.Member)
	s.exec("UPDATE users SET bot_type = 1, bot_owner_id = $2 WHERE user_id = $1", bot, ids["inside"])
	why := func() string { return s.one("SELECT why_not_send($1, $2, 'x')", bot, secret) }
	equal(t, "bot of someone outside", why(), "unknown")
	s.putIn(secret, ids["inside"])
	equal(t, "bot of someone inside", why(), "")
	robot := &client{site: s, http: people["inside"].http, header: http.Header{}}
	robot.header.Set("Content-Type", "application/x-www-form-urlencoded")
	robot.header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("bot@example.com:whisperwell_"+strings.Repeat("B", 52))))
	s.exec("INSERT INTO api_tokens (user_id, name, token_hash) VALUES ($1, 'bot', sha256($2::text::bytea))", bot, "whisperwell_"+strings.Repeat("B", 52))
	sending := form("type", "channel", "to", secret, "topic", "x", "content", "x")
	if got := robot.want(200, "POST", "/api/v1/messages", sending).at("message_link").(string); strings.Contains(got, "Secret") {
		t.Errorf("a bot learned the name of its owner's channel: %s", got)
	}
	s.exec("UPDATE channels SET archived = true WHERE channel_id = $1", secret)
	equal(t, "a refused bot", robot.want(400, "POST", "/api/v1/messages", sending).at("msg").(string), "Not authorized to send to channel '"+secret+"'")
	s.exec("UPDATE channels SET archived = false WHERE channel_id = $1", secret)
	s.exec("UPDATE users SET active = false WHERE user_id = $1", ids["inside"])
	equal(t, "bot of someone who left", why(), "unknown")
}

func TestWhoStartsConversations(t *testing.T) {
	t.Parallel()
	s, ada, mei, noam, noamID := newPeopleSite(t)
	guestID := s.addUser("guest@example.com", "Guest", auth.Guest)
	guest := s.signIn("guest@example.com")
	bot := s.addUser("bot@example.com", "Bot", auth.Member)
	s.exec("UPDATE users SET bot_type = 1, bot_owner_id = $2 WHERE user_id = $1", bot, s.ada)
	set := func(column, group string) {
		s.exec("UPDATE permissions SET "+column+" = system_group($1)", group)
	}
	refused := func(c *client, want string, to ...string) {
		t.Helper()
		c.refused(want, "POST", "/messages", form("type", "direct", "to", "["+strings.Join(to, ",")+"]", "content", "x"))
	}
	guest.tell(s.mei, "may from the start")
	set("direct_message_initiator_group", "role:administrators")
	refused(mei, "You do not have permission to initiate direct message conversations.", noamID)
	ada.tell(noamID, "starts it")
	noam.tell(s.ada, "answers")
	mei.tell(guestID, "it has begun")
	set("direct_message_permission_group", "role:administrators")
	refused(mei, "This conversation does not include any users who can authorize it.", guestID)
	set("direct_message_permission_group", "role:nobody")
	refused(ada, "Direct messages are disabled in this organization.", noamID)
	mei.tell(s.mei, "to herself")
	mei.tell(bot, "to a bot")
	refused(mei, "Direct messages are disabled in this organization.", bot, noamID)
}

// Every way to read, for people who may not: a member and a guest who aren't there,
// and an administrator, who knows of the channel.
func TestReadersOutside(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, noamID := newPeopleSite(t)
	adminID := s.addUser("ines@example.com", "Ines Prado", auth.Administrator)
	guestID := s.addUser("guest@example.com", "Guest", auth.Guest)
	secret := s.newChannel(ada, "Secret", "invite_only", "true", "history_public_to_subscribers", "true")
	lobby := s.newChannel(ada, "Lobby")
	s.putIn(secret, s.mei)
	s.putIn(lobby, s.mei, noamID, adminID, guestID)
	open := mei.say(lobby, "Plan", "open")
	hidden := mei.say(secret, "Plan", "hidden")
	direct := mei.tell(s.ada, "direct")
	last := mei.say(lobby, "Plan", "open")
	for name, c := range map[string]*client{"member": s.signIn("noam@example.com"), "administrator": s.signIn("ines@example.com"), "guest": s.signIn("guest@example.com")} {
		all := open + " " + last
		for _, narrow := range []string{"", `[["topic","plan"]]`, `[["sender","` + "user" + s.mei + "@whisperwell.invalid" + `"]]`, `[{"operator":"sender","operand":` + s.mei + `}]`,
			`[{"operator":"channel","operand":"Lobby"}]`, `[{"operator":"dm","operand":[` + s.ada + `],"negated":true}]`, `[{"operator":"is","operand":"dm","negated":true}]`,
			`[{"operator":"channels","operand":"public"}]`, `[{"operator":"topic","operand":"other","negated":true}]`, `[{"operator":"id","operand":"` + hidden + `","negated":true}]`} {
			equal(t, name+" "+narrow, c.find(narrow), all)
			equal(t, name+" "+narrow+" in the middle", c.find(narrow, "anchor", hidden, "num_before", "10", "num_after", "10"), all)
			equal(t, name+" "+narrow+" by number", c.find2(narrow, open, hidden, direct, last), all)
		}
		for _, narrow := range []string{`[["id","` + hidden + `"]]`, `[["id","` + direct + `"]]`, `[{"operator":"dm","operand":[` + s.mei + `,` + s.ada + `]}]`, `[["channels","web-public"]]`} {
			equal(t, name+" "+narrow, c.find(narrow), "")
		}
		for _, m := range []string{hidden, direct, "99999"} {
			c.refused("Invalid message(s)", "GET", "/messages/"+m, "")
			answer := c.zulip(400, "GET", "/messages?"+form("anchor", "newest", "num_before", "1", "narrow", `[["with","`+m+`"]]`), "")
			equal(t, name+" with", answer.at("msg").(string), "Invalid narrow operator: Invalid 'with' operator")
			equal(t, name+" with a place", c.find(`[["with","`+m+`"],["channel","Lobby"],["topic","Plan"]]`), all)
		}
		c.refused("Invalid channel ID", "GET", "/users/me/"+secret+"/topics", "")
		if name == "administrator" {
			got := c.zulip(200, "GET", "/messages?"+form("anchor", "newest", "num_before", "9", "narrow", `[["channel","Secret"]]`), "")
			equal(t, "administrator asks for it", len(got.at("messages").([]any)), 0)
			equal(t, "first message", c.zulip(200, "GET", "/streams/"+secret, "").at("stream", "first_message_id") == nil, true)
		} else {
			for _, negated := range []string{"false", "true"} {
				for _, channel := range []string{`"Secret"`, secret, `"Missing"`, "999"} {
					answer := c.zulip(400, "GET", "/messages?"+form("anchor", "newest", "num_before", "9", "narrow", `[{"operator":"channel","operand":`+channel+`,"negated":`+negated+`}]`), "")
					equal(t, name+" asks for "+channel, answer.at("msg").(string), "Invalid narrow operator: unknown channel "+strings.Trim(channel, `"`))
				}
			}
		}
	}
	equal(t, "first message for someone in it", number(mei.zulip(200, "GET", "/streams/"+secret, "").at("stream", "first_message_id")), hidden)
	equal(t, "a link to a message", mei.find(`[["channel","Lobby"],["topic","x"],["with","`+hidden+`"]]`), hidden)
	equal(t, "a link to a direct one", mei.find(`[["with","`+direct+`"]]`), direct)
	for want, narrow := range map[string]string{
		"unknown operator colour":                                     `[["colour","red"]]`,
		"unknown 'is' operand red":                                    `[["is","red"]]`,
		"Whisperwell doesn't support search yet":                      `[["search","x"]]`,
		"Whisperwell doesn't support is:mentioned yet":                `[["is","mentioned"]]`,
		"No message can be both a channel message and direct message": `[["channel","Lobby"],["is","dm"]]`,
		"unknown user nobody@example.com":                             `[["sender","nobody@example.com"]]`,
		"unknown user ada@example.com":                                `[["sender","ada@example.com"]]`,
	} {
		mei.refused("Invalid narrow operator: "+want, "GET", "/messages?"+form("anchor", "newest", "num_before", "1", "narrow", narrow), "")
	}
	got := mei.zulip(200, "GET", "/messages?"+form("message_ids", "["+hidden+"]", "narrow", `[["channel","Lobby"],["channel","Secret"]]`), "")
	equal(t, "by number in two channels", fmt.Sprint(got.at("messages"), got.at("anchor"), got.at("found_oldest"), got.at("found_newest")), "[] <nil> false false")
	// Another channel isn't there to be found by leaving one out.
	equal(t, "without one channel", s.signInNew("late@example.com").find(`[{"operator":"channel","operand":"Lobby","negated":true}]`), "")
}

// find2 asks for messages by number.
func (c *client) find2(narrow string, ids ...string) string {
	c.site.t.Helper()
	values := []string{"message_ids", "[" + strings.Join(ids, ",") + "]"}
	if narrow != "" {
		values = append(values, "narrow", narrow)
	}
	return strings.Join(c.zulip(200, "GET", "/messages?"+form(values...), "").numbers("messages", "id"), " ")
}

// Random questions against a plain list of all messages, with people who come and go
// and messages that were moved.
func TestListsAgainstPlainOnes(t *testing.T) {
	t.Parallel()
	s, ada, _, _, noamID := newPeopleSite(t)
	seed := uint64(time.Now().UnixNano())
	t.Logf("seed %d", seed)
	random := rand.New(rand.NewPCG(seed, 1))
	guestID := s.addUser("guest@example.com", "Guest", auth.Guest)
	people := []string{s.mei, noamID, guestID}
	channels := []string{
		s.newChannel(ada, "Public"), s.newChannel(ada, "Shared", "invite_only", "true", "history_public_to_subscribers", "true"),
		s.newChannel(ada, "Protected", "invite_only", "true", "history_public_to_subscribers", "false"),
	}
	topics := []string{"Plan", "plan", "Lunch", ""}
	conversations := [][]string{{s.mei}, {s.mei, noamID}, {s.mei, noamID, guestID}, {noamID, guestID}}
	for range 250 {
		channel, person := channels[random.IntN(3)], people[random.IntN(3)]
		switch random.IntN(12) {
		case 0, 1:
			s.putIn(channel, person)
		case 2:
			s.exec("UPDATE subscriptions SET active = false WHERE channel_id = $1 AND user_id = $2", channel, person)
		case 3:
			s.exec("UPDATE messages SET channel_id = $1 WHERE message_id = (SELECT message_id FROM messages WHERE channel_id IS NOT NULL ORDER BY random() LIMIT 1)", channel)
		case 4, 5:
			to := conversations[random.IntN(4)]
			s.exec("INSERT INTO messages (conversation_id, sender_id, content) VALUES (conversation_of($1::text::bigint[]), $2, 'x')", "{"+strings.Join(to, ",")+"}", to[random.IntN(len(to))])
		default:
			s.exec("INSERT INTO messages (channel_id, sender_id, topic, content) VALUES ($1, $2, $3, 'x')", channel, person, topics[random.IntN(4)])
		}
	}
	type row struct {
		id                         int
		channel, topic, sender, to string
	}
	for i, email := range []string{"mei@example.com", "noam@example.com", "guest@example.com"} {
		c, me := s.signIn(email), people[i]
		load := func(source string) (all []row) {
			rows, err := s.db.Query(t.Context(), `SELECT m.message_id, coalesce(m.channel_id::text, ''), coalesce(m.topic, ''), m.sender_id::text, coalesce(array_to_string(v.people, ','), '')
				FROM messages m LEFT JOIN conversations v USING (conversation_id)
				WHERE EXISTS (SELECT FROM `+source+`($1) r WHERE r.conversation_id = m.conversation_id OR r.channel_id = m.channel_id AND m.arrival > r.after AND (r.until IS NULL OR m.arrival <= r.until)) ORDER BY 1`, me)
			if err != nil {
				t.Fatal(err)
			}
			for rows.Next() {
				var r row
				if err := rows.Scan(&r.id, &r.channel, &r.topic, &r.sender, &r.to); err != nil {
					t.Fatal(err)
				}
				all = append(all, r)
			}
			return all
		}
		readable, received := load("readable"), load("received")
		for _, r := range received {
			if !slices.Contains(readable, r) {
				t.Fatalf("%s received %d but may not read it", email, r.id)
			}
		}
		equal(t, "newest", number(c.zulip(200, "GET", "/users/me", "").at("max_message_id")), s.one("SELECT coalesce(newest_received($1), -1)::text", me))
		for _, channel := range channels {
			want := map[string]int{}
			for _, r := range readable {
				if r.channel == channel {
					want[strings.ToLower(r.topic)] = r.id
				}
			}
			if s.one("SELECT EXISTS (SELECT FROM channels_for($1) WHERE channel_id = $2 AND can_open)::text", me, channel) == "false" {
				equal(t, "nothing to read", len(want), 0)
				continue
			}
			list := c.zulip(200, "GET", "/users/me/"+channel+"/topics?allow_empty_topic_name=true", "").at("topics").([]any)
			equal(t, "topics", len(list), len(want))
			for _, one := range list {
				one := one.(map[string]any)
				equal(t, "newest of a topic", number(one["max_id"]), strconv.Itoa(want[strings.ToLower(one["name"].(string))]))
			}
		}
		for range 120 {
			all, narrow, keep := received, []string{}, []func(row) bool{}
			filter := func(operator, operand string, is func(row) bool) {
				negated := random.IntN(3) == 0
				if negated {
					narrow = append(narrow, fmt.Sprintf(`{"operator":%q,"operand":%s,"negated":true}`, operator, operand))
					keep = append(keep, func(r row) bool { return !is(r) })
					return
				}
				narrow = append(narrow, fmt.Sprintf(`{"operator":%q,"operand":%s}`, operator, operand))
				keep = append(keep, is)
				if operator == "channel" || operator == "channels" && me != guestID {
					all = readable
				}
			}
			switch random.IntN(5) {
			case 0:
				channel := channels[random.IntN(3)]
				if s.one("SELECT EXISTS (SELECT FROM channels_for($1) WHERE channel_id = $2)::text", me, channel) == "true" {
					filter("channel", channel, func(r row) bool { return r.channel == channel })
				}
			case 1:
				filter("channels", `"public"`, func(r row) bool { return r.channel == channels[0] })
			case 2:
				to := conversations[random.IntN(4)]
				people := append(slices.Clone(to), me)
				slices.SortFunc(people, func(a, b string) int { x, _ := strconv.Atoi(a); y, _ := strconv.Atoi(b); return x - y })
				key := strings.Join(slices.Compact(people), ",")
				filter("dm", "["+strings.Join(to, ",")+"]", func(r row) bool { return r.to == key })
			}
			direct := len(narrow) > 0 && strings.Contains(narrow[0], `"dm"`) && !strings.Contains(narrow[0], "negated")
			if topic := topics[random.IntN(4)]; random.IntN(3) == 0 && !direct {
				filter("topic", quotedOne(topic), func(r row) bool { return r.channel != "" && strings.EqualFold(r.topic, topic) })
			}
			if sender := people[random.IntN(3)]; random.IntN(3) == 0 {
				filter("sender", sender, func(r row) bool { return r.sender == sender })
			}
			ids := []int{}
			for _, r := range all {
				if !slices.ContainsFunc(keep, func(ok func(row) bool) bool { return !ok(r) }) {
					ids = append(ids, r.id)
				}
			}
			anchor, before, after := random.IntN(260), random.IntN(8), random.IntN(8)
			text := strconv.Itoa(anchor)
			if random.IntN(6) == 0 {
				anchor, text = newestMessage, "newest"
			}
			got := c.zulip(200, "GET", "/messages?"+form("anchor", text, "num_before", strconv.Itoa(before), "num_after", strconv.Itoa(after), "narrow", "["+strings.Join(narrow, ",")+"]"), "")
			at, is := slices.BinarySearch(ids, anchor)
			end := at
			if is {
				end++
			}
			want := ids[max(0, at-before):min(len(ids), end+after)]
			what := fmt.Sprintf("%s %v around %s: %d and %d", email, narrow, text, before, after)
			equal(t, what, strings.Join(got.numbers("messages", "id"), " "), strings.Trim(fmt.Sprint(want), "[]"))
			equal(t, what+", the anchor", got.at("found_anchor").(bool), is)
			equal(t, what+", the oldest", got.at("found_oldest").(bool), anchor == 0 || at < before)
			equal(t, what+", the newest", got.at("found_newest").(bool), text == "newest" || len(ids)-end < after)
		}
	}
}

const newestMessage = 10000000000000000

// Someone who has read up to a number has missed nothing before it.
func TestMessagesAreSavedInOrder(t *testing.T) {
	t.Parallel()
	s, ada, _, _, _ := newPeopleSite(t)
	other := s.newChannel(ada, "Other")
	between := s.one("SELECT conversation_of(ARRAY[$1, $2]::bigint[])::text", s.ada, s.mei)
	for send, place := range map[string]string{
		"INSERT INTO messages (channel_id, sender_id, topic, content) VALUES ($1, $2, 'x', 'x') RETURNING message_id": s.newChannel(ada, "One"),
		"INSERT INTO messages (conversation_id, sender_id, content) VALUES ($1, $2, 'x') RETURNING message_id":        between,
	} {
		first, err := s.db.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var one int64
		if err := first.QueryRow(t.Context(), send, place, s.ada).Scan(&one); err != nil {
			t.Fatal(err)
		}
		s.post(other) // doesn't wait
		second := make(chan int64, 1)
		go func() {
			var n int64
			_ = s.db.QueryRow(t.Context(), send, place, s.ada).Scan(&n)
			second <- n
		}()
		select {
		case n := <-second:
			t.Errorf("%d was saved before %d", n, one)
			second <- n
		case <-time.After(300 * time.Millisecond):
		}
		if err := first.Commit(t.Context()); err != nil {
			t.Fatal(err)
		}
		if n := <-second; n <= one {
			t.Errorf("got %d after %d", n, one)
		}
	}
}

// An account that is being turned off sends and gets nothing more.
func TestSendingWhileSomeoneIsTurnedOff(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, noamID := newPeopleSite(t)
	id := s.newChannel(ada, "Public")
	for _, c := range []struct{ off, body string }{
		{noamID, form("type", "direct", "to", "["+noamID+"]", "content", "x")},
		{s.mei, form("type", "channel", "to", id, "topic", "x", "content", "x")},
	} {
		tx, err := s.db.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(t.Context(), "UPDATE users SET active = false WHERE user_id = $1", c.off); err != nil {
			t.Fatal(err)
		}
		status := make(chan int, 1)
		go func() {
			got, _ := mei.send("POST", "/json/messages", c.body)
			status <- got
		}()
		select {
		case got := <-status:
			t.Errorf("it didn't wait: %d", got)
			status <- got
		case <-time.After(300 * time.Millisecond):
		}
		if err := tx.Commit(t.Context()); err != nil {
			t.Fatal(err)
		}
		equal(t, "status", <-status, 400)
	}
	equal(t, "messages", s.count("SELECT count(*) FROM messages"), 0)
}
