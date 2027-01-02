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
	"strconv"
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

	// Where a button opens a page, apps without buttons have a link. The page itself has the button.
	bot.ok("chat.postMessage", "channel", place, "blocks", `[{"type":"section","text":{"text":"Read it"},"accessory":{"type":"button","url":"https://example.com/a?b=1&c=2","text":{"text":"Open"}}}]`)
	if content, parts = shown(); !strings.Contains(content, `href="https://example.com/a?b=1&amp;c=2"`) || !strings.Contains(content, ">Open</a>") || strings.Contains(parts, "</a>") {
		t.Errorf("%s\n%s", content, parts)
	}
	// A preview that the text leaves out isn't in the parts either.
	bot.ok("chat.postMessage", "channel", place, "text", "x", "blocks", blocks, "attachments", `[{"from_url":"https://example.com","text":"a preview"}]`)
	if content, parts = shown(); strings.Contains(content+parts, "a preview") {
		t.Errorf("%s\n%s", content, parts)
	}

	// Only bots may change such a message later. A person with buttons gets no more time.
	person := slackClient{s.anonymous(), ada.zulip(200, "POST", "/fetch_api_key", "username=ada@example.com&password="+url.QueryEscape(password)).at("api_key").(string)}
	for _, c := range []slackClient{bot, person} {
		ts := c.ok("chat.postMessage", "channel", place, "blocks", blocks).at("ts").(string)
		id := s.one("SELECT max(message_id) FROM messages")
		s.exec("UPDATE messages SET sent_at = sent_at - interval '7200 seconds' WHERE message_id = " + id)
		seconds, _ := strconv.ParseInt(ts[:10], 10, 64)
		ts = fmt.Sprint(seconds-7200) + ts[10:]
		if c.key == bot.key {
			c.ok("chat.update", "channel", place, "ts", ts, "text", "Approved")
			c.ok("chat.update", "channel", place, "ts", ts, "text", "Approved again")
			continue
		}
		c.fails("edit_window_closed", "chat.update", "channel", place, "ts", ts, "text", "x")
		ada.refused("The time limit for editing this message has passed", "PATCH", "/messages/"+id, form("content", "x"))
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
	return fmt.Sprintf(`{"block":"b","action":%q,"values":[%s],"state":[%s],"window":"w1"}`, action, values, state)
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

const anOrder = `{"type":"modal","callback_id":"order","private_metadata":"secret-note","notify_on_close":true,"title":{"type":"plain_text","text":"Order"},"submit":{"type":"plain_text","text":"Send"},"blocks":[
	{"type":"section","text":{"type":"mrkdwn","text":"What do you *need*?"}},
	{"type":"input","block_id":"what","label":{"type":"plain_text","text":"Thing"},"element":{"type":"plain_text_input","action_id":"t","max_length":5}},
	{"type":"input","block_id":"n","optional":true,"label":{"type":"plain_text","text":"How many"},"element":{"type":"number_input","action_id":"t","min_value":"1","max_value":"9"}},
	{"type":"section","block_id":"b","text":{"type":"mrkdwn","text":"From"},"accessory":{"type":"external_select","action_id":"shop"}}]}`

func TestSlackForms(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, _ := newPeopleSite(t)
	got := make(chan map[string]any, 10)
	answers := make(chan string, 10)
	behind := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		var body map[string]any
		if json.Unmarshal(data, &body) == nil {
			_, _ = io.WriteString(w, body["challenge"].(string))
			return
		}
		form, _ := url.ParseQuery(string(data))
		_ = json.Unmarshal([]byte(form.Get("payload")), &body)
		got <- body
		select {
		case text := <-answers:
			_, _ = io.WriteString(w, text)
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
	room := s.newChannel(ada, "Room")
	s.putIn(room, s.ada, s.mei, botID)
	place := slackID(slack.Channel, room)
	settings := "/whisperwell/1/bots/" + botID + "/slack"
	mei.want(200, "POST", settings, `{"events":[]}`)
	mei.want(200, "PUT", settings, fmt.Sprintf(`{"address":%q,"events":[]}`, behind.URL))
	bot.ok("chat.postMessage", "channel", place, "blocks", decision)
	at := "/whisperwell/1/messages/" + s.one("SELECT max(message_id) FROM messages") + "/actions"
	trigger := func(at string) string {
		t.Helper()
		ada.want(204, "POST", at, press("yes", "", ""))
		return (<-got)["trigger_id"].(string)
	}

	// Only the person who clicked hears of forms and notes.
	queue := func(c *client) func() []any {
		reg := c.zulip(200, "POST", "/register", form("event_types", `["whisperwell_slack"]`))
		last := number(reg.at("last_event_id"))
		return func() []any {
			all := c.zulip(200, "GET", "/events?dont_block=true&queue_id="+reg.at("queue_id").(string)+"&last_event_id="+last, "").at("events").([]any)
			if len(all) > 0 {
				last = number(all[len(all)-1].(map[string]any)["id"])
			}
			return all
		}
	}
	mine, others := queue(ada), queue(mei)
	hear := func() map[string]any {
		t.Helper()
		for range 100 {
			if all := mine(); len(all) > 0 {
				return all[len(all)-1].(map[string]any)
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("no event came")
		return nil
	}

	// A form opens once for each click, and only its program can use it.
	key := trigger(at)
	bot.fails("invalid_arguments", "views.open", "trigger_id", key, "view", `{"type":"home","blocks":[]}`)
	bot.fails("invalid_arguments", "views.open", "trigger_id", key, "view", `{"type":"modal","title":{"text":"x"},"blocks":[{"type":"input","label":{"text":"x"},"element":{"type":"plain_text_input"}}]}`)
	other := slackClient{s.anonymous(), mei.zulip(200, "POST", botsPath, form("short_name", "other", "full_name", "Other")).at("api_key").(string)}
	other.fails("expired_trigger_id", "views.open", "trigger_id", key, "view", anOrder)
	opened := bot.ok("views.open", "trigger_id", key, "view", anOrder).at("view").(map[string]any)
	heard := hear()
	if data, _ := json.Marshal(heard); heard["window"] != "w1" || heard["view"].(map[string]any)["title"] != "Order" || strings.Contains(string(data), "secret-note") {
		t.Errorf("%s", data)
	}
	bot.fails("expired_trigger_id", "views.open", "trigger_id", key, "view", anOrder)
	if late := trigger(at); late != "" {
		s.exec("UPDATE slack_triggers SET made_at = made_at - interval '11 seconds'")
		bot.fails("expired_trigger_id", "views.open", "trigger_id", late, "view", anOrder)
	}
	id := s.one("SELECT max(view_id) FROM slack_views")
	sheet := "/whisperwell/1/views/" + id
	equal(t, "window", s.one("SELECT page FROM slack_views WHERE view_id = "+id), "w1")
	other.fails("not_found", "views.update", "view_id", opened["id"].(string), "view", anOrder)
	bot.fails("hash_conflict", "views.update", "view_id", opened["id"].(string), "hash", "old", "view", anOrder)
	bot.ok("views.update", "view_id", opened["id"].(string), "hash", opened["hash"].(string), "view", anOrder)

	// A program that was removed from the channel no longer hears what people look for there.
	bot.ok("chat.postMessage", "channel", place, "blocks", `[{"type":"section","block_id":"b","text":{"text":"x"},"accessory":{"type":"external_select","action_id":"shop"}}]`)
	look := fmt.Sprintf(`{"messageId":%s,"block":"b","action":"shop","text":"secret plan"}`, s.one("SELECT max(message_id) FROM messages"))
	answers <- `{"options":[]}`
	ada.want(200, "POST", "/whisperwell/1/slack-options", look)
	equal(t, "where", (<-got)["container"].(map[string]any)["channel_id"], place)
	s.exec("UPDATE channels SET private = true WHERE channel_id = " + room)
	s.exec("UPDATE subscriptions SET active = false WHERE channel_id = " + room + " AND user_id = " + botID)
	ada.want(409, "POST", "/whisperwell/1/slack-options", look)
	equal(t, "nothing heard", len(got), 0)
	s.exec("UPDATE subscriptions SET active = true WHERE channel_id = " + room + " AND user_id = " + botID)

	// Options come from the program, and others can't be chosen.
	shop := func(value string) string {
		return fmt.Sprintf(`{"block":"b","action":"shop","values":[%q],"state":[],"window":"w1"}`, value)
	}
	search := fmt.Sprintf(`{"viewId":%s,"block":"b","action":"shop","text":"mar"}`, id)
	ada.want(400, "POST", sheet+"/actions", shop("m"))
	answers <- `{"options":[{"text":{"type":"plain_text","text":"Market"},"value":"m"}]}`
	if out, _ := json.Marshal(ada.want(200, "POST", "/whisperwell/1/slack-options", search).at("options")); string(out) != `[{"text":"Market","value":"m"}]` {
		t.Errorf("%s", out)
	}
	equal(t, "search", fmt.Sprint((<-got)["value"]), "mar")
	mei.want(404, "POST", "/whisperwell/1/slack-options", search)
	ada.want(204, "POST", sheet+"/actions", shop("m"))
	click := <-got
	equal(t, "private", click["view"].(map[string]any)["private_metadata"], "secret-note")

	// What was offered for one list doesn't count for another one with the same name.
	again := bot.ok("views.open", "trigger_id", trigger(at), "view", anOrder).at("view").(map[string]any)["id"].(string)
	ada.want(400, "POST", "/whisperwell/1/views/"+strings.TrimLeft(again, "V0")+"/actions", shop("m"))
	s.exec("DELETE FROM slack_views WHERE view_id = " + strings.TrimLeft(again, "V0"))

	// Another form above it, as far as that goes.
	second := bot.ok("views.push", "trigger_id", click["trigger_id"].(string), "view", anOrder).at("view").(map[string]any)
	equal(t, "below", second["previous_view_id"], opened["id"])
	bot.fails("invalid_arguments", "views.push", "trigger_id", trigger(at), "view", anOrder)

	// What is wrong doesn't reach the program, and nobody sends a form of someone else.
	state := func(what, n string) string {
		return fmt.Sprintf(`{"state":[{"block":"what","action":"t","values":[%q]},{"block":"n","action":"t","values":[%q]},{"block":"b","action":"shop","values":["m"]}]}`, what, n)
	}
	for _, wrong := range []string{`{"state":[]}`, state(" ", ""), state("too long", ""), state("tea", "10"), state("tea", "1.5"), state("tea", "x")} {
		ada.want(400, "POST", sheet+"/submit", wrong)
	}
	mei.want(404, "POST", sheet+"/submit", state("tea", ""))
	mei.want(404, "POST", sheet+"/close", `{"all":false}`)
	equal(t, "nothing sent", len(got), 0)
	next := func(says string) string {
		t.Helper()
		answers <- says
		out := ada.want(200, "POST", sheet+"/submit", state("tea", "3"))
		data, _ := json.Marshal(out.body)
		return string(data)
	}
	equal(t, "errors", next(`{"response_action":"errors","errors":{"what":"Sold out","x":"y"}}`), `{"errors":{"what":"Sold out"},"next":"errors"}`)
	sent := <-got
	values, _ := json.Marshal(sent["view"].(map[string]any)["state"])
	equal(t, "values", string(values), `{"values":{"b":{"shop":{"selected_option":{"text":{"emoji":true,"text":"Market","type":"plain_text"},"value":"m"},"type":"external_select"}},"n":{"t":{"type":"number_input","value":"3"}},"what":{"t":{"type":"plain_text_input","value":"tea"}}}}`)
	if out := next(`{"response_action":"update","view":` + anOrder + `}`); !strings.Contains(out, `"next":"update"`) || !strings.Contains(out, `"id":`+id) || strings.Contains(out, "secret-note") {
		t.Error(out)
	}
	<-got
	for _, odd := range []string{`{"response_action":"dance"}`, "<h1>Internal error</h1>", "[]"} {
		answers <- odd
		ada.want(504, "POST", sheet+"/submit", state("tea", ""))
		<-got
	}
	// Twice at once reaches the program once.
	s.exec("UPDATE slack_views SET sent_at = now()")
	ada.want(429, "POST", sheet+"/submit", state("tea", ""))
	s.exec("UPDATE slack_views SET sent_at = NULL")
	s.exec("UPDATE users SET active = false WHERE user_id = " + botID)
	ada.want(409, "POST", sheet+"/submit", state("tea", ""))
	s.exec("UPDATE users SET active = true WHERE user_id = " + botID)
	equal(t, "nothing sent", len(got), 0)
	equal(t, "clear", next(`{"response_action":"clear"}`), `{"next":"clear"}`)
	<-got
	equal(t, "all gone", s.count("SELECT count(*) FROM slack_views"), 0)
	ada.want(404, "POST", sheet+"/submit", state("tea", ""))

	// Closing it is told if the program wants that.
	bot.ok("views.open", "trigger_id", trigger(at), "view", anOrder)
	sheet = "/whisperwell/1/views/" + s.one("SELECT max(view_id) FROM slack_views")
	ada.want(204, "POST", sheet+"/close", `{"all":true}`)
	closed := <-got
	equal(t, "closed", fmt.Sprint(closed["type"], closed["is_cleared"]), "view_closedtrue")
	bot.ok("views.open", "trigger_id", trigger(at), "view", strings.Replace(anOrder, `{`, `{"clear_on_close":true,`, 1))
	ada.want(204, "POST", "/whisperwell/1/views/"+s.one("SELECT max(view_id) FROM slack_views")+"/close", `{"all":false}`)
	equal(t, "cleared", (<-got)["is_cleared"], true)

	// Something for one person. Nobody else gets it, and it isn't a message.
	before := s.count("SELECT count(*) FROM messages")
	bot.ok("chat.postEphemeral", "channel", place, "user", slackID(slack.Person, s.ada), "text", "only *you*")
	said := ""
	for range 20 { // after those of the forms
		if one, ok := hear()["note"].(map[string]any); ok {
			said = fmt.Sprint(one["html"], number(one["channel"]))
			break
		}
	}
	equal(t, "heard", said, "<p>only <strong>you</strong></p>"+room)
	equal(t, "nobody else", len(others()), 0)
	bot.fails("user_not_in_channel", "chat.postEphemeral", "channel", place, "user", "U999999999", "text", "x")
	equal(t, "note", s.one("SELECT html FROM slack_notes"), "<p>only <strong>you</strong></p>")
	equal(t, "for", s.one("SELECT people::text FROM events WHERE kind = 'whisperwell_slack' AND op = 'note'"), "{"+s.ada+"}")
	equal(t, "no message", s.count("SELECT count(*) FROM messages"), before)
	// A bot that may not post there can't get around it this way.
	s.exec("UPDATE channels SET can_send_message_group = (SELECT system_group('role:administrators')) WHERE channel_id = " + room)
	bot.fails("restricted_action", "chat.postEphemeral", "channel", place, "user", slackID(slack.Person, s.ada), "text", "x")
}
