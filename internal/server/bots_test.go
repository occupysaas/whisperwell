package server

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"strings"
	"testing"

	"github.com/occupysaas/whisperwell/internal/access"
	"github.com/occupysaas/whisperwell/internal/auth"
)

const botsPath = "/bots"

// newBot makes a bot, and returns its id and a client with its key.
func (c *client) newBot(short string, more ...string) (string, *client) {
	c.site.t.Helper()
	made := c.zulip(200, "POST", botsPath, form(append([]string{"short_name", short, "full_name", strings.ToUpper(short)}, more...)...))
	return fmt.Sprint(made.at("user_id")), c.site.withToken(short+"-bot@whisperwell.invalid", made.at("api_key").(string))
}

func TestBots(t *testing.T) {
	t.Parallel()
	s, ada, mei, noam, noamID := newPeopleSite(t)
	s.addUser("guest@example.com", "Guest", auth.Guest)
	guest := s.signIn("guest@example.com")
	s.newChannel(ada, "Open")
	s.newChannel(ada, "Hidden", "invite_only", "true", "subscribers", "["+s.ada+"]")
	s.newChannel(ada, "Everyone")
	s.exec("UPDATE channels SET is_default = true WHERE name = 'Everyone'")
	seen := s.count("SELECT count(*) FROM messages")
	adaQueue := fmt.Sprint(ada.zulip(200, "POST", "/register", form("event_types", `["realm_bot"]`)).at("queue_id"))
	meiQueue := fmt.Sprint(mei.zulip(200, "POST", "/register", form("event_types", `["realm_bot"]`)).at("queue_id"))
	noamQueue := fmt.Sprint(noam.zulip(200, "POST", "/register", form("event_types", `["realm_bot"]`)).at("queue_id"))

	made := mei.zulip(200, "POST", botsPath, form("short_name", " build ", "full_name", " Build ", "default_sending_stream", "open"))
	bot, key := fmt.Sprint(made.at("user_id")), made.at("api_key").(string)
	equal(t, "length of a key", len(key), 32)
	equal(t, "sends to", made.at("default_sending_stream"), "Open")
	equal(t, "address", s.one("SELECT email::text FROM users WHERE user_id = $1", bot), "build-bot@whisperwell.invalid")
	equal(t, "row", s.one("SELECT concat_ws(' ', role, bot_type, bot_owner_id = $2, email_visibility, password_hash = '') FROM users WHERE user_id = $1", bot, s.mei), "400 1 t 1 t")
	equal(t, "channels", s.count("SELECT count(*) FROM subscriptions s WHERE user_id = "+bot), 0)
	equal(t, "only a hash", s.count("SELECT count(*) FROM api_tokens WHERE token_hash = sha256('"+key+"'::bytea) AND NOT program"), 1)
	equal(t, "message", s.one("SELECT content FROM messages ORDER BY message_id DESC LIMIT 1"),
		"You have a new bot: @_**Build|"+bot+"**. If you didn’t create it, someone else may be using your account.")
	equal(t, "messages", s.count("SELECT count(*) FROM messages")-seen, 1)

	// What it can do, with a channel for what it sends without saying where.
	robot := s.withToken("build-bot@whisperwell.invalid", key)
	equal(t, "itself", robot.zulip(200, "GET", "/users/me", "").at("bot_type"), float64(1))
	robot.zulip(200, "POST", "/messages", form("type", "stream", "topic", "x", "content", "no channel named"))
	equal(t, "went to", s.one("SELECT c.name FROM messages m JOIN channels c USING (channel_id) ORDER BY message_id DESC LIMIT 1"), "Open")
	robot.refused("Missing 'to' argument", "POST", "/messages", form("type", "direct", "content", "x"))
	for _, one := range [][2]string{{"GET", botsPath}, {"POST", botsPath}, {"PATCH", botsPath + "/" + bot}, {"DELETE", botsPath + "/" + bot}, {"GET", botsPath + "/" + bot + "/api_key"}, {"POST", botsPath + "/" + bot + "/api_key/regenerate"}} {
		robot.refused("This endpoint does not accept bot requests.", one[0], one[1], form("short_name", "x", "full_name", "X"))
		if one[0] == "GET" && one[1] == botsPath {
			equal(t, "a guest's bots", len(guest.zulip(200, "GET", botsPath, "").at("bots").([]any)), 0)
			continue
		}
		if one[0] == "DELETE" {
			guest.refused("Insufficient permission", "DELETE", one[1], "")
			continue
		}
		guest.refused("Not allowed for guest users", one[0], one[1], form("short_name", "x", "full_name", "X"))
	}

	// The key is shown once.
	listed := mei.zulip(200, "GET", botsPath, "").at("bots").([]any)
	equal(t, "bots", len(listed), 1)
	equal(t, "username", listed[0].(object)["username"], "build-bot@whisperwell.invalid")
	if _, ok := listed[0].(object)["api_key"]; ok {
		t.Error("the list has a key")
	}
	mei.refused("Whisperwell shows the key of a bot only once, when it's made. If you don't have it any more, make a new one.", "GET", botsPath+"/"+bot+"/api_key", "")

	for _, wrong := range []struct{ says, short, name, more string }{
		{"Bad name or username", " ", "X", ""}, {"Bad name or username", "a b", "X", ""}, {"Bad name or username", strings.Repeat("a", 250), "X", ""},
		{"Name must not be empty!", "x", " ", ""}, {"Invalid characters in name!", "x", "*", ""}, {"Email is already in use.", "Build", "X", ""},
		{"Name is already in use.", "x", "Build", ""}, {"Invalid bot type", "x", "X", "bot_type=3"}, {"Invalid bot type", "x", "X", "bot_type=4"}, {"Invalid bot type", "x", "X", "bot_type=0"},
		{"Invalid channel name 'Hidden'", "x", "X", "default_sending_stream=Hidden"}, {"Invalid channel name 'None'", "x", "X", "default_events_register_stream=None"},
	} {
		mei.refused(wrong.says, "POST", botsPath, form("short_name", wrong.short, "full_name", wrong.name)+"&"+wrong.more)
	}

	// Changing it.
	at := botsPath + "/" + bot
	r := mei.zulip(200, "PATCH", at, form("full_name", "Builder", "short_name", "builder", "default_all_public_streams", "true", "default_sending_stream", "", "default_events_register_stream", "Open"))
	equal(t, "changed", fmt.Sprintln(r.at("full_name"), r.at("default_all_public_streams"), r.at("default_sending_stream"), r.at("default_events_register_stream")), "Builder true <nil> Open\n")
	robot.zulip(401, "GET", "/users/me", "") // it signs in with its new address
	robot = s.withToken("builder-bot@whisperwell.invalid", key)
	robot.zulip(200, "GET", "/users/me", "")
	mei.zulip(200, "PATCH", at, form("full_name", "Builder", "short_name", "builder"))
	mei.refused("Name is already in use.", "PATCH", at, form("full_name", "Ada Bello"))
	s.exec("INSERT INTO users (email, display_name, password_hash) VALUES ('used-bot@whisperwell.invalid', 'U', '')")
	mei.refused("Email address already in use", "PATCH", at, form("short_name", "used"))
	mei.refused("Must be an organization administrator", "PATCH", at, form("role", "300"))
	mei.refused("Must be an organization owner", "PATCH", at, form("role", "100"))
	mei.refused("Must be an organization administrator", "PATCH", at, form("bot_owner_id", noamID))
	noam.refused("Insufficient permission", "PATCH", at, form("full_name", "Mine"))
	noam.refused("No such bot", "PATCH", botsPath+"/"+s.mei, form("full_name", "Mine"))
	noam.refused("No such bot", "DELETE", botsPath+"/999999", "")

	// A new key ends the old one, and the owner hears who made it.
	next := ada.zulip(200, "POST", at+"/api_key/regenerate", "").at("api_key").(string)
	robot.zulip(401, "GET", "/users/me", "")
	robot = s.withToken("builder-bot@whisperwell.invalid", next)
	robot.zulip(200, "GET", "/users/me", "")
	notes := mei.notices()
	equal(t, "about the key", notes[len(notes)-1], "@_**Ada Bello|"+s.ada+"** gave @_**Builder|"+bot+"** a new API key. The old one no longer works.")
	equal(t, "audit log", s.count("SELECT count(*) FROM audit_entries WHERE object_id = '"+bot+"' AND changes::text LIKE '%apiKey%'"), 1)

	// It moves to someone else, whom it can't outrank.
	ada.refused("Failed to change owner, no such user", "PATCH", at, form("bot_owner_id", "999999"))
	ada.refused("Failed to change owner, bots can't own other bots", "PATCH", at, form("bot_owner_id", bot))
	ada.refused("A bot can't have a higher role than its owner.", "PATCH", at, form("role", "300"))
	ada.refused("A bot can't have a higher role than its owner.", "PATCH", "/users/"+bot, form("role", "300"))
	ada.zulip(200, "PATCH", at, form("bot_owner_id", s.ada, "role", "200"))
	ada.zulip(200, "PATCH", at, form("bot_owner_id", noamID))
	equal(t, "lowered", s.one("SELECT role::text FROM users WHERE user_id = $1", bot), "400")
	equal(t, "about the owner", noam.notices()[0], "@_**Ada Bello|"+s.ada+"** made you the owner of @_**Builder|"+bot+"**.\n\nThe previous owner of @_**Builder|"+bot+"** was @_**Ada Bello|"+s.ada+
		"**, who may still know its API key. To prevent its use, create a new key. Programs with the current key stop working until they get the new one.")
	mei.refused("Insufficient permission", "DELETE", at, "")
	ada.zulip(200, "PATCH", "/users/"+noamID, form("role", "300"))
	ada.zulip(200, "PATCH", at, form("role", "300"))
	ada.zulip(200, "PATCH", "/users/"+noamID, form("role", "600"))
	equal(t, "lowered with its owner", s.one("SELECT role::text FROM users WHERE user_id = $1", bot), "600")
	noam.refused("Not allowed for guest users", "POST", at+"/api_key/regenerate", "")
	noam.refused("Not allowed for guest users", "PATCH", "/users/"+bot, form("full_name", "Mine"))
	noam.zulip(200, "DELETE", at, "") // that much a guest can still do
	ada.zulip(200, "PATCH", "/users/"+noamID, form("role", "400"))
	robot.zulip(401, "GET", "/users/me", "")
	noam.zulip(200, "DELETE", at, "") // again, which changes nothing
	noam.zulip(200, "POST", "/users/"+bot+"/reactivate", "")
	robot.zulip(401, "GET", "/users/me", "") // the key ended
	ada.zulip(200, "PATCH", at, form("default_sending_stream", "Hidden"))
	s.exec("UPDATE users SET active = false WHERE user_id = $1", bot)
	noam.refused("The bot is turned off. Turn it on before you make a new key.", "POST", at+"/api_key/regenerate", "")
	s.exec("UPDATE users SET active = true WHERE user_id = $1", bot)

	// What programs heard: administrators everything, owners what is theirs.
	heard := func(c *client, queue string, n int) string {
		t.Helper()
		var all []string
		for last := "-1"; len(all) < n; {
			var some []any
			some, last = c.nextEvents(queue, last)
			for _, e := range some {
				b := e.(object)["bot"].(object)
				equal(t, "which", fmt.Sprint(b["user_id"]), bot)
				delete(b, "user_id")
				all = append(all, strings.ReplaceAll(fmt.Sprint(e.(object)["op"], " ", b), "default_", ""))
			}
		}
		return strings.Join(all, "\n")
	}
	added := "add map[all_public_streams:true events_register_stream:Open sending_stream:<nil> services:[]]"
	changes := "update map[sending_stream:<nil>]\nupdate map[events_register_stream:Open]\nupdate map[all_public_streams:true]"
	equal(t, "ada", heard(ada, adaQueue, 5), "add map[all_public_streams:false events_register_stream:<nil> sending_stream:Open services:[]]\n"+changes+"\nupdate map[sending_stream:Hidden]")
	equal(t, "mei", heard(mei, meiQueue, 5), "add map[all_public_streams:false events_register_stream:<nil> sending_stream:Open services:[]]\n"+changes+"\ndelete map[]")
	equal(t, "noam", heard(noam, noamQueue, 2), added+"\nupdate map[sending_stream:<nil>]") // a private channel that Noam doesn't know
	state := func(c *client) int {
		return len(c.zulip(200, "POST", "/register", form("event_types", `["realm_bot"]`)).at("realm_bots").([]any))
	}
	equal(t, "states", fmt.Sprint(state(ada), state(mei), state(noam), state(guest)), "1 0 1 0")
	equal(t, "domain", ada.zulip(200, "POST", "/register", form("event_types", `["realm"]`)).at("realm_bot_domain"), "whisperwell.invalid")
}

// The owner's account is the only way to a bot that could do more than whoever asks.
func TestBotsAboveSomeone(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, _ := newPeopleSite(t)
	s.exec("UPDATE users SET role = 200 WHERE user_id = $1", s.mei)
	bot, _ := ada.newBot("high")
	ada.zulip(200, "PATCH", botsPath+"/"+bot, form("role", "100"))
	mei.refused("Must be an organization owner", "POST", botsPath+"/"+bot+"/api_key/regenerate", "")
	mei.refused("Must be an organization owner", "PATCH", botsPath+"/"+bot, form("bot_owner_id", s.mei))
	ada.zulip(200, "PATCH", botsPath+"/"+bot, form("role", "400"))
	s.exec("UPDATE users SET can_create_users = true WHERE user_id = $1", bot)
	mei.refused("Must be an organization owner", "POST", botsPath+"/"+bot+"/api_key/regenerate", "")
	s.exec("UPDATE users SET can_create_users = false WHERE user_id = $1", bot)
	mei.zulip(200, "POST", botsPath+"/"+bot+"/api_key/regenerate", "")

	// A bot can't take another one over. It can replace its own key, but not in secret.
	helper, boss := ada.newBot("boss")
	ada.zulip(200, "PATCH", botsPath+"/"+helper, form("role", "200"))
	bossQueue := fmt.Sprint(boss.zulip(200, "POST", "/register", form("event_types", `["realm_bot"]`)).at("queue_id"))
	ada.zulip(200, "PATCH", botsPath+"/"+bot, form("default_all_public_streams", "true"))
	heard := fmt.Sprint(boss.zulip(200, "GET", "/events?dont_block=true&queue_id="+bossQueue+"&last_event_id=-1", "").at("events"))
	equal(t, "an administrator's bot hears about bots", strings.Contains(heard, "default_all_public_streams:true"), true)
	mei.zulip(200, "DELETE", botsPath+"/"+bot, "")
	boss.refused("This endpoint does not accept bot requests.", "POST", "/users/"+bot+"/reactivate", "")
	told := len(ada.notices())
	equal(t, "length", len(boss.zulip(200, "POST", "/users/me/api_key/regenerate", "").at("api_key").(string)), 32)
	boss.zulip(401, "GET", "/users/me", "")
	equal(t, "its owner hears", len(ada.notices()), told+1)

	// Turning someone off does the same to their bots.
	_, robot := mei.newBot("low")
	robot.zulip(200, "GET", "/users/me", "")
	ada.zulip(200, "DELETE", "/users/"+s.mei, "")
	robot.zulip(401, "GET", "/users/me", "")
}

func TestWhoMakesBots(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, noamID := newPeopleSite(t)
	try := func(general, webhook int) {
		t.Helper()
		for kind, status := range map[string]int{"1": general, "2": webhook} {
			name := fmt.Sprint("n", s.count("SELECT count(*) FROM users"))
			mei.zulip(status, "POST", botsPath, form("short_name", name, "full_name", name, "bot_type", kind))
		}
	}
	try(200, 200)
	ada.permit(204, access.CreateBots, onlyPerson(noamID))
	try(400, 200)
	ada.permit(204, access.CreateWebhooks, onlyPerson(noamID))
	try(400, 400)
	bot := s.one("SELECT user_id::text FROM users WHERE bot_type = 2 AND bot_owner_id IS NOT NULL LIMIT 1")
	mei.zulip(200, "DELETE", botsPath+"/"+bot, "")
	mei.refused("Insufficient permission", "POST", "/users/"+bot+"/reactivate", "")
	ada.permit(204, access.CreateBots, onlyPerson(s.mei))
	name := s.one("SELECT display_name FROM users WHERE user_id = $1", bot)
	s.exec("UPDATE users SET display_name = $1 WHERE user_id = $2", name, noamID)
	mei.zulip(400, "POST", "/users/"+bot+"/reactivate", "")
	s.exec("UPDATE users SET display_name = 'Noam' WHERE user_id = $1", noamID)

	s.exec("INSERT INTO users (email, display_name, password_hash, bot_type, bot_owner_id) SELECT 'x' || n || '@example.com', 'x' || n, '', 1, $1 FROM generate_series(1, 100 - (SELECT count(*) FROM users WHERE bot_owner_id = $1 AND active)) n", s.mei)
	full := "One person can have at most 100 bots."
	mei.refused(full, "POST", botsPath, form("short_name", "more", "full_name", "more"))
	mei.refused(full, "POST", "/users/"+bot+"/reactivate", "")
}

// A bot for incoming webhooks sends messages, and nothing else works with its key.
func TestWebhookBotOnlySends(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	mei := s.signIn("mei@example.com")
	s.newChannel(mei, "Open")
	_, hook := mei.newBot("hook", "bot_type", "2")
	hook.zulip(200, "POST", "/messages", form("type", "stream", "to", "Open", "topic", "x", "content", "hello"))
	var all []struct {
		ID, Method, Path, Who string
		LeftOut               bool
	}
	readJSON(t, "../zulipapi/operations.json", &all)
	tried := 0
	for _, o := range all {
		if o.LeftOut || o.Who == "anyone" || o.ID == "send-message" {
			continue
		}
		path := o.Path
		for strings.Contains(path, "{") {
			path = path[:strings.Index(path, "{")] + "1" + path[strings.Index(path, "}")+1:]
		}
		equal(t, o.ID, hook.zulip(401, o.Method, path, "").at("msg"), "This API is not available to incoming webhook bots.")
		tried++
	}
	if tried < 90 {
		t.Errorf("only %d operations", tried)
	}
	for _, path := range []string{"/whisperwell/1/session", "/whisperwell/1/tokens", "/whisperwell/1/people"} {
		hook.want(403, "GET", path, "")
	}
	if status, _, _ := hook.open("GET", "/user_uploads/1/ab/x.png", nil); status == 200 {
		t.Error("a webhook read a file")
	}
}

func TestPictureOfABot(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	mei := s.signIn("mei@example.com")
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 20, 20))); err != nil {
		t.Fatal(err)
	}
	picture := filePart{name: "bot.png", kind: "image/png", body: b.Bytes()}
	path := "/json" + botsPath + "?" + form("short_name", "pic", "full_name", "Pic")
	made := mei.postFilesTo(path, 200, picture)
	at := fmt.Sprint(made.at("avatar_url"))
	if strings.Contains(at, "user-") {
		t.Errorf("the picture is drawn: %s", at)
	}
	if status, _, _ := mei.open(http.MethodGet, at, nil); status != 200 {
		t.Errorf("%s: %d", at, status)
	}
	equal(t, "two files", mei.postFilesTo(strings.ReplaceAll(path, "pic", "two"), 400, picture, picture).at("msg"), "You may only upload one file at a time")
	mei.postFilesTo(strings.ReplaceAll(path, "pic", "two"), 400, filePart{name: "x.png", kind: "image/png", body: []byte("x")})
}
