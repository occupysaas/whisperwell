// Adapted from Zulip: zerver/tests/test_outgoing_webhook_system.py and
// zerver/tests/test_outgoing_webhook_interfaces.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: a real server answers, and our own rules.

package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/messages"
	"github.com/occupysaas/whisperwell/internal/outbound"
	"github.com/occupysaas/whisperwell/internal/people"
	"github.com/occupysaas/whisperwell/internal/webhooks"
)

// behind is a server that answers for bots.
type behind struct {
	*httptest.Server
	mu     sync.Mutex
	got    []*http.Request
	bodies []string
	answer http.HandlerFunc // set between questions
}

func (b *behind) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	b.mu.Lock()
	b.got, b.bodies = append(b.got, r.Clone(r.Context())), append(b.bodies, string(body))
	answer := b.answer
	b.mu.Unlock()
	answer(w, r)
}

func (b *behind) set(answer http.HandlerFunc) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.answer = answer
}

// taken returns what came since the last time.
func (b *behind) taken() (got []*http.Request, bodies []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	got, bodies = b.got, b.bodies
	b.got, b.bodies = nil, nil
	return got, bodies
}

func says(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status); _, _ = io.WriteString(w, body) }
}

// newAsker starts a server behind bots, lets bots use it, and returns what asks it.
func newAsker(t *testing.T, s *site) (*behind, *webhooks.Asker) {
	t.Helper()
	b := &behind{answer: says(200, "")}
	b.Server = httptest.NewServer(b)
	t.Cleanup(b.Close)
	sites, err := outbound.ReadSites(b.URL)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := New(Config{App: fstest.MapFS{}, DB: s.db, Live: runLive(t, s.db), WebhookSites: sites})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	s.url = srv.URL
	const at = "https://chat.example.com"
	everyone := &people.Service{DB: s.db, Auth: &auth.Service{DB: s.db, Origin: func(*http.Request) string { return at }}}
	return b, &webhooks.Asker{Service: webhooks.Service{People: everyone, Posts: &messages.Service{DB: s.db, People: everyone}}, Site: at, Sites: sites, Version: "1", Timeout: time.Second}
}

func jsonText(text string) string { data, _ := json.Marshal(text); return string(data) }

func TestOutgoingWebhooks(t *testing.T) {
	t.Parallel()
	s, ada, mei, noam, noamID := newPeopleSite(t)
	b, asker := newAsker(t, s)
	open := s.newChannel(ada, "Open")
	hidden := s.newChannel(ada, "Hidden", "invite_only", "true", "subscribers", "["+s.ada+","+noamID+"]")
	made := mei.zulip(200, "POST", botsPath, form("short_name", "ask", "full_name", "Ask", "bot_type", "3", "payload_url", jsonText(b.URL+"/hook"), "interface_type", "1", "command", "/Deploy"))
	bot, token, secret := number(made.at("user_id")), made.at("token").(string), made.at("signing_secret").(string)
	equal(t, "token", len(token), 32)
	robot := s.withToken("ask-bot@whisperwell.invalid", made.at("api_key").(string))

	var got []*http.Request
	var bodies []string
	// work asks everything that waits, and returns how many requests came.
	work := func() int {
		t.Helper()
		b.taken()
		s.exec("UPDATE bot_calls SET next_at = clock_timestamp()")
		if err := asker.Work(t.Context()); err != nil {
			t.Fatal(err)
		}
		got, bodies = b.taken()
		return len(got)
	}
	last := func() string {
		return s.one(`SELECT concat_ws(' | ', sender_id, coalesce(channel_id::text, 'direct'), topic, content, client) FROM messages WHERE client <> 'Internal' ORDER BY message_id DESC LIMIT 1`)
	}
	waiting := func() int { return s.count("SELECT count(*) FROM bot_calls") }
	b.set(says(200, `{"content":"Here you are"}`))

	// A mention. The request is in Zulip's format, and signed.
	id := mei.say(open, "Plan", "@**Ask** how *much*?")
	equal(t, "requests", work(), 1)
	equal(t, "answer", last(), bot+" | "+open+" | Plan | Here you are | OutgoingWebhookResponse")
	var in struct {
		Data, Token, Trigger string
		Email                string `json:"bot_email"`
		Name                 string `json:"bot_full_name"`
		Message              object
	}
	if err := json.Unmarshal([]byte(bodies[0]), &in); err != nil {
		t.Fatal(err)
	}
	equal(t, "request", fmt.Sprint(in.Data, "|", in.Token == token, "|", in.Trigger, "|", in.Email, "|", in.Name), "@**Ask** how *much*?|true|mention|ask-bot@whisperwell.invalid|Ask")
	equal(t, "message", fmt.Sprint(number(in.Message["id"]), in.Message["display_recipient"], in.Message["subject"], in.Message["content"], in.Message["sender_full_name"], in.Message["type"]),
		id+"OpenPlan@**Ask** how *much*?Mei Tanakastream")
	if html := in.Message["rendered_content"].(string); !strings.Contains(html, "<em>much</em>") {
		t.Errorf("as HTML it's %q", html)
	}
	if _, ok := in.Message["flags"]; ok {
		t.Error("the message has someone's flags")
	}
	sent := got[0].Header
	equal(t, "path", got[0].URL.Path, "/hook")
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(sent.Get("webhook-id") + "." + sent.Get("webhook-timestamp") + "." + bodies[0]))
	equal(t, "signature", sent.Get("webhook-signature"), "v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))

	// A command, and a conversation.
	mei.say(open, "Plan", "/deploy staging")
	equal(t, "requests", work(), 1)
	if !strings.Contains(bodies[0], `"trigger":"command"`) {
		t.Error(bodies[0])
	}
	mei.say(open, "Plan", "/Deploy\nproduction")
	equal(t, "in capitals", work(), 1)
	mei.say(open, "Plan", "/deploy @**Ask** @**Ask**")
	equal(t, "asked once", work(), 1)
	mei.tell(bot+","+noamID, "Hi")
	equal(t, "requests", work(), 1)
	equal(t, "answer", last(), bot+" | direct | Here you are | OutgoingWebhookResponse")
	equal(t, "to the same people", s.count("SELECT count(DISTINCT conversation_id) FROM messages WHERE content IN ('Hi', 'Here you are') AND conversation_id IS NOT NULL"), 1)

	// Nobody asks it with these.
	for _, text := range []string{"Ask", "@_**Ask**", "`@**Ask**`", "@**all**", "/deployment", "a /deploy", "/me deploys"} {
		mei.say(open, "Plan", text)
	}
	mei.zulip(200, "PATCH", "/messages/"+mei.say(open, "Plan", "x"), form("content", "@**Ask** edited"))
	mei.tell(noamID, "/deploy")
	_, other := ada.newBot("other")
	other.say(open, "Plan", "@**Ask** hello")
	other.tell(bot, "hello")
	robot.say(open, "Plan", "/deploy @**Ask**")
	equal(t, "waiting", waiting(), 0)

	// Of a private channel it hears only if it or its owner is in it.
	noam.say(hidden, "Plan", "/deploy @**Ask**")
	equal(t, "waiting", waiting(), 0)
	s.putIn(hidden, s.mei)
	noam.say(hidden, "Plan", "/deploy @**Ask**")
	equal(t, "waiting", waiting(), 1)
	s.exec("UPDATE subscriptions SET active = false WHERE user_id = $1 AND channel_id = $2", s.mei, hidden)
	equal(t, "its owner left before", work(), 0)
	equal(t, "waiting", waiting(), 0)
	s.putIn(hidden, bot)
	noam.say(hidden, "Plan", "/deploy @**Ask**")
	equal(t, "requests", work(), 1)
	equal(t, "answer", last(), bot+" | "+hidden+" | Plan | Here you are | OutgoingWebhookResponse")

	// Other answers.
	failed := "I couldn’t get an answer from my service. Please try again later."
	notes := func() []string { s.exec("DELETE FROM bot_warnings"); return mei.notices() }
	before := len(notes())
	for _, one := range []struct {
		answer http.HandlerFunc
		says   string // "" for nothing
		why    string // to the owner
	}{
		{says(200, ""), "", ""}, {says(204, ""), "", ""}, {says(200, "{}"), "", ""}, {says(200, `""`), "", ""}, {says(200, `{"response_not_required":true,"content":"x"}`), "", ""}, {says(200, `{"content":" "}`), "", ""},
		{says(200, `{"response_string":"old","content":"new"}`), "old", ""}, {says(201, `{"content":"a\u0000b"}`), "ab", ""},
		{says(200, "ok"), failed, "its service responded in an unknown format."}, {says(200, `["x"]`), failed, "its service responded in an unknown format."},
		{says(200, `{"content":5}`), failed, "its service responded in an unknown format."}, {says(200, `{"content":"`+strings.Repeat("x", 1<<20)+`"}`), failed, "its service responded in an unknown format."},
		{says(500, "secret words"), failed, "its service responded with the error 500."}, {says(404, ""), failed, "its service responded with the error 404."},
		{func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/else", http.StatusFound) }, failed, "its service responded with the error 302."},
	} {
		b.set(one.answer)
		asked := mei.say(open, "Plan", "@**Ask** go")
		equal(t, "requests", work(), 1)
		equal(t, "waiting", waiting(), 0)
		want := one.says
		if want == "" {
			want = "@**Ask** go"
		}
		if got := strings.Split(last()+" | | ", " | ")[3]; got != want && !(want == "@**Ask** go" && s.one("SELECT max(message_id)::text FROM messages") == asked) {
			t.Errorf("the answer is %q, and not %q", got, want)
		}
		all := notes()
		if one.why == "" {
			equal(t, "notes", len(all), before)
			continue
		}
		before++
		equal(t, "notes", len(all), before)
		equal(t, "why", all[len(all)-1], "@_**Ask|"+bot+"** couldn’t answer: "+one.why)
	}

	// The words of the failure are in the language of the one who asked.
	noam.zulip(200, "PATCH", "/settings", form("default_language", "de"))
	noam.tell(bot, "Hallo")
	work()
	equal(t, "in German", strings.Split(last(), " | ")[2], "Ich habe von meinem Dienst keine Antwort bekommen. Bitte versuchen Sie es später noch einmal.")

	notes()

	// It's asked four times, with the same number, when that can help.
	for _, one := range []struct {
		answer http.HandlerFunc
		why    string
	}{
		{says(503, ""), "its service responded with the error 503."},
		{func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }, "its service didn’t respond within 10 seconds."},
		{func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, "there was no connection to its service."},
	} {
		b.set(one.answer)
		mei.say(open, "Plan", "@**Ask** go")
		numbers := map[string]bool{}
		for try := range 4 {
			equal(t, "waiting", waiting(), 1)
			if try > 0 {
				equal(t, "pause", s.count("SELECT count(*) FROM bot_calls WHERE next_at > now() + interval '3 seconds'"), 1)
			}
			equal(t, "requests", work(), 1)
			numbers[got[0].Header.Get("webhook-id")] = true
		}
		equal(t, "numbers", len(numbers), 1)
		equal(t, "waiting", waiting(), 0)
		all := notes()
		equal(t, "why", all[len(all)-1], "@_**Ask|"+bot+"** couldn’t answer: "+one.why)
	}
	b.set(says(503, ""))
	mei.say(open, "Late", "@**Ask** go")
	work()
	b.set(says(200, `{"content":"At last"}`))
	equal(t, "requests", work(), 1)
	equal(t, "answer", last(), bot+" | "+open+" | Late | At last | OutgoingWebhookResponse")

	// What waited for long isn't asked any more, and what is gone neither.
	mei.say(open, "Plan", "@**Ask** go")
	s.exec("UPDATE bot_calls SET asked_at = now() - interval '11 minutes'")
	before = len(notes())
	equal(t, "requests", work(), 0)
	equal(t, "answer", strings.Split(last(), " | ")[3], failed)
	late := notes()
	equal(t, "notes", len(late), before+1)
	equal(t, "why", late[len(late)-1], "@_**Ask|"+bot+"** couldn’t answer: a question to it had waited for more than 10 minutes.")
	ada.zulip(200, "DELETE", "/messages/"+mei.say(open, "Plan", "@**Ask** go"), "")
	equal(t, "waiting", waiting(), 0)

	// Things that happen while the service thinks.
	during := func(do func()) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { do(); _, _ = io.WriteString(w, `{"content":"Done"}`) }
	}
	count := func() int { return s.count("SELECT count(*) FROM messages WHERE sender_id = " + bot) }
	moving := mei.say(open, "Plan", "@**Ask** go")
	b.set(during(func() { s.exec("UPDATE messages SET topic = 'Elsewhere' WHERE message_id = $1", moving) }))
	work()
	equal(t, "follows the message", last(), bot+" | "+open+" | Elsewhere | Done | OutgoingWebhookResponse")
	n := count()
	gone := mei.say(open, "Plan", "@**Ask** go")
	b.set(during(func() { s.exec("DELETE FROM messages WHERE message_id = $1", gone) }))
	work()
	equal(t, "answers", count(), n)
	mei.say(open, "Plan", "@**Ask** go")
	b.set(during(func() { s.exec("UPDATE bot_calls SET tries = tries + 1, taken_at = clock_timestamp()") })) // another server
	work()
	equal(t, "answers", count(), n)
	s.exec("DELETE FROM bot_calls")
	mei.say(open, "Plan", "@**Ask** go")
	s.exec("DELETE FROM bot_warnings")
	b.set(func(w http.ResponseWriter, _ *http.Request) {
		ada.zulip(200, "PATCH", botsPath+"/"+bot, form("bot_owner_id", noamID))
		w.WriteHeader(http.StatusInternalServerError)
	})
	work()
	told := noam.notices()
	equal(t, "the new owner hears", told[len(told)-1], "@_**Ask|"+bot+"** konnte nicht antworten: Der Dienst hat den Fehler 500 gemeldet.")
	ada.zulip(200, "PATCH", botsPath+"/"+bot, form("bot_owner_id", s.mei))
	n = count()
	mei.say(open, "Plan", "@**Ask** go")
	b.set(during(func() { mei.zulip(200, "DELETE", botsPath+"/"+bot, "") }))
	work()
	equal(t, "answers", count(), n)
	equal(t, "waiting", waiting(), 0)
	mei.say(open, "Plan", "/deploy")
	equal(t, "waiting", waiting(), 0)
}

// The answers in Slack's format, and a channel where the bot can't write.
func TestOutgoingSlackFormat(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, _ := newPeopleSite(t)
	b, asker := newAsker(t, s)
	open := s.newChannel(ada, "Open")
	made := mei.zulip(200, "POST", botsPath, form("short_name", "ask", "full_name", "Ask", "bot_type", "3", "payload_url", jsonText(b.URL), "interface_type", "2"))
	bot := number(made.at("user_id"))
	work := func() url.Values {
		t.Helper()
		if err := asker.Work(t.Context()); err != nil {
			t.Fatal(err)
		}
		_, bodies := b.taken()
		equal(t, "requests", len(bodies), 1)
		values, err := url.ParseQuery(bodies[0])
		if err != nil {
			t.Fatal(err)
		}
		return values
	}
	b.set(says(200, `{"text":"Yes","content":"No"}`))
	id := mei.say(open, "Plan", "@**Ask** & more")
	in := work()
	in.Del("token")
	at := s.one("SELECT floor(extract(epoch FROM sent_at))::bigint::text FROM messages WHERE message_id = $1", id)
	equal(t, "request", in.Encode(), url.Values{"team_id": {"T1"}, "team_domain": {"chat.example.com"}, "channel_id": {"C" + open}, "channel_name": {"Open"}, "thread_ts": {at}, "timestamp": {at},
		"user_id": {"U" + s.mei}, "user_name": {"Mei Tanaka"}, "text": {"@**Ask** & more"}, "trigger_word": {"mention"}, "service_id": {bot}}.Encode())
	equal(t, "answer", s.one("SELECT content FROM messages ORDER BY message_id DESC LIMIT 1"), "Yes")
	mei.tell(bot, "Hi")
	in = work()
	equal(t, "direct", in.Get("channel_name")+in.Get("channel_id")[:1]+in.Get("trigger_word"), "directmessageDdirect_message")

	ada.zulip(200, "PATCH", "/streams/"+open, form("can_send_message_group", `{"new":`+s.systemGroup("administrators")+`}`))
	n := s.count("SELECT count(*) FROM messages WHERE sender_id = " + bot)
	ada.say(open, "Plan", "@**Ask** go")
	work()
	equal(t, "answers", s.count("SELECT count(*) FROM messages WHERE sender_id = "+bot), n)
	equal(t, "waiting", s.count("SELECT count(*) FROM bot_calls"), 0)
	all := mei.notices()
	equal(t, "why", all[len(all)-1], "@_**Ask|"+bot+"** couldn’t answer: it isn’t allowed to send messages there.")
}

// Several ask at the same time. One bot has at most four questions at once, and each has one answer.
func TestOutgoingAtOnce(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, _ := newPeopleSite(t)
	b, asker := newAsker(t, s)
	open := s.newChannel(ada, "Open")
	mei.zulip(200, "POST", botsPath, form("short_name", "ask", "full_name", "Ask", "bot_type", "3", "payload_url", jsonText(b.URL)))
	var mu sync.Mutex
	now, most := 0, 0
	b.set(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		now++
		most = max(most, now)
		mu.Unlock()
		time.Sleep(50 * time.Millisecond)
		mu.Lock()
		now--
		mu.Unlock()
		_, _ = io.WriteString(w, `{"content":"Yes"}`)
	})
	for range 12 {
		mei.say(open, "Plan", "@**Ask** go")
	}
	for s.count("SELECT count(*) FROM bot_calls") > 0 {
		var all sync.WaitGroup
		for range 8 {
			all.Go(func() {
				if err := asker.Work(t.Context()); err != nil {
					t.Error(err)
				}
			})
		}
		all.Wait()
	}
	_, bodies := b.taken()
	equal(t, "requests", len(bodies), 12)
	equal(t, "answers", s.count("SELECT count(*) FROM messages WHERE content = 'Yes'"), 12)
	if most < 2 || most > 4 {
		t.Errorf("%d questions at once", most)
	}
}

func TestOutgoingSettings(t *testing.T) {
	t.Parallel()
	s, ada, mei, noam, _ := newPeopleSite(t)
	b, asker := newAsker(t, s)
	make := func(more ...string) string {
		return form(append([]string{"short_name", "ask", "full_name", "Ask", "bot_type", "3"}, more...)...)
	}
	const closed = "The address has to begin with https:// and be on the internet, or belong to a site that whoever runs this server allows."
	mei.refused("Missing 'payload_url' argument", "POST", botsPath, make())
	for _, address := range []string{"http://example.com/hook", "https://10.0.0.5/", "https://127.0.0.1:8443/", "https://[::1]/", "https://169.254.169.254/latest", "https://me:word@example.com/", "https://example.com/#x"} {
		mei.refused(closed, "POST", botsPath, make("payload_url", jsonText(address)))
	}
	for _, address := range []string{"", "example.com", "ftp://example.com", "javascript:x", "https:///x"} {
		mei.refused("Invalid payload_url: Value error, Not a URL", "POST", botsPath, make("payload_url", jsonText(address)))
	}
	good := jsonText("https://example.com/hook?a=b")
	mei.refused("Invalid interface type", "POST", botsPath, make("payload_url", good, "interface_type", "3"))
	for _, command := range []string{"a b", "ä", "-x", strings.Repeat("a", 33), "a/b"} {
		mei.refused("A command can have 32 small letters, digits, hyphens and underscores.", "POST", botsPath, make("payload_url", good, "command", command))
	}
	mei.refused("This command is already in use.", "POST", botsPath, make("payload_url", good, "command", "/poll"))
	s.exec("UPDATE permissions SET can_create_bots_group = system_group('role:administrators')")
	mei.refused("Insufficient permission", "POST", botsPath, make("payload_url", good)) // the permission for incoming webhooks isn't enough
	s.exec("UPDATE permissions SET can_create_bots_group = system_group('role:members')")
	equal(t, "bots", s.count("SELECT count(*) FROM users WHERE bot_type = 3"), 0)

	made := mei.zulip(200, "POST", "/register", form("event_types", `["realm_bot"]`))
	queue := fmt.Sprint(made.at("queue_id"))
	made = mei.zulip(200, "POST", botsPath, make("payload_url", good, "command", "ask"))
	bot, token := number(made.at("user_id")), made.at("token").(string)
	at := "/whisperwell/1/bots/" + bot
	seen := "-1"
	events := func() string { // the next one with services, which the test waits for
		t.Helper()
		for {
			for _, one := range mei.zulip(200, "GET", "/events?"+form("queue_id", queue, "last_event_id", seen), "").at("events").([]any) {
				seen = number(one.(object)["id"])
				if bot, ok := one.(object)["bot"].(object); ok && bot["services"] != nil {
					data, _ := json.Marshal(bot)
					return string(data)
				}
			}
		}
	}
	if said := events(); !strings.Contains(said, `"services":[{"base_url":"https://example.com/hook?a=b","interface":1,"token":""}]`) {
		t.Error(said)
	}
	state := mei.zulip(200, "POST", "/register", form("event_types", `["realm_bot"]`))
	equal(t, "state", fmt.Sprint(state.at("realm_bots", 0, "services")), "[map[base_url:https://example.com/hook?a=b interface:1 token:]]")
	equal(t, "behind", fmt.Sprint(mei.want(200, "GET", at, "").body), "map[address:https://example.com/hook?a=b command:ask format:1]")
	noam.want(404, "GET", at, "")
	equal(t, "commands", fmt.Sprint(noam.want(200, "GET", "/whisperwell/1/commands", "").body), "map[commands:[map[bot:"+bot+" command:ask]]]")

	// A command belongs to one bot, unless that is off.
	second := func(more ...string) string {
		return form(append([]string{"short_name", "two", "full_name", "Two", "bot_type", "3", "payload_url", good}, more...)...)
	}
	noam.refused("This command is already in use.", "POST", botsPath, second("command", "ask"))
	two := number(noam.zulip(200, "POST", botsPath, second()).at("user_id"))
	noam.refused("This command is already in use.", "PATCH", botsPath+"/"+two, form("command", "ask"))
	mei.zulip(200, "DELETE", botsPath+"/"+bot, "")
	equal(t, "commands", fmt.Sprint(noam.want(200, "GET", "/whisperwell/1/commands", "").body), "map[commands:[]]")
	noam.zulip(200, "PATCH", botsPath+"/"+two, form("command", "ask"))
	mei.zulip(200, "POST", "/users/"+bot+"/reactivate", "")
	mei.refused("This command is already in use.", "PATCH", botsPath+"/"+bot, form("command", "ask"))
	mei.zulip(200, "PATCH", botsPath+"/"+bot, form("command", "other"))
	mei.zulip(200, "PATCH", botsPath+"/"+bot, form("command", ""))
	equal(t, "behind", fmt.Sprint(mei.want(200, "GET", at, "").body), "map[address:https://example.com/hook?a=b format:1]")

	// Its owner hears if someone else changes where its messages go.
	before := len(mei.notices())
	mei.refused(closed, "PATCH", botsPath+"/"+bot, form("service_payload_url", jsonText("http://example.com")))
	r := mei.zulip(200, "PATCH", botsPath+"/"+bot, form("service_payload_url", jsonText(b.URL+"/x"), "service_interface", "2"))
	equal(t, "answer", fmt.Sprint(r.at("service_payload_url"), r.at("service_interface")), b.URL+"/x2")
	if said := events(); !strings.Contains(said, `"interface":2`) {
		t.Error(said)
	}
	equal(t, "notes", len(mei.notices()), before)
	noam.refused("Insufficient permission", "PATCH", botsPath+"/"+bot, form("service_payload_url", good))
	ada.zulip(200, "PATCH", botsPath+"/"+bot, form("service_payload_url", jsonText("https://example.com:8443/secret")))
	all := mei.notices()
	equal(t, "note", all[len(all)-1], "@_**Ada Bello|"+s.ada+"** changed the service address of @_**Ask|"+bot+"**. Messages for the bot are now sent to `https://example.com:8443`.")
	if said := events(); said != `{"services":[{"base_url":"https://example.com:8443/secret","interface":1,"token":""}],"user_id":`+bot+`}` {
		t.Error(said)
	}
	equal(t, "audit log, where addresses are left out", s.one("SELECT concat_ws(' ', actor_name, action, changes) FROM audit_entries WHERE object_id = $1 ORDER BY id DESC LIMIT 1", bot),
		`Ada Bello changed [{"changedTo": "", "fieldName": "address", "changedFrom": ""}, {"changedTo": "1", "fieldName": "format", "changedFrom": "2"}]`)
	equal(t, "without secrets", s.count("SELECT count(*) FROM audit_entries WHERE changes::text LIKE '%"+token+"%' OR changes::text LIKE '%whsec%'"), 0)

	// A new key comes with a new token and secret.
	r = mei.zulip(200, "POST", botsPath+"/"+bot+"/api_key/regenerate", "")
	if next := r.at("token").(string); next == token || len(next) != 32 || !strings.HasPrefix(r.at("signing_secret").(string), "whsec_") {
		t.Errorf("the new token is %q", next)
	}
	general, _ := mei.newBot("plain")
	mei.refused("Only bots for outgoing webhooks have an address and a command.", "PATCH", botsPath+"/"+general, form("command", "x"))
	if r := mei.zulip(200, "POST", botsPath+"/"+general+"/api_key/regenerate", ""); r.body.(object)["token"] != nil {
		t.Error("a general bot has a token")
	}

	// An address that whoever runs the server doesn't allow any more. A name that leads into
	// the local network is refused at the connection.
	for _, address := range []string{b.URL, strings.Replace(b.URL, "http://127.0.0.1", "https://localhost", 1)} {
		s.exec("UPDATE bot_services SET address = $2 WHERE user_id = $1", bot, address)
		s.exec("DELETE FROM bot_warnings")
		asker.Sites = nil
		mei.tell(bot, "Hi")
		if err := asker.Work(t.Context()); err != nil {
			t.Fatal(err)
		}
		_, bodies := b.taken()
		equal(t, "requests", len(bodies), 0)
		equal(t, "waiting", s.count("SELECT count(*) FROM bot_calls"), 0)
		all = mei.notices()
		equal(t, "why", all[len(all)-1], "@_**Ask|"+bot+"** couldn’t answer: this server doesn’t allow the address of its service.")
	}
}

// Thousands that wait for a slow bot don't hold up another.
func TestOutgoingBehindASlowBot(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, _ := newPeopleSite(t)
	b, asker := newAsker(t, s)
	open := s.newChannel(ada, "Open")
	made := func(name string) string {
		return number(mei.zulip(200, "POST", botsPath, form("short_name", name, "full_name", name, "bot_type", "3", "payload_url", jsonText(b.URL+"/"+name))).at("user_id"))
	}
	slow, quick := made("Slow"), made("Quick")
	one := mei.say(open, "Plan", "@**Quick** go")
	s.exec("DELETE FROM bot_calls")
	// Many messages, and four requests that run.
	s.exec("ALTER TABLE bot_calls DROP CONSTRAINT bot_calls_message_id_bot_id_key")
	s.exec("INSERT INTO bot_calls (message_id, bot_id, reason, taken_at) SELECT $1::bigint, $2::bigint, 'mention', CASE WHEN n < 5 THEN now() END FROM generate_series(1, 20000) n", one, slow)
	s.exec("INSERT INTO bot_calls (message_id, bot_id, reason) VALUES ($1, $2, 'mention')", one, quick)
	if err := asker.Work(t.Context()); err != nil {
		t.Fatal(err)
	}
	got, _ := b.taken()
	equal(t, "requests", len(got), 1)
	equal(t, "path", got[0].URL.Path, "/Quick")
	equal(t, "waiting", s.count("SELECT count(*) FROM bot_calls"), 20000)
}
