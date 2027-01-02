package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"
	"github.com/occupysaas/whisperwell/internal/outbound"
	"github.com/occupysaas/whisperwell/internal/slack"
)

// slackProgram is a program that hears of events.
type slackProgram struct {
	t      *testing.T
	came   chan *http.Request
	bodies chan map[string]any
	secret string
	answer chan int // statuses of the next answers, or 200
}

func (p *slackProgram) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	data, _ := io.ReadAll(r.Body)
	h := hmac.New(sha256.New, []byte(p.secret))
	_, _ = fmt.Fprintf(h, "v0:%s:%s", r.Header.Get("X-Slack-Request-Timestamp"), data)
	if want := "v0=" + hex.EncodeToString(h.Sum(nil)); r.Header.Get("X-Slack-Signature") != want {
		p.t.Errorf("signature %s, want %s", r.Header.Get("X-Slack-Signature"), want)
	}
	var body map[string]any
	_ = json.Unmarshal(data, &body)
	if body["type"] == "url_verification" {
		if r.URL.Path != "/deaf" {
			_, _ = io.WriteString(w, body["challenge"].(string))
		}
		return
	}
	select {
	case status := <-p.answer:
		w.WriteHeader(status)
	default:
	}
	p.came <- r
	p.bodies <- body
}

// next is the next event, in short.
func (p *slackProgram) next() (string, map[string]any, *http.Request) {
	p.t.Helper()
	select {
	case r := <-p.came:
		body := <-p.bodies
		e := body["event"].(map[string]any)
		name := fmt.Sprint(e["type"])
		if e["subtype"] != nil {
			name += " " + fmt.Sprint(e["subtype"])
		}
		return name, body, r
	case <-time.After(15 * time.Second):
		p.t.Fatal("no event came")
		return "", nil, nil
	}
}

func TestSlackEvents(t *testing.T) {
	t.Parallel()
	s, ada, mei, noam, noamID := newPeopleSite(t)
	p := &slackProgram{t: t, came: make(chan *http.Request, 100), bodies: make(chan map[string]any, 100), answer: make(chan int, 10)}
	behind := httptest.NewServer(p)
	t.Cleanup(behind.Close)
	sites, err := outbound.ReadSites(behind.URL)
	if err != nil {
		t.Fatal(err)
	}
	var run func(context.Context)
	handler, err := New(Config{App: fstest.MapFS{}, DB: s.db, Live: runLive(t, s.db), WebhookSites: sites, Work: func(r func(context.Context)) { run = r }})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	s.url = srv.URL

	made := mei.zulip(200, "POST", botsPath, form("short_name", "robo", "full_name", "Robo"))
	botID := number(made.at("user_id"))
	robot := s.withToken("robo-bot@whisperwell.invalid", made.at("api_key").(string))
	open, hidden := s.newChannel(ada, "Open"), s.newChannel(ada, "Hidden", "invite_only", "true", "subscribers", "["+s.ada+"]")
	s.putIn(open, s.ada, s.mei, botID)

	// Nobody hears of what was before.
	mei.say(open, "Topic", "too early")
	for range 100 {
		if s.count("SELECT count(*) FROM events WHERE place IS NULL") == 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Who may set it up, and in which order.
	at := "/whisperwell/1/bots/" + botID + "/slack"
	every := `"message.channels","message.groups","message.im","app_mention","reaction_added","reaction_removed","member_joined_channel","member_left_channel","channel_created","channel_rename","channel_archive","user_change"`
	with := func(path string) string {
		return fmt.Sprintf(`{"address":%q,"events":[%s]}`, behind.URL+path, every)
	}
	noam.want(404, "PUT", at, `{"events":[]}`)
	noam.want(404, "GET", at, "")
	mei.want(404, "GET", at, "")
	mei.want(400, "POST", at, with("/"))
	mei.want(404, "PUT", at, with("/"))
	mei.want(400, "PUT", at, `{"events":["nonsense"]}`)
	p.secret = mei.want(200, "POST", at, `{"events":[]}`).at("signingSecret").(string)
	if got := mei.notices(); len(got) == 0 || !strings.Contains(got[len(got)-1], "created keys for") {
		t.Error("Mei doesn't know of the keys", got)
	}
	mei.want(409, "POST", at, `{"events":[]}`)
	mei.want(400, "PUT", at, with("/deaf"))
	mei.want(400, "PUT", at, `{"address":"http://10.0.0.1/","events":[]}`)
	if got, _ := mei.want(200, "PUT", at, with("/")).body.(map[string]any); got["signingSecret"] != nil || got["address"] != behind.URL+"/" {
		t.Error(got)
	}
	equal(t, "no secret in the audit log", s.count("SELECT count(*) FROM audit_entries a WHERE a::text LIKE '%"+p.secret+"%'"), 0)

	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { run(ctx); close(done) }()
	defer func() { stop(); <-done }()

	expect := func(want string) (map[string]any, *http.Request) {
		t.Helper()
		name, body, r := p.next()
		if name != want {
			t.Fatalf("%s came, want %s: %v", name, want, body["event"])
		}
		return body, r
	}
	event := func(want string) map[string]any {
		t.Helper()
		body, _ := expect(want)
		return body["event"].(map[string]any)
	}
	place := slackID(slack.Channel, open)

	mei.say(open, "Topic", "hello **there**")
	body, _ := expect("message")
	e := body["event"].(map[string]any)
	equal(t, "message", fmt.Sprint(e["text"], e["channel"], e["channel_type"], e["user"]), fmt.Sprint("hello *there*", place, "channel", slackID(slack.Person, s.mei)))
	equal(t, "around it", fmt.Sprint(body["type"], body["api_app_id"], body["team_id"]), "event_callback"+slackID(slack.App, botID)+"T000000001")
	ts := e["ts"]
	id := s.one("SELECT max(message_id)::text FROM messages WHERE content LIKE 'hello%'")

	mei.zulip(200, "PATCH", "/messages/"+id, form("content", "changed"))
	e = event("message message_changed")
	equal(t, "changed", fmt.Sprint(e["message"].(map[string]any)["text"], e["message"].(map[string]any)["ts"]), fmt.Sprint("changed", ts))
	noamReact := form("emoji_name", "tada")
	mei.zulip(200, "POST", "/messages/"+id+"/reactions", noamReact)
	e = event("reaction_added")
	equal(t, "reaction", fmt.Sprint(e["reaction"], e["item"].(map[string]any)["ts"]), fmt.Sprint("tada", ts))
	mei.zulip(200, "DELETE", "/messages/"+id+"/reactions", noamReact)
	event("reaction_removed")
	ada.zulip(200, "DELETE", "/messages/"+id, "")
	e = event("message message_deleted")
	equal(t, "deleted", e["deleted_ts"], ts)

	// A mention is a message too. A private message goes only to those in it.
	mei.say(open, "Topic", "@**Robo** go")
	// Several are sent at once, so either can come first.
	one, _, _ := p.next()
	two, _, _ := p.next()
	if one+two != "messageapp_mention" && one+two != "app_mentionmessage" {
		t.Error(one, two)
	}
	ada.say(hidden, "Topic", "secret")
	mei.tell(noamID, "not for the bot")
	mei.tell(botID, "for the bot")
	e = event("message")
	equal(t, "direct", fmt.Sprint(e["text"], e["channel_type"]), "for the botim")

	// Its own messages come too, and say whose they are.
	robot.say(open, "Topic", "mine")
	equal(t, "own", event("message")["bot_id"], slackID(slack.Bot, botID))

	noam.zulip(200, "POST", "/users/me/subscriptions", form("subscriptions", `[{"name":"Open"}]`))
	equal(t, "joined", event("member_joined_channel")["user"], slackID(slack.Person, noamID))
	noam.zulip(200, "DELETE", "/users/me/subscriptions", form("subscriptions", `["Open"]`))
	event("member_left_channel")
	s.newChannel(ada, "Third")
	equal(t, "created", event("channel_created")["channel"].(map[string]any)["name"], "Third")
	ada.zulip(200, "PATCH", "/streams/"+open, form("new_name", "Opened"))
	equal(t, "renamed", event("channel_rename")["channel"].(map[string]any)["name"], "Opened")
	s.exec("UPDATE users SET display_name = 'Noam N' WHERE user_id = $1", noamID)
	event("user_change")

	// Errors are tried again with the same number, and a message that is out of reach by then isn't sent.
	now := func() { s.exec("UPDATE slack_events SET next_at = clock_timestamp()") }
	waits := func() {
		t.Helper()
		for range 100 {
			if s.count("SELECT count(*) FROM slack_events WHERE taken_at IS NULL AND tries > 0") == 1 {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("it isn't tried again")
	}
	// What comes back by itself after a second would be in the way.
	s.exec("CREATE FUNCTION hold() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN NEW.next_at := now() + interval '1 hour'; RETURN NEW; END $$")
	s.exec("CREATE TRIGGER hold BEFORE UPDATE OF reason ON slack_events FOR EACH ROW EXECUTE FUNCTION hold()")
	p.answer <- 500
	mei.say(open, "Topic", "twice")
	first, r := expect("message")
	equal(t, "no retry yet", r.Header.Get("X-Slack-Retry-Num"), "")
	waits()
	p.answer <- 503
	now()
	again, r := expect("message")
	equal(t, "same", again["event_id"], first["event_id"])
	equal(t, "retry", r.Header.Get("X-Slack-Retry-Num")+r.Header.Get("X-Slack-Retry-Reason"), "1http_error")
	waits()
	s.exec("UPDATE subscriptions SET active = false WHERE user_id = $1", botID)
	now()
	for range 100 {
		if s.count("SELECT count(*) FROM slack_events") == 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	equal(t, "nothing waits", s.count("SELECT count(*) FROM slack_events"), 0)

	// Mei hears once an hour that the program takes nothing.
	s.exec("UPDATE subscriptions SET active = true WHERE user_id = $1", botID)
	event("member_joined_channel") // itself
	s.exec("DELETE FROM bot_warnings")
	for n := range 2 {
		for range 4 {
			p.answer <- 500
		}
		mei.say(open, "Topic", fmt.Sprint("lost ", n))
		for range 4 {
			event("message")
			now()
			time.Sleep(200 * time.Millisecond)
			now()
		}
	}
	for range 100 {
		if s.count("SELECT count(*) FROM slack_events") == 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	lost := 0
	for _, text := range mei.notices() {
		if strings.Contains(text, "lost events") {
			lost++
		}
	}
	equal(t, "warnings", lost, 1)

	// From here it hears only of direct messages, and not of each change below.
	s.exec("UPDATE slack_apps SET events = '{message.im}'")

	// Who is a guest, or may not change an owner, gets no keys.
	s.exec("UPDATE users SET role = 100 WHERE user_id = $1", s.mei) // a bot is at most what its owner is
	s.exec("UPDATE users SET role = 100 WHERE user_id = $1", botID)
	s.exec("UPDATE users SET role = 200 WHERE user_id = $1", noamID)
	noam.want(403, "POST", at+"/keys", "")
	s.exec("UPDATE users SET role = 400 WHERE user_id = $1", botID)
	s.exec("UPDATE users SET role = 600 WHERE user_id = $1", s.mei)
	mei.want(403, "GET", at, "")
	s.exec("UPDATE users SET role = 400 WHERE user_id = $1", s.mei)

	// New keys, and the end.
	p.secret = mei.want(200, "POST", at+"/keys", "").at("signingSecret").(string)
	mei.tell(botID, "signed anew")
	event("message")
	mei.want(204, "DELETE", at, "")
	mei.tell(botID, "nobody hears")
	time.Sleep(1500 * time.Millisecond)
	if len(p.came) > 0 {
		name, body, _ := p.next()
		t.Error(name, body)
	}
}

func TestSlackSocket(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, _ := newPeopleSite(t)
	var run func(context.Context)
	handler, err := New(Config{App: fstest.MapFS{}, DB: s.db, Live: runLive(t, s.db), Work: func(r func(context.Context)) { run = r }})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	s.url = srv.URL
	made := mei.zulip(200, "POST", botsPath, form("short_name", "robo", "full_name", "Robo"))
	botID := number(made.at("user_id"))
	open := s.newChannel(ada, "Open")
	s.putIn(open, s.mei, botID)
	at := "/whisperwell/1/bots/" + botID + "/slack"
	key := mei.want(200, "POST", at, `{"events":["message.channels"]}`).at("appToken").(string)
	app := slackClient{s.anonymous(), key}
	slackClient{s.anonymous(), made.at("api_key").(string)}.fails("not_allowed_token_type", "apps.connections.open")
	app.fails("not_allowed_token_type", "auth.test")

	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { run(ctx); close(done) }()
	defer func() { stop(); <-done }()

	read := func(c *websocket.Conn) (out map[string]any) {
		t.Helper()
		short, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		_, data, err := c.Read(short)
		if err != nil {
			t.Fatal(err)
		}
		_ = json.Unmarshal(data, &out)
		return out
	}
	connect := func() (*websocket.Conn, string) {
		t.Helper()
		address := app.ok("apps.connections.open").at("url").(string)
		c, _, err := websocket.Dial(t.Context(), address, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.CloseNow() })
		equal(t, "hello", read(c)["type"], "hello")
		return c, address
	}
	text := func(e map[string]any) any {
		payload, _ := e["payload"].(map[string]any)
		event, _ := payload["event"].(map[string]any)
		return event["text"]
	}
	confirm := func(c *websocket.Conn, e map[string]any) {
		t.Helper()
		data, _ := json.Marshal(map[string]any{"envelope_id": e["envelope_id"], "payload": map[string]any{}})
		if err := c.Write(t.Context(), websocket.MessageText, data); err != nil {
			t.Fatal(err)
		}
	}
	empty := func() {
		t.Helper()
		for range 100 {
			if s.count("SELECT count(*) FROM slack_events") == 0 {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Error("events still wait")
	}

	first, address := connect()
	if c, _, err := websocket.Dial(t.Context(), address, nil); err == nil {
		_ = c.CloseNow()
		t.Error("the address works twice")
	}
	mei.say(open, "Topic", "one")
	e := read(first)
	equal(t, "event", fmt.Sprint(e["type"], text(e), e["retry_attempt"]), "events_apione0")
	confirm(first, e)
	empty()

	// What isn't confirmed comes again, with the same number.
	mei.say(open, "Topic", "two")
	e = read(first)
	again := read(first)
	equal(t, "again", fmt.Sprint(text(again), again["retry_attempt"], again["retry_reason"], again["envelope_id"]), fmt.Sprint("two1timeout", e["envelope_id"]))
	confirm(first, again)
	empty()

	// What happens while nobody is connected waits.
	_ = first.Close(websocket.StatusNormalClosure, "")
	mei.say(open, "Topic", "three")
	second, _ := connect()
	e = read(second)
	equal(t, "waited", text(e), "three")
	confirm(second, e)
	empty()

	// A new key ends connections, and so does the end of the server.
	key = mei.want(200, "POST", at+"/keys", "").at("appToken").(string)
	equal(t, "key", fmt.Sprint(read(second)["reason"]), "link_disabled")
	app.fails("invalid_auth", "apps.connections.open")
	app.key = key
	third, _ := connect()
	stop()
	equal(t, "stop", fmt.Sprint(read(third)["reason"]), "refresh_requested")
}

// What happened before the events are read is where mistakes would show.
func TestSlackEventsLate(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, _ := newPeopleSite(t)
	p := &slackProgram{t: t, came: make(chan *http.Request, 100), bodies: make(chan map[string]any, 100), answer: make(chan int, 10)}
	behind := httptest.NewServer(p)
	t.Cleanup(behind.Close)
	sites, err := outbound.ReadSites(behind.URL)
	if err != nil {
		t.Fatal(err)
	}
	var run func(context.Context)
	handler, err := New(Config{App: fstest.MapFS{}, DB: s.db, Live: runLive(t, s.db), WebhookSites: sites, Work: func(r func(context.Context)) { run = r }})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	s.url = srv.URL
	made := mei.zulip(200, "POST", botsPath, form("short_name", "robo", "full_name", "Robo"))
	botID := number(made.at("user_id"))
	at := "/whisperwell/1/bots/" + botID + "/slack"
	keys := mei.want(200, "POST", at, `{"events":["message.groups","message.im","member_left_channel"]}`)
	p.secret = keys.at("signingSecret").(string)
	latest := func() string { return s.one("SELECT max(message_id)::text FROM messages") }

	// The bot can't read what was before it came, so it doesn't hear that it's deleted.
	closed := s.newChannel(ada, "Closed", "invite_only", "true", "history_public_to_subscribers", "false", "subscribers", "["+s.ada+","+s.mei+"]")
	ada.say(closed, "Topic", "before")
	old := latest()
	ada.zulip(200, "DELETE", "/users/me/subscriptions", form("subscriptions", `["Closed"]`, "principals", "["+s.mei+"]"))
	s.putIn(closed, botID)
	ada.zulip(200, "DELETE", "/messages/"+old, "")

	// One that moved and is then deleted is deleted once.
	from := s.newChannel(ada, "From", "invite_only", "true", "subscribers", "["+s.ada+","+s.mei+","+botID+"]")
	to := s.newChannel(ada, "To", "invite_only", "true", "subscribers", "["+s.ada+","+botID+"]")
	ada.say(from, "Topic", "moves")
	moved := latest()
	ada.zulip(200, "PATCH", "/messages/"+moved, form("stream_id", to, "topic", "Topic", "propagate_mode", "change_one", "send_notification_to_old_thread", "false", "send_notification_to_new_thread", "false"))
	ada.zulip(200, "DELETE", "/messages/"+moved, "")

	app := slackClient{s.anonymous(), keys.at("appToken").(string)}
	ticket := app.ok("apps.connections.open").at("url").(string)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { run(ctx); close(done) }()
	defer func() { stop(); <-done }()
	waiting := func(n int) {
		t.Helper()
		for range 200 {
			if s.count("SELECT count(*) FROM slack_events") == n && s.count("SELECT count(*) FROM events WHERE place IS NULL OR place > (SELECT place FROM slack_log)") == 0 {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Errorf("%d events wait, want %d: %s", s.count("SELECT count(*) FROM slack_events"), n, s.one("SELECT coalesce(string_agg(kind || ' ' || coalesce(channel_id, 0), ', '), '') FROM slack_events"))
	}
	waiting(1)
	equal(t, "deleted", s.one("SELECT string_agg(kind || ' ' || channel_id, ', ') FROM slack_events WHERE kind = 'message_deleted'"), "message_deleted "+to)

	// A connection can confirm only what it got, and ends with its key. So does an address for one.
	c, _, err := websocket.Dial(t.Context(), ticket, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.CloseNow() }()
	read := func() (out map[string]any) {
		t.Helper()
		short, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		_, data, err := c.Read(short)
		if err != nil {
			t.Fatal(err)
		}
		_ = json.Unmarshal(data, &out)
		return out
	}
	equal(t, "hello", read()["type"], "hello")
	gone := read()
	equal(t, "gone", fmt.Sprint(gone["payload"].(map[string]any)["event"].(map[string]any)["subtype"]), "message_deleted")
	mei.tell(botID, "waits")
	waiting(2)
	next := s.one("SELECT max(event_id)::text FROM slack_events")
	_ = c.Write(t.Context(), websocket.MessageText, []byte(`{"envelope_id":"event-`+next+`"}`))
	time.Sleep(300 * time.Millisecond)
	equal(t, "not confirmed", s.count("SELECT count(*) FROM slack_events WHERE event_id = "+next), 1)
	ticket = app.ok("apps.connections.open").at("url").(string)
	p.secret = mei.want(200, "POST", at+"/keys", "").at("signingSecret").(string)
	if other, _, err := websocket.Dial(t.Context(), ticket, nil); err == nil {
		_ = other.CloseNow()
		t.Error("an address of the old key works")
	}
	for range 5 { // what was sent before that can still come
		if e := read(); e["type"] == "disconnect" {
			equal(t, "why", e["reason"], "link_disabled")
			break
		} else if e["envelope_id"] == "event-"+next {
			t.Error("the old connection got a new event")
		}
	}

	// What the program doesn't want any more isn't sent, though it waits.
	s.exec("DELETE FROM slack_events WHERE event_id <> $1", next)
	ada.say(to, "Topic", "not wanted")
	waiting(2)
	mei.want(200, "PUT", at, `{"address":"`+behind.URL+`/","events":["message.im"]}`)
	waiting(0)
	name, body, _ := p.next()
	equal(t, "wanted", name+fmt.Sprint(body["event"].(map[string]any)["text"]), "messagewaits")
	if len(p.came) > 0 {
		t.Error("more came")
	}

	// After an hour it's lost, and the owner hears of it.
	mei.want(200, "PUT", at, `{"events":["message.im"]}`)
	mei.tell(botID, "too old")
	waiting(1)
	s.exec("UPDATE slack_events SET happened_at = now() - interval '61 minutes'")
	s.exec("DELETE FROM bot_warnings")
	stop()
	<-done
	again, end := context.WithCancel(t.Context())
	ended := make(chan struct{})
	go func() { run(again); close(ended) }()
	defer func() { end(); <-ended }()
	waiting(0)
	for range 100 {
		if all := mei.notices(); strings.Contains(all[len(all)-1], "lost events") {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Error("Mei doesn't hear of lost events")
}
