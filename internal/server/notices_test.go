package server

import (
	"fmt"
	"strings"
	"testing"

	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/markup"
)

// notices returns what the server's bot wrote to someone, the oldest first.
func (c *client) notices() (all []string) {
	c.site.t.Helper()
	bot := c.site.one("SELECT user_id::text FROM users WHERE server_bot = 'notices'")
	got := c.zulip(200, "GET", "/messages?"+form("anchor", "newest", "num_before", "100", "num_after", "0", "apply_markdown", "false", "narrow", `[{"operator":"sender","operand":`+bot+`},{"operator":"is","operand":"dm"}]`), "")
	for i := range got.at("messages").([]any) {
		equal(c.site.t, "picture", got.at("messages", i, "avatar_url"), fmt.Sprintf("/user_avatars/1/user-%d.png", int64(got.at("messages", i, "sender_id").(float64))))
		all = append(all, got.at("messages", i, "content").(string))
	}
	return all
}

func TestNoticesAboutChannels(t *testing.T) {
	t.Parallel()
	s, ada, mei, noam, noamID := newPeopleSite(t)
	guestID := s.addUser("guest@example.com", "Guest", auth.Guest)
	bot := s.addUser("bot@example.com", "Robot", auth.Member)
	s.exec("UPDATE users SET bot_type = 1, bot_owner_id = $2 WHERE user_id = $1", bot, s.mei)
	s.exec("UPDATE users SET language = 'de' WHERE user_id = $1", noamID)
	adaID := s.one("SELECT user_id::text FROM users WHERE email = 'ada@example.com'")
	everyone := "[" + strings.Join([]string{adaID, s.mei, noamID, guestID, bot}, ",") + "]"
	odd := s.newChannel(ada, "A*B")
	s.newChannel(ada, "Plan")

	// Nobody hears about a new channel, and with false nobody hears about any.
	r := ada.zulip(200, "POST", mySubscriptions, form("subscriptions", named("Brand new"), "principals", everyone))
	equal(t, "said for a new one", r.at("new_subscription_messages_sent"), true)
	r = ada.zulip(200, "POST", mySubscriptions, form("subscriptions", named("Plan"), "principals", "["+guestID+"]", "send_new_subscription_messages", "false"))
	equal(t, "said when not asked", fmt.Sprint(r.at("new_subscription_messages_sent")), "<nil>")
	equal(t, "messages", s.count("SELECT count(*) FROM messages"), 0)

	// The guest is in Plan already, so they only hear about the other one.
	ada.zulip(200, "POST", mySubscriptions, form("subscriptions", `[{"name":"Plan"},{"name":"A*B"},{"name":"Newer"}]`, "principals", everyone))
	link := "[#A&#42;B](#narrow/channel/" + odd + "-A.2AB)"
	equal(t, "mei", strings.Join(mei.notices(), "\n"), "@_**Ada Bello|"+adaID+"** added you to these channels:\n\n* "+link+"\n* #**Plan**")
	equal(t, "noam", strings.Join(noam.notices(), "\n"), "@_**Ada Bello|"+adaID+"** hat Sie zu diesen Kanälen hinzugefügt:\n\n* "+link+"\n* #**Plan**")
	equal(t, "guest", strings.Join(s.signIn("guest@example.com").notices(), "\n"), "@_**Ada Bello|"+adaID+"** added you to "+link+".")
	equal(t, "whoever did it", len(ada.notices()), 0)
	equal(t, "messages", s.count("SELECT count(*) FROM messages"), 3)
	equal(t, "formatted notices", s.count(fmt.Sprintf("SELECT count(*) FROM messages WHERE rendered_content IS NOT NULL AND rendered_content_version=%d", markup.Version)), 3)
	equal(t, "silent notices", s.count("SELECT count(*) FROM message_flags"), 0)

	// Leaving.
	r = mei.zulip(200, "DELETE", mySubscriptions, form("subscriptions", quoted("Plan")))
	equal(t, "said about oneself", r.at("messages_sent_to_removed_subscribers"), false)
	r = ada.zulip(200, "DELETE", mySubscriptions, form("subscriptions", quoted("Plan"), "principals", "["+bot+"]"))
	equal(t, "said about a bot", r.at("messages_sent_to_removed_subscribers"), false)
	r = ada.zulip(200, "DELETE", mySubscriptions, form("subscriptions", quoted("Plan"), "principals", "["+guestID+"]", "send_messages_to_removed_subscribers", "false"))
	equal(t, "said when not asked", fmt.Sprint(r.at("messages_sent_to_removed_subscribers")), "<nil>")
	equal(t, "messages", s.count("SELECT count(*) FROM messages"), 3)
	r = ada.zulip(200, "DELETE", mySubscriptions, form("subscriptions", quoted("Plan"), "principals", everyone))
	equal(t, "said", r.at("messages_sent_to_removed_subscribers"), true)
	equal(t, "noam", noam.notices()[1], "@_**Ada Bello|"+adaID+"** hat Sie aus #**Plan** entfernt.")
	equal(t, "messages", s.count("SELECT count(*) FROM messages"), 4)

	// A request that fails tells nobody.
	ada.zulip(400, "POST", mySubscriptions, form("subscriptions", `[{"name":"Plan"},{"name":""}]`, "principals", everyone))
	equal(t, "messages", s.count("SELECT count(*) FROM messages"), 4)

	// Nobody hears about it if there are too many.
	s.exec("INSERT INTO users (email, password_hash, display_name) SELECT 'p' || n || '@example.com', '', 'P' FROM generate_series(1, 101) n")
	many := "[" + s.one("SELECT string_agg(user_id::text, ',') FROM users WHERE display_name = 'P'") + "]"
	r = ada.zulip(200, "POST", mySubscriptions, form("subscriptions", named("Plan"), "principals", many))
	equal(t, "said for many", r.at("new_subscription_messages_sent"), false)
	r = ada.zulip(200, "DELETE", mySubscriptions, form("subscriptions", quoted("Plan"), "principals", many))
	equal(t, "said for many", r.at("messages_sent_to_removed_subscribers"), false)
	equal(t, "messages", s.count("SELECT count(*) FROM messages"), 4)
}

func TestNoticesAboutInvitations(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, _ := newPeopleSite(t)
	s.exec("UPDATE users SET language = 'de' WHERE email = 'ada@example.com'")
	adaID := s.one("SELECT user_id::text FROM users WHERE email = 'ada@example.com'")
	join := func(from *client, email string, more ...string) *client {
		t.Helper()
		from.invite(200, email, more...)
		c := s.anonymous()
		c.want(204, "POST", joinPath, fmt.Sprintf(`{"token":%q,"name":"Kim","password":%q}`, ada.copyLink(s.invitation(email)), password))
		return c
	}
	kim := join(ada, "kim@example.com", form("welcome_message_custom_text", " Hello!\n```\nRead #general "))
	kimID := s.one("SELECT user_id::text FROM users WHERE email = 'kim@example.com'")
	equal(t, "ada", strings.Join(ada.notices(), "\n"), "@_**Kim|"+kimID+"** hat Ihre Einladung zu Whisperwell angenommen.")
	equal(t, "kim", strings.Join(kim.notices(), "\n"), "Eine Nachricht von @_**Ada Bello|"+adaID+"**:\n````quote\nHello!\n```\nRead #general\n````")

	// Too deep to make HTML of. The account is there all the same.
	deep := join(ada, "ines@example.com", form("welcome_message_custom_text", strings.Repeat(">", 100)+"x"))
	equal(t, "deep welcome", strings.Contains(strings.Join(deep.notices(), "\n"), ">>>x"), true)

	lee := join(mei, "lee@example.com", "notify_referrer_on_join=false")
	equal(t, "mei didn't want to know", len(mei.notices()), 0)
	equal(t, "no welcome", len(lee.notices()), 0)
}

// The server's bot is there to write, and for nothing else.
func TestServerBot(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, _ := newPeopleSite(t)
	bot := s.one("SELECT user_id::text FROM users WHERE server_bot = 'notices'")
	const address = "notification-bot@whisperwell.invalid"
	for _, c := range []*client{ada, mei} {
		equal(t, "people", len(c.zulip(200, "GET", "/users", "").at("members").([]any)), 3)
		c.refused("No such user", "GET", "/users/"+bot, "")
		c.refused("No such user", "GET", "/users/"+address, "")
	}
	ada.refused("No such user", "PATCH", "/users/"+bot, "role=100")
	ada.refused("No such user", "DELETE", "/users/"+bot, "")
	ada.refused("No such user", "POST", "/users/"+bot+"/reactivate", "")
	ada.want(404, "POST", peoplePath+"/"+bot+"/link", "")
	for _, who := range []string{bot, `"` + address + `"`} {
		ada.refused("No such user", "POST", mySubscriptions, form("subscriptions", named("general"), "principals", "["+who+"]"))
	}
	ada.zulip(400, "POST", userGroups+"/create", form("name", "Crew", "description", "", "members", "["+bot+"]"))
	equal(t, "in groups", s.count("SELECT count(*) FROM group_people WHERE user_id = "+bot), 0)
	equal(t, "for administrators", ada.want(200, "GET", peoplePath, "").at("total"), 3.0)

	// People can answer it, and find what it wrote.
	mei.zulip(200, "POST", "/messages", form("type", "direct", "to", "["+bot+"]", "content", "Thanks"))
	mei.zulip(200, "GET", "/messages?"+form("anchor", "newest", "num_before", "1", "num_after", "0", "narrow", `[["sender","`+address+`"]]`), "")
}

// Without any people, the first account is still the first.
func TestFirstOwnerBesidesTheBot(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.exec("UPDATE users SET active = false WHERE server_bot IS NULL AND email <> 'ada@example.com'")
	r := s.signIn("ada@example.com").zulip(400, "DELETE", "/users/me", "")
	equal(t, "the only one", r.at("entity"), "user")
}
