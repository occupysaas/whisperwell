package parity

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/mail"
	"github.com/occupysaas/whisperwell/internal/mail/mailtest"
	"github.com/occupysaas/whisperwell/internal/server"
	"github.com/occupysaas/whisperwell/internal/store/storetest"
)

// whisperwell gives each case a server with a database of its own.
type whisperwell struct {
	t     *testing.T
	built []string
}

func (w whisperwell) Built(operation string) bool { return slices.Contains(w.built, operation) }

func (w whisperwell) Start(ctx context.Context, passwordsOff bool) (*Organization, error) {
	db := storetest.New(w.t)
	// Zulip sends emails, and some invitations need them.
	sender, err := mail.New(mail.Config{Addr: mailtest.New(w.t).Addr, From: "whisperwell@example.com", TLS: "off"}, "https://whisperwell.example.com")
	if err != nil {
		return nil, err
	}
	live := &events.Service{DB: db}
	handler, err := server.New(server.Config{App: fstest.MapFS{}, DB: db, Mail: sender, Live: live})
	if err != nil {
		return nil, err
	}
	running, stop := context.WithCancel(context.WithoutCancel(ctx))
	ended := make(chan struct{})
	go func() { live.Run(running); close(ended) }()
	srv := httptest.NewServer(handler)
	// An address can't end with a number such as 127.0.0.1.
	site := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	o := &Organization{URL: site, Client: srv.Client(), Accounts: map[string]Account{}, Close: func() { stop(); <-ended; srv.Close() }}
	o.Client.CheckRedirect = noRedirect
	o.SignIn = func(ctx context.Context, a Account) ([]*http.Cookie, error) {
		var session struct{}
		return call(ctx, o, nil, "POST", "/whisperwell/1/session", map[string]string{"email": a.Email, "password": Password}, &session)
	}
	for _, p := range People {
		role := map[string]auth.Role{"owner": auth.Owner, "administrator": auth.Administrator, "member": auth.Member, "guest": auth.Guest}[p.Role]
		user := auth.User{Email: p.Email, DisplayName: p.Name, Role: role}
		id, err := auth.AddUser(ctx, db, user, Password)
		if err != nil {
			return nil, err
		}
		a := Account{ID: id, Email: p.Email}
		// First, because a new permission ends sessions and keys.
		if role == auth.Administrator {
			for _, p := range []auth.Permission{auth.CreateUsers, auth.ChangeEmails} {
				if err := auth.Allow(ctx, db, p, a.Email, true); err != nil {
					return nil, err
				}
			}
		}
		cookies, err := o.SignIn(ctx, a)
		if err != nil {
			return nil, err
		}
		var token struct{ Token string }
		if _, err := call(ctx, o, cookies, "POST", "/whisperwell/1/tokens", map[string]string{"name": "parity", "current": Password}, &token); err != nil {
			return nil, err
		}
		a.Key = token.Token
		if p.Deactivated {
			// The first one is the owner. Only the real operation also ends sessions and keys.
			owner, err := o.SignIn(ctx, o.Accounts[first(People[0])])
			if err != nil {
				return nil, err
			}
			if _, err := call(ctx, o, owner, "DELETE", fmt.Sprint("/json/users/", id), nil, nil); err != nil {
				return nil, err
			}
		}
		o.Accounts[first(p)] = a
	}
	if passwordsOff {
		if _, err := db.Exec(ctx, "UPDATE sign_in_settings SET passwords=false"); err != nil {
			return nil, err
		}
	}
	return o, nil
}

// call uses one of our own operations.
func call(ctx context.Context, o *Organization, cookies []*http.Cookie, method, path string, body, into any) ([]*http.Cookie, error) {
	req, err := http.NewRequestWithContext(ctx, method, o.URL+path, strings.NewReader(text(body)))
	if err != nil {
		return nil, err
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	res, err := o.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode >= 300 {
		return nil, fmt.Errorf("%s %s gave status %d", method, path, res.StatusCode)
	}
	if into == nil {
		return res.Cookies(), nil
	}
	return res.Cookies(), json.NewDecoder(res.Body).Decode(into)
}

// Whisperwell answers like Zulip, except where differences.json says otherwise
// and where an operation isn't built.
func TestParity(t *testing.T) {
	built, err := Built("../../api/built.txt")
	if err != nil {
		t.Fatal(err)
	}
	wanted, err := Wanted()
	if err != nil {
		t.Fatal(err)
	}
	used := map[int]int{}
	reached := map[string][]string{}
	var mu sync.Mutex
	t.Run("cases", func(t *testing.T) {
		for _, c := range Cases {
			t.Run(c.ID(), func(t *testing.T) {
				t.Parallel()
				zulip, err := Load("answers", c)
				if err != nil {
					t.Fatalf("%v. Save Zulip's answer with test/parity/record.", err)
				}
				ours, err := Do(t.Context(), whisperwell{t, built}, c)
				if err != nil {
					t.Fatal(err)
				}
				mu.Lock()
				defer mu.Unlock()
				if ours.Waiting != "" {
					reached[c.ID()] = []string{}
					for _, step := range ours.Steps {
						reached[c.ID()] = append(reached[c.ID()], step.question())
					}
				}
				for _, d := range Unwanted(Compare(c, zulip, ours), wanted, used) {
					t.Error(d)
				}
			})
		}
	})
	if t.Failed() {
		return // a case that ended early didn't reach all of its differences
	}
	for _, w := range Stale(wanted, used, reached) {
		t.Errorf("differences.json: %s, %s, %s is no longer different. Remove it.", w.Case, w.Request, w.At)
	}
}

// fake is a server for the tests of the tool itself. answer gives the bodies.
type fake struct {
	answer func(*http.Request) (int, string)
	built  bool
}

func (f fake) Built(string) bool { return f.built }

func (f fake) Start(context.Context, bool) (*Organization, error) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		status, body := f.answer(r)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	// An address can't end with a number such as 127.0.0.1.
	site := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	o := &Organization{URL: site, Realm: "r", Client: srv.Client(), Accounts: map[string]Account{}, Close: srv.Close}
	for i, p := range People {
		o.Accounts[first(p)] = Account{ID: int64(i + 1), Email: p.Email, Key: strings.Repeat("k", 32)}
	}
	return o, nil
}

func always(body string) fake {
	return fake{built: true, answer: func(*http.Request) (int, string) { return 200, body }}
}

var ask = Case{Area: "tool", Name: "ask", Run: func(r *Run) {
	r.Send(Request{Who: Anyone, Method: "GET", Path: "/x"}).Name("message", "first", "first message")
}}

// found compares two bodies.
func found(t *testing.T, zulip, ours string) []string {
	t.Helper()
	var results [2]Result
	for i, body := range []string{zulip, ours} {
		var err error
		if results[i], err = Do(t.Context(), always(`{"first": 77, `+body+`}`), ask); err != nil {
			t.Fatalf("%s: %v", body, err)
		}
	}
	places := []string{}
	for _, d := range Compare(ask, results[0], results[1]) {
		places = append(places, strings.TrimPrefix(d.At, "body."))
	}
	return places
}

func TestFindsDifferences(t *testing.T) {
	now := time.Now().Unix()
	for _, test := range []struct{ about, zulip, ours, at string }{
		{"the same", `"user_id": 3, "a": [1, 2]`, `"a": [1, 2], "user_id": 3`, ""},
		{"another type", `"a": 1`, `"a": "1"`, "a"},
		{"a missing field", `"a": 1, "b": null`, `"a": 1`, "b"},
		{"one field too many", `"a": 1`, `"a": 1, "b": 1`, "b"},
		{"two people swapped", `"l": [{"user_id": 3}, {"user_id": 4}]`, `"l": [{"user_id": 4}, {"user_id": 3}]`, "l[0].user_id l[1].user_id"},
		{"another person", `"l": [{"sender_id": 3}]`, `"l": [{"sender_id": 4}]`, "l[0].sender_id"},
		{"the order of a list", `"a": [1, 2]`, `"a": [2, 1]`, "a[0] a[1]"},
		{"a longer list", `"a": [1]`, `"a": [1, 1]`, "a"},
		{"a set", `"allowed_methods": ["GET", "POST"]`, `"allowed_methods": ["POST", "GET"]`, ""},
		{"our own field", `"a": 1`, `"a": 1, "whisperwell_version": "1"`, ""},
		{"a time with a fraction", fmt.Sprintf(`"timestamp": %d`, now), fmt.Sprintf(`"timestamp": %d.5`, now), "timestamp"},
		{"other text", `"msg": "No"`, `"msg": "no"`, "msg"},
	} {
		if at := strings.Join(found(t, test.zulip, test.ours), " "); at != test.at {
			t.Errorf("%s: found %q, want %q", test.about, at, test.at)
		}
	}
}

func TestRefusesValues(t *testing.T) {
	now := time.Now().Unix()
	for about, body := range map[string]string{
		"a message without a name": `"message_id": 78`,
		"nobody":                   `"user_id": 99`,
		"an unknown identifier":    `"thing_id": 5`,
		"an unknown list of them":  `"a": [{"thing_ids": [5]}]`,
		"a link to nobody":         `"link": "x/#narrow/dm/99"`,
		"milliseconds":             fmt.Sprintf(`"timestamp": %d`, now*1000),
		"a time before the case":   fmt.Sprintf(`"timestamp": %d`, now-60),
		"a time after the case":    fmt.Sprintf(`"server_generation": %d`, now+60),
		"a queue that is none":     `"queue_id": "------------------------------------"`,
		"a key that is none":       `"api_key": "short"`,
	} {
		if _, err := Do(t.Context(), always(`{"first": 77, `+body+`}`), ask); err == nil {
			t.Errorf("%s was accepted", about)
		}
	}
	if _, err := Do(t.Context(), always(fmt.Sprintf(`{"first": 77, "l": [{"message_id": 77, "timestamp": %d}, {"message_id": 77, "timestamp": %d}]}`, now, now+1)), ask); err == nil {
		t.Error("a message with two times was accepted")
	}
	if _, err := Do(t.Context(), always(`{"first": 77, "message_id": 77, "server_generation": 1}`), ask); err == nil {
		t.Error("a time in 1970 was accepted")
	}
}

func TestNames(t *testing.T) {
	n := newNames()
	for _, add := range []struct {
		kind string
		id   int64
		name string
		ok   bool
	}{
		{"person", 1, "Mei", true}, {"person", 1, "Mei", true}, {"person", 2, "Mei", false}, {"person", 1, "Noam", false}, {"message", 1, "question", true},
	} {
		if err := n.add(add.kind, add.id, add.name); (err == nil) != add.ok {
			t.Errorf("%+v: %v", add, err)
		}
	}
}

func TestWaiting(t *testing.T) {
	c := Case{Area: "tool", Name: "wait", Waits: []string{"get-messages"}, Run: func(r *Run) {
		r.Send(Request{Who: Key("Mei"), Method: "GET", Path: "/x", Waits: "get-messages"})
	}}
	refuses := func(built bool, status int, code string) (Result, error) {
		return Do(t.Context(), fake{built: built, answer: func(*http.Request) (int, string) { return status, `{"code": "` + code + `"}` }}, c)
	}
	if r, err := refuses(false, 404, "NOT_SUPPORTED"); err != nil || r.Waiting != "get-messages" || len(r.Steps) != 0 {
		t.Errorf("%+v, %v", r, err)
	}
	if _, err := refuses(false, 401, "UNAUTHORIZED"); err == nil {
		t.Error("another refusal passed as waiting")
	}
	r, err := refuses(true, 404, "NOT_SUPPORTED")
	if err != nil || r.Waiting != "" {
		t.Fatalf("%+v, %v", r, err)
	}
	if len(Compare(c, Result{Steps: []Step{{Request: r.Steps[0].Request, Status: 200, Body: map[string]any{}}}}, r)) == 0 {
		t.Error("an operation that should work and doesn't isn't found")
	}
	if len(Compare(c, r, Result{})) == 0 {
		t.Error("an answer that is missing isn't found")
	}
}

func TestWantedDifferences(t *testing.T) {
	list := []Difference{{Case: "a", Request: "r", At: "x", Ours: "ours", Why: "w"}, {Case: "a", Request: "r", At: "gone", Ours: 1, Why: "w"}}
	used := map[int]int{}
	left := Unwanted([]Difference{{Case: "a", Request: "r", At: "x", Ours: "ours"}, {Case: "a", Request: "r", At: "x", Ours: "new"}, {Case: "b", Request: "r", At: "x", Ours: "ours"}}, list, used)
	if len(left) != 2 || used[0] != 1 || used[1] != 0 {
		t.Errorf("left %v, used %v", left, used)
	}
	for _, test := range []struct {
		reached map[string][]string
		want    int
	}{{nil, 1}, {map[string][]string{"a": {"r"}}, 1}, {map[string][]string{"a": {"other"}}, 0}} {
		if stale := Stale(list, used, test.reached); len(stale) != test.want {
			t.Errorf("reached %v: %v is stale", test.reached, stale)
		}
	}
}

// partly is a fake without one operation.
type partly struct {
	fake
	without string
}

func (p partly) Built(operation string) bool { return operation != p.without }

// chat is a small server with messages and queues. extra is an event that
// everyone gets once, and lost keeps marks from arriving.
type chat struct {
	mu     sync.Mutex
	queues map[string][]string
	next   int
	sent   int
	extra  string
	lost   bool
	// late hides what a person's first queue has, the first time it's read.
	late bool
}

func (s *chat) answer(r *http.Request) (int, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch r.URL.Path {
	case "/api/v1/register":
		s.next++
		id := fmt.Sprintf("1:%d", s.next)
		s.queues[id] = []string{}
		return 200, fmt.Sprintf(`{"queue_id": %q, "last_event_id": -1}`, id)
	case "/api/v1/messages":
		for id := range s.queues {
			if s.extra != "" {
				s.queues[id] = append(s.queues[id], s.extra)
			}
			if !s.lost {
				s.queues[id] = append(s.queues[id], fmt.Sprintf(`"type": "message", "message": {"content": %q}`, r.FormValue("content")))
			}
		}
		s.extra = ""
		s.sent++
		return 200, fmt.Sprintf(`{"id": %d}`, s.sent)
	}
	if s.late && r.FormValue("queue_id") == "1:1" {
		s.late = false
		return 200, `{"events": []}`
	}
	out := []string{}
	for i, event := range s.queues[r.FormValue("queue_id")] {
		if fmt.Sprint(i) > r.FormValue("last_event_id") {
			out = append(out, fmt.Sprintf(`{"id": %d, %s}`, i, event))
		}
	}
	return 200, `{"events": [` + strings.Join(out, ",") + `]}`
}

func TestEvents(t *testing.T) {
	c := Case{Area: "tool", Name: "events", Waits: []string{"register-queue", "send-message", "get-events"}, Run: func(r *Run) {
		q := r.Queue("Noam", "message")
		for range 2 {
			r.Settle()
			q.Read()
		}
	}}
	do := func(s *chat) Result {
		t.Helper()
		s.queues = map[string][]string{}
		r, err := Do(t.Context(), fake{built: true, answer: s.answer}, c)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	quiet, loud := do(&chat{}), do(&chat{extra: `"type": "surprise"`})
	if got := text(quiet.Steps[1].Body); got != `{"events":[]}` {
		t.Errorf("a queue without events has %s", got)
	}
	if len(Compare(c, quiet, loud)) == 0 || len(Compare(c, loud, quiet)) == 0 {
		t.Error("an event too many, or one missing, isn't found")
	}
	if d := Compare(c, loud, do(&chat{extra: `"type": "surprise"`, late: true})); len(d) != 0 {
		t.Errorf("a queue that is late changes the answer: %v", d)
	}
	// It ends in the same way while only some of the operations are built.
	for _, operation := range []string{"register-queue", "get-events"} {
		s := &chat{queues: map[string][]string{}}
		r, err := Do(t.Context(), partly{fake{answer: func(r *http.Request) (int, string) {
			if strings.HasSuffix(r.URL.Path, map[string]string{"register-queue": "/register", "get-events": "/events"}[operation]) {
				return 404, `{"code": "NOT_SUPPORTED"}`
			}
			return s.answer(r)
		}}, operation}, c)
		if err != nil || r.Waiting != operation {
			t.Errorf("without %s: %q, %v", operation, r.Waiting, err)
		}
	}
	old := settleFor
	settleFor = 200 * time.Millisecond
	defer func() { settleFor = old }()
	s := &chat{lost: true, queues: map[string][]string{}}
	if _, err := Do(t.Context(), fake{built: true, answer: s.answer}, c); err == nil {
		t.Error("a mark that never comes is accepted")
	}
}

// Every saved answer has a case, names are used once, and what a case waits for exists.
func TestCases(t *testing.T) {
	ids := map[string]bool{}
	for _, c := range Cases {
		if ids[c.ID()] || c.Shows == "" || len(c.From) == 0 || c.Run == nil {
			t.Errorf("%s is there twice, or something is missing", c.ID())
		}
		ids[c.ID()] = true
	}
	areas, err := os.ReadDir("answers")
	if err != nil {
		t.Fatal(err)
	}
	for _, area := range areas {
		files, err := os.ReadDir("answers/" + area.Name())
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if id := area.Name() + "/" + strings.TrimSuffix(f.Name(), ".json"); !ids[id] {
				t.Errorf("answers/%s.json has no case", id)
			}
		}
	}
}

func TestPage(t *testing.T) {
	page, err := Page("../..")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile("../../docs/compat/parity.md")
	if err != nil || !bytes.Equal(page, saved) {
		t.Errorf("docs/compat/parity.md is out of date (%v). Run go generate ./test/parity.", err)
	}
}
