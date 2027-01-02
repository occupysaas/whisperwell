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
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"
	"github.com/occupysaas/whisperwell/internal/outbound"
	"github.com/occupysaas/whisperwell/internal/slack"
)

func TestSlackParts(t *testing.T) {
	t.Parallel()
	s, ada, _, bot, botID := newSlack(t)
	channel := s.newChannel(ada, "Releases", "subscribers", "["+s.ada+", "+botID+"]")
	place := slackID(slack.Channel, channel)
	blocks := `[{"type":"section","text":{"type":"mrkdwn","text":"*Deploy* 12?"}},
		{"type":"actions","block_id":"b","elements":[{"type":"button","action_id":"yes","value":"hush-hush","text":{"type":"plain_text","text":"Approve \u0000"}}]},
		{"type":"section","text":{"type":"mrkdwn","text":"Thanks"}}]`
	shown := func() (content, parts string) {
		id := s.one("SELECT max(message_id) FROM messages")
		m := ada.zulip(200, "GET", "/messages/"+id, "").at("message").(map[string]any)
		data, _ := json.Marshal(m["whisperwell_parts"])
		return m["content"].(string), string(data)
	}
	sent := bot.ok("chat.postMessage", "channel", place, "text", "for notifications", "blocks", blocks)
	ts := sent.at("ts").(string)
	content, parts := shown()
	if !strings.Contains(content, "<strong>Deploy</strong> 12?") || strings.Contains(content, "Approve") {
		t.Error(content)
	}
	want := `[{"html":"\u003cp\u003e\u003cstrong\u003eDeploy\u003c/strong\u003e 12?\u003c/p\u003e"},{"controls":[{"action":"yes","block":"b","kind":"button","text":"Approve \u0000"}]},{"html":"\u003cp\u003eThanks\u003c/p\u003e"}]`
	if parts != want {
		t.Errorf("got  %s\nwant %s", parts, want)
	}
	if warned := fmt.Sprint(sent.body); strings.Contains(warned, "warnings") {
		t.Error(warned)
	}
	equal(t, "value kept", s.count("SELECT count(*) FROM message_parts WHERE parts::text LIKE '%hush-hush%'"), 1)

	// A change replaces them, and one without blocks removes them.
	bot.ok("chat.update", "channel", place, "ts", ts, "blocks", strings.Replace(blocks, "Approve", "Yes", 1))
	if _, parts = shown(); !strings.Contains(parts, "Yes") || strings.Contains(parts, "Approve") {
		t.Error(parts)
	}
	bot.ok("chat.update", "channel", place, "ts", ts, "text", "Approved by Ada")
	if _, parts = shown(); parts != "null" {
		t.Error(parts)
	}
	equal(t, "gone", s.count("SELECT count(*) FROM message_parts WHERE parts::text <> '[]'"), 0)

	// Only buttons: their labels are the text. An answer keeps the link to what it answers.
	bot.ok("chat.postMessage", "channel", place, "blocks", `[{"type":"actions","elements":[{"type":"button","text":{"text":"A <b>"}},{"type":"button","text":{"text":"C"}}]}]`)
	if content, _ = shown(); content != "<p>A &lt;b&gt;, C</p>" {
		t.Error(content)
	}
	direct := slackID(slack.Person, s.ada)
	first := bot.ok("chat.postMessage", "channel", direct, "text", "question")
	bot.ok("chat.postMessage", "channel", first.at("channel").(string), "thread_ts", first.at("ts").(string), "blocks", blocks)
	content, parts = shown()
	if link := "near/"; !strings.Contains(content, link) || !strings.Contains(strings.SplitN(parts, "Deploy", 2)[0], link) {
		t.Errorf("no link: %s\n%s", content, parts)
	}

	// The parts go with their message, and what can't have them says so.
	later := fmt.Sprint(s.count("SELECT extract(epoch FROM now())::bigint + 600"))
	if out := bot.ok("chat.scheduleMessage", "channel", place, "post_at", later, "blocks", blocks); !strings.Contains(fmt.Sprint(out.body), "scheduled messages") {
		t.Error(out.body)
	}
	s.exec("DELETE FROM messages")
	equal(t, "gone with the messages", s.count("SELECT count(*) FROM message_parts"), 0)
	before := s.count("SELECT count(*) FROM messages")
	bot.fails("invalid_blocks", "chat.postMessage", "channel", place, "blocks", `[{"type":"actions","elements":[{"type":"button","text":{"text":"x"},"url":"javascript:alert(1)"}]}]`)
	long := strings.Repeat("x", 2900)
	section := `{"type":"section","text":{"type":"mrkdwn","text":"` + long + `"}},`
	bot.fails("msg_too_long", "chat.postMessage", "channel", place, "blocks", "["+strings.Repeat(section, 4)+`{"type":"actions","elements":[{"type":"button","text":{"text":"x"}}]}]`)
	equal(t, "nothing sent", s.count("SELECT count(*) FROM messages"), before)
}

const decision = `[{"type":"section","text":{"type":"mrkdwn","text":"Deploy?"}},
	{"type":"actions","block_id":"b","elements":[
		{"type":"button","action_id":"yes","value":"v12","text":{"type":"plain_text","text":"Yes"}},
		{"type":"static_select","action_id":"where","placeholder":{"text":"Where"},"options":[{"text":{"text":"Test"},"value":"t"},{"text":{"text":"Live"},"value":"l"}],"initial_option":{"text":{"text":"Test"},"value":"t"}},
		{"type":"multi_users_select","action_id":"who","max_selected_items":2},
		{"type":"datepicker","action_id":"day"}]}]`

func press(action, values, state string) string {
	return fmt.Sprintf(`{"block":"b","action":%q,"values":[%s],"state":[%s]}`, action, values, state)
}

func TestSlackClicks(t *testing.T) {
	t.Parallel()
	s, ada, mei, noam, noamID := newPeopleSite(t)
	var secret string
	got := make(chan map[string]any, 10)
	status, pause := make(chan int, 10), make(chan time.Duration, 10)
	behind := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		h := hmac.New(sha256.New, []byte(secret))
		_, _ = fmt.Fprintf(h, "v0:%s:%s", r.Header.Get("X-Slack-Request-Timestamp"), data)
		if "v0="+hex.EncodeToString(h.Sum(nil)) != r.Header.Get("X-Slack-Signature") {
			t.Error("wrong signature")
		}
		var body map[string]any
		if r.Header.Get("Content-Type") == "application/json" {
			_ = json.Unmarshal(data, &body)
			_, _ = io.WriteString(w, body["challenge"].(string))
			return
		}
		form, _ := url.ParseQuery(string(data))
		_ = json.Unmarshal([]byte(form.Get("payload")), &body)
		got <- body
		select {
		case d := <-pause:
			time.Sleep(d)
		case code := <-status:
			w.WriteHeader(code)
		default:
		}
	}))
	t.Cleanup(behind.Close)
	sites, err := outbound.ReadSites(behind.URL)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := New(Config{App: fstest.MapFS{}, DB: s.db, Live: runLive(t, s.db), WebhookSites: sites, Work: func(func(context.Context)) {}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	s.url = srv.URL

	made := mei.zulip(200, "POST", botsPath, form("short_name", "robo", "full_name", "Robo"))
	botID := number(made.at("user_id"))
	bot := slackClient{s.anonymous(), made.at("api_key").(string)}
	room := s.newChannel(ada, "Room", "invite_only", "true", "subscribers", "["+s.ada+", "+s.mei+", "+botID+"]")
	place := slackID(slack.Channel, room)
	ts := bot.ok("chat.postMessage", "channel", place, "blocks", decision).at("ts").(string)
	id := s.one("SELECT max(message_id) FROM messages")
	at := "/whisperwell/1/messages/" + id + "/actions"

	ada.want(409, "POST", at, press("yes", "", "")) // nothing is set up
	settings := "/whisperwell/1/bots/" + botID + "/slack"
	secret = mei.want(200, "POST", settings, `{"events":[]}`).at("signingSecret").(string)
	mei.want(200, "PUT", settings, fmt.Sprintf(`{"address":%q,"events":[]}`, behind.URL))

	ada.want(204, "POST", at, press("yes", "", `{"block":"b","action":"who","values":["`+noamID+`","`+s.ada+`"]}`))
	body := <-got
	action, _ := json.Marshal(body["actions"].([]any)[0].(map[string]any)["value"])
	equal(t, "value", string(action), `"v12"`)
	equal(t, "who", body["user"].(map[string]any)["id"], slackID(slack.Person, s.ada))
	state, _ := json.Marshal(body["state"])
	people := `"` + slackID(slack.Person, noamID) + `","` + slackID(slack.Person, s.ada) + `"`
	equal(t, "state", string(state), `{"values":{"b":{"day":{"selected_date":null,"type":"datepicker"},"where":{"selected_option":{"text":{"emoji":true,"text":"Test","type":"plain_text"},"value":"t"},"type":"static_select"},"who":{"selected_users":[`+people+`],"type":"multi_users_select"}}}}`)
	message := body["message"].(map[string]any)
	if whole, _ := json.Marshal(body); message["ts"] != ts || len(message["blocks"].([]any)) != 2 || strings.Contains(string(whole), "@") {
		t.Errorf("%s", whole) // no email address either
	}

	// What isn't in the message can't be chosen, and who can't read it can't click.
	for _, wrong := range []string{press("where", `"x"`, ""), press("where", `"t","l"`, ""), press("who", `"999999"`, ""), press("who", `"`+s.ada+`","`+s.ada+`"`, ""), press("day", `"2027-02-30"`, ""),
		press("yes", "", `{"block":"b","action":"where","values":["x"]}`)} {
		ada.want(400, "POST", at, wrong)
	}
	ada.want(404, "POST", at, press("no", "", ""))
	noam.want(404, "POST", at, press("yes", "", ""))
	s.anonymous().want(401, "POST", at, press("yes", "", ""))
	equal(t, "nothing sent", len(got), 0)

	// It's tried once.
	status <- 500
	ada.want(504, "POST", at, press("day", `"2027-02-28"`, ""))
	pause <- 4 * time.Second
	ada.want(504, "POST", at, press("yes", "", ""))
	<-got
	<-got
	equal(t, "once", len(got), 0)

	// The program answers at the address, also when nobody else could change it any more.
	s.exec("UPDATE messages SET sent_at = sent_at - interval '20 minutes'")
	answers := strings.TrimPrefix(body["response_url"].(string), s.url)
	answers = answers[strings.Index(answers, "/slack/"):]
	reply := func(status int, json string) {
		t.Helper()
		s.anonymous().postRawTo(answers, status, "application/json", []byte(json))
	}
	reply(200, `{"replace_original":true,"text":"Deployed by Ada"}`)
	reply(200, `{"replace_original":true,"text":"Deployed by Ada"}`)
	mei.zulip(400, "DELETE", "/messages/"+id, "")
	equal(t, "replaced", s.one("SELECT content FROM messages WHERE message_id = "+id), "Deployed by Ada")
	ada.want(404, "POST", at, press("yes", "", ""))
	reply(200, `{"response_type":"in_channel","text":"Done"}`)
	equal(t, "new", s.one("SELECT content FROM messages ORDER BY message_id DESC LIMIT 1"), "Done")
	reply(400, `{"replace_original":true}`)
	reply(200, `{"delete_original":"true"}`)
	equal(t, "deleted", s.count("SELECT count(*) FROM messages WHERE message_id = "+id), 0)
	reply(404, `{"response_type":"in_channel","text":"Again"}`)

	// In an archived channel, and after the bot left.
	again := func() string {
		bot.ok("chat.postMessage", "channel", place, "blocks", decision)
		return "/whisperwell/1/messages/" + s.one("SELECT max(message_id) FROM messages") + "/actions"
	}
	at = again()
	s.exec("UPDATE slack_answers SET made_at = made_at - interval '31 minutes'")
	ada.zulip(200, "DELETE", "/streams/"+room, "")
	ada.want(403, "POST", at, press("yes", "", ""))
}

func TestSlackClicksBySocket(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, _ := newPeopleSite(t)
	var run func(context.Context)
	start := func(work func(func(context.Context))) string {
		handler, err := New(Config{App: fstest.MapFS{}, DB: s.db, Live: runLive(t, s.db), Work: work})
		if err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(handler)
		t.Cleanup(srv.Close)
		return srv.URL
	}
	// The program is connected to one server, and people click at the other.
	other := start(func(r func(context.Context)) { run = r })
	s.url = start(func(func(context.Context)) {})
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { run(ctx); close(done) }()
	defer func() { stop(); <-done }()

	made := mei.zulip(200, "POST", botsPath, form("short_name", "robo", "full_name", "Robo"))
	botID := number(made.at("user_id"))
	bot := slackClient{s.anonymous(), made.at("api_key").(string)}
	room := s.newChannel(ada, "Room")
	s.putIn(room, s.mei, botID)
	key := mei.want(200, "POST", "/whisperwell/1/bots/"+botID+"/slack", `{"events":["message.channels"]}`).at("appToken").(string)
	address := slackClient{s.anonymous(), key}.ok("apps.connections.open").at("url").(string)
	address = "ws" + strings.TrimPrefix(other, "http") + address[strings.Index(address, "/slack/"):]
	bot.ok("chat.postMessage", "channel", slackID(slack.Channel, room), "blocks", decision)
	at := "/whisperwell/1/messages/" + s.one("SELECT max(message_id) FROM messages") + "/actions"
	ada.want(504, "POST", at, press("yes", "", "")) // nobody is connected

	c, _, err := websocket.Dial(t.Context(), address, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.CloseNow() }()
	kinds := make(chan string, 20)
	go func() {
		for {
			_, data, err := c.Read(ctx)
			if err != nil {
				return
			}
			var e map[string]any
			_ = json.Unmarshal(data, &e)
			kinds <- fmt.Sprint(e["type"])
			if e["type"] == "interactive" { // events are left without an answer
				back, _ := json.Marshal(map[string]any{"envelope_id": e["envelope_id"], "payload": map[string]any{"a": "\x00"}})
				_ = c.Write(ctx, websocket.MessageText, back)
			}
		}
	}()
	equal(t, "hello", <-kinds, "hello")
	mei.say(room, "Topic", "an event that isn't confirmed")
	for <-kinds != "events_api" { // it may also be the bot's own message
	}
	begun := time.Now()
	ada.want(204, "POST", at, press("yes", "", ""))
	if took := time.Since(begun); took > 2*time.Second {
		t.Error("a click waited for an event:", took)
	}
	equal(t, "nothing stays", s.count("SELECT count(*) FROM slack_asks"), 0)
}
