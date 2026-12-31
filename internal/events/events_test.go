package events_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/server"
	"github.com/occupysaas/whisperwell/internal/store/storetest"
)

func TestMain(m *testing.M) {
	events.Hurry()
	m.Run()
}

// node is one of the servers of a site.
type node struct {
	url  string
	stop func()
}

func serve(t *testing.T, db *pgxpool.Pool) *node {
	t.Helper()
	live := &events.Service{DB: db}
	handler, err := server.New(server.Config{App: fstest.MapFS{}, DB: db, Live: live})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	ended := make(chan struct{})
	go func() { live.Run(ctx); close(ended) }()
	srv := httptest.NewServer(handler)
	n := &node{url: srv.URL, stop: sync.OnceFunc(func() { cancel(); <-ended; srv.Close() })}
	t.Cleanup(n.stop)
	return n
}

// person is someone with a key.
type person struct {
	id         int64
	email, key string
}

func add(t *testing.T, db *pgxpool.Pool, name string, role auth.Role) person {
	t.Helper()
	p := person{email: name + "@example.com", key: "whisperwell_" + strings.Repeat(name, 20)}
	id, err := auth.AddUser(t.Context(), db, auth.User{Email: p.email, DisplayName: name, Role: role}, "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	p.id = id
	hash := sha256.Sum256([]byte(p.key))
	exec(t, db, "INSERT INTO api_tokens (user_id, name, token_hash) VALUES ($1, 'test', $2)", id, hash[:])
	return p
}

func exec(t *testing.T, db *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := db.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func ids(t *testing.T, db *pgxpool.Pool, sql string, args ...any) []int64 {
	t.Helper()
	rows, err := db.Query(t.Context(), sql, args...)
	if err != nil {
		t.Fatal(err)
	}
	all, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		t.Fatal(err)
	}
	return all
}

// channel makes a channel with these people. exec keeps the times of its people.
func channel(t *testing.T, db *pgxpool.Pool, name string, private, history bool, people ...person) int64 {
	t.Helper()
	id := ids(t, db, `INSERT INTO channels OVERRIDING SYSTEM VALUE SELECT (jsonb_populate_record(c, jsonb_build_object('name', $1::text, 'private', $2::boolean, 'shared_history', $3::boolean, 'is_default', false,
		'channel_id', (SELECT max(channel_id) + 1 FROM channels)))).* FROM channels c WHERE name = 'general' RETURNING channel_id`, name, private, history)[0]
	for _, p := range people {
		join(t, db, id, p)
	}
	return id
}

func join(t *testing.T, db *pgxpool.Pool, channel int64, p person) {
	t.Helper()
	exec(t, db, "SELECT join_channels(ARRAY[$1]::bigint[], ARRAY[$2]::bigint[], ARRAY['#76ce90'])", p.id, channel)
}

type reply struct {
	Status  int
	Msg     string   `json:"msg"`
	Code    string   `json:"code"`
	ID      int64    `json:"id"`
	Queue   string   `json:"queue_id"`
	Last    int64    `json:"last_event_id"`
	Newest  *int64   `json:"max_message_id"`
	Life    int64    `json:"idle_queue_timeout_secs"`
	Events  []one    `json:"events"`
	Ignored []string `json:"ignored_parameters_unsupported"`
}

type one struct {
	ID      int64    `json:"id"`
	Type    string   `json:"type"`
	Flags   []string `json:"flags"`
	Local   *string  `json:"local_message_id"`
	Message struct {
		ID      int64  `json:"id"`
		Content string `json:"content"`
		Subject string `json:"subject"`
	} `json:"message"`
}

// ask sends a request. It returns an error only if there was no answer.
func (p person) ask(ctx context.Context, n *node, method, path string, values ...string) (reply, error) {
	form := url.Values{}
	for i := 0; i < len(values); i += 2 {
		form.Set(values[i], values[i+1])
	}
	address, body := n.url+"/api/v1"+path, form.Encode()
	if method == "GET" {
		address, body = address+"?"+body, ""
	}
	req, err := http.NewRequestWithContext(ctx, method, address, strings.NewReader(body))
	if err != nil {
		return reply{}, err
	}
	req.SetBasicAuth(p.email, p.key)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return reply{}, err
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		return reply{}, err
	}
	r := reply{Status: res.StatusCode}
	if err := json.Unmarshal(data, &r); err != nil {
		return r, fmt.Errorf("%s %s: %d %.200s: %w", method, path, res.StatusCode, data, err)
	}
	return r, nil
}

func (p person) do(t *testing.T, n *node, method, path string, values ...string) reply {
	t.Helper()
	r, err := p.ask(t.Context(), n, method, path, values...)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (p person) register(t *testing.T, n *node, values ...string) reply {
	t.Helper()
	r := p.do(t, n, "POST", "/register", values...)
	if r.Status != 200 {
		t.Fatalf("register %v: %+v", values, r)
	}
	return r
}

func (p person) events(t *testing.T, n *node, queue string, last int64, more ...string) reply {
	t.Helper()
	return p.do(t, n, "GET", "/events", append([]string{"queue_id", queue, "last_event_id", fmt.Sprint(last)}, more...)...)
}

func (p person) say(t *testing.T, n *node, channel int64, topic, text string, more ...string) int64 {
	t.Helper()
	r := p.do(t, n, "POST", "/messages", append([]string{"type", "channel", "to", fmt.Sprint(channel), "topic", topic, "content", text}, more...)...)
	if r.Status != 200 {
		t.Fatalf("send: %+v", r)
	}
	return r.ID
}

// until reads a queue until it has the message, and returns the numbers of all
// messages up to there. The last event is in last.
func (p person) until(t *testing.T, n *node, queue string, last *int64, message int64) (found []int64) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); {
		r := p.events(t, n, queue, *last)
		if r.Status != 200 {
			t.Fatalf("events: %+v", r)
		}
		for _, e := range r.Events {
			if e.ID <= *last {
				t.Fatalf("event %d came after %d", e.ID, *last)
			}
			*last = e.ID
			if e.Type == "message" {
				found = append(found, e.Message.ID)
			}
		}
		if slices.Contains(found, message) {
			return found
		}
	}
	t.Fatalf("message %d never came, only %v", message, found)
	return nil
}

func equal[T any](t *testing.T, what string, got, want T) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("%s: %v, want %v", what, got, want)
	}
}

// Many write while queues are read on two servers, one of which is replaced again and
// again, and heartbeats come at any moment. Memory has only 20 events. Everyone still
// gets everything once, in order, and what was sent before they registered isn't in it.
func TestEverythingOnce(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	owner := add(t, db, "ada", auth.Owner)
	people := []person{owner}
	for i := range 5 {
		people = append(people, add(t, db, fmt.Sprintf("person%d", i), auth.Member))
	}
	big := channel(t, db, "Big", false, true, people...)
	small := channel(t, db, "Small", true, false, people[:3]...)
	nodes := []*node{serve(t, db), serve(t, db)}
	var mu sync.RWMutex
	at := func(i int) *node {
		mu.RLock()
		defer mu.RUnlock()
		return nodes[i%len(nodes)]
	}

	var writers, readers sync.WaitGroup
	const each = 60
	for i := range 4 {
		writers.Go(func() {
			for n := range each {
				to := big
				if n%3 == 0 {
					to = small
				}
				if r, err := people[i%3].ask(t.Context(), at(0), "POST", "/messages", "type", "channel", "to", fmt.Sprint(to), "topic", "T", "content", "Hello"); err != nil || r.Status != 200 {
					t.Errorf("send: %+v, %v", r, err)
				}
				time.Sleep(time.Duration(rand.IntN(8)) * time.Millisecond)
			}
		})
	}
	done := make(chan int64)
	for i, p := range people {
		for part := range 3 {
			readers.Go(func() {
				time.Sleep(time.Duration(part*100+rand.IntN(100)) * time.Millisecond)
				q := p.register(t, at(0), "event_types", `["message"]`)
				last, got, seen := q.Last, []int64{}, int64(0)
				for turn := i; seen == 0 || !slices.Contains(got, seen); turn++ {
					select {
					case seen = <-done:
					default:
					}
					r, err := p.ask(t.Context(), at(turn), "GET", "/events", "queue_id", q.Queue, "last_event_id", fmt.Sprint(last))
					if err != nil {
						continue // that server has just stopped
					}
					if r.Status != 200 {
						t.Errorf("events: %+v", r)
						return
					}
					for _, e := range r.Events {
						if e.ID <= last {
							t.Errorf("event %d came after %d", e.ID, last)
						}
						last = e.ID
						if e.Type == "message" {
							got = append(got, e.Message.ID)
						}
					}
				}
				// In a channel, messages come in the order of their numbers. So what was there
				// at the start is up to the newest one, if all are in one channel.
				if i >= 3 {
					equal(t, "messages of someone in one channel", got, ids(t, db, "SELECT message_id FROM messages WHERE channel_id = $1 AND message_id > $2 ORDER BY message_id", big, *q.Newest))
				}
				// Events that had no place yet when they registered are in the state.
				equal(t, "messages", got, ids(t, db, `SELECT e.message_id FROM events e JOIN messages m USING (message_id)
					WHERE e.place > $1 AND (m.channel_id = $2 OR m.channel_id = $3 AND $4) AND e.place <= (SELECT place FROM events WHERE message_id = $6)
						AND e.row_id <> ALL ((SELECT known FROM event_queues WHERE name = $5)::bigint[]) ORDER BY e.place`,
					q.Last/events.Steps, big, small, i < 3, q.Queue, got[len(got)-1]))
			})
		}
	}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		for range 4 {
			time.Sleep(200 * time.Millisecond)
			fresh := serve(t, db)
			mu.Lock()
			old := nodes[1]
			nodes[1] = fresh
			mu.Unlock()
			old.stop()
		}
	}()
	writers.Wait()
	<-stopped
	final := owner.say(t, at(0), big, "T", "The last")
	for range len(people) * 3 {
		select {
		case done <- final:
		case <-time.After(20 * time.Second):
			t.Error("a queue doesn't get the last message")
		}
	}
	readers.Wait()
}

func TestAnswers(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	ada, mei := add(t, db, "ada", auth.Owner), add(t, db, "mei", auth.Member)
	tea := channel(t, db, "Tea", false, true, ada, mei)
	n := serve(t, db)
	q := mei.register(t, n)
	equal(t, "newest message of someone without any", *q.Newest, -1)
	equal(t, "lifetime", q.Life, 600)
	equal(t, "mobile", mei.register(t, n, "idle_queue_timeout", `"mobile"`).Life, 12*3600)
	equal(t, "a month", mei.register(t, n, "idle_queue_timeout", "2592000").Life, 7*24*3600)
	equal(t, "no time", mei.do(t, n, "POST", "/register", "idle_queue_timeout", "0").Status, 400)

	refused := func(who person, code, message string, values ...string) {
		t.Helper()
		r := who.do(t, n, "GET", "/events", values...)
		if r.Status != 400 || r.Code != code || r.Msg != message {
			t.Errorf("%v: %+v, want %s %s", values, r, code, message)
		}
	}
	refused(mei, "REQUEST_VARIABLE_MISSING", "Missing 'queue_id' argument")
	refused(mei, "BAD_REQUEST", "Missing 'last_event_id' argument", "queue_id", q.Queue)
	refused(mei, "BAD_EVENT_QUEUE_ID", "Bad event queue ID: none", "queue_id", "none", "last_event_id", "-1")
	refused(ada, "BAD_EVENT_QUEUE_ID", "Bad event queue ID: "+q.Queue, "queue_id", q.Queue, "last_event_id", "-1")
	far := q.Last + 100*events.Steps
	refused(mei, "BAD_REQUEST", fmt.Sprintf("Event %d was not in this queue", far), "queue_id", q.Queue, "last_event_id", fmt.Sprint(far))

	equal(t, "nothing yet", len(mei.events(t, n, q.Queue, -1, "dont_block", "true").Events), 0)
	first := mei.events(t, n, q.Queue, -1)
	equal(t, "a heartbeat", first.Events[0].Type, "heartbeat")
	second := mei.events(t, n, q.Queue, first.Events[0].ID)
	equal(t, "the next one is later", second.Events[0].ID, first.Events[0].ID+1)
	last := second.Events[0].ID
	m := ada.say(t, n, tea, "Lunch", "Hello **you**")
	equal(t, "after a heartbeat", mei.until(t, n, q.Queue, &last, m), []int64{m})
	equal(t, "the same again", mei.events(t, n, q.Queue, second.Events[0].ID, "dont_block", "true").Events[0].Message.ID, m)
	equal(t, "nothing after it", len(mei.events(t, n, q.Queue, last, "dont_block", "true").Events), 0)
	refused(mei, "BAD_REQUEST", fmt.Sprintf("An event newer than %d has already been pruned!", q.Last-1), "queue_id", q.Queue, "last_event_id", fmt.Sprint(q.Last-1))
	refused(mei, "BAD_REQUEST", "An event newer than -1 has already been pruned!", "queue_id", q.Queue, "last_event_id", "-1")

	// Another request for the same queue ends the one that waits.
	waiting := make(chan reply)
	go func() {
		r, _ := mei.ask(t.Context(), n, "GET", "/events", "queue_id", q.Queue, "last_event_id", fmt.Sprint(last))
		waiting <- r
	}()
	time.Sleep(150 * time.Millisecond)
	mei.events(t, n, q.Queue, last, "dont_block", "true")
	if r := <-waiting; r.Status != 200 || len(r.Events) != 0 {
		t.Errorf("the older request: %+v", r)
	}
	// And whoever deletes the queue does too.
	go func() {
		r, _ := mei.ask(t.Context(), n, "GET", "/events", "queue_id", q.Queue, "last_event_id", fmt.Sprint(last))
		waiting <- r
	}()
	time.Sleep(150 * time.Millisecond)
	equal(t, "someone else deletes it", ada.do(t, n, "DELETE", "/events", "queue_id", q.Queue).Code, "BAD_EVENT_QUEUE_ID")
	equal(t, "delete", mei.do(t, n, "DELETE", "/events", "queue_id", q.Queue).Status, 200)
	if r := <-waiting; r.Code != "BAD_EVENT_QUEUE_ID" {
		t.Errorf("the request for a deleted queue: %+v", r)
	}
}

func TestWhatPrograms(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	ada, mei, gus := add(t, db, "ada", auth.Owner), add(t, db, "mei", auth.Member), add(t, db, "gus", auth.Guest)
	tea := channel(t, db, "Tea", false, true, ada, gus)
	secret := channel(t, db, "Secret", true, true, ada)
	n := serve(t, db)
	equal(t, "a guest wants all public channels", gus.do(t, n, "POST", "/register", "all_public_streams", "true").Msg, "User not authorized for this query")
	for narrow, msg := range map[string]string{
		`[["near","1"]]`: "Operator near not supported.", `[["is"]]`: "Invalid narrow[0]: Value error, element is not a string pair",
	} {
		equal(t, narrow, mei.do(t, n, "POST", "/register", "narrow", narrow).Msg, msg)
	}
	type program struct {
		who    person
		values []string
		want   string
	}
	programs := map[string]program{
		"Ada":                      {ada, nil, "tea resolved secret empty direct"},
		"Mei":                      {mei, nil, "direct"},
		"Mei, all public":          {mei, []string{"all_public_streams", "true"}, "tea resolved empty direct"},
		"Mei, a channel":           {mei, []string{"narrow", `[["stream","tea"]]`}, "tea resolved empty"},
		"Mei, a secret one":        {mei, []string{"narrow", `[["channel","Secret"]]`}, ""},
		"Gus, a public one":        {gus, []string{"narrow", `[["channel","Tea"]]`}, "tea resolved empty"},
		"Ada, a topic":             {ada, []string{"narrow", `[["channel","Tea"],["topic","LUNCH"]]`}, "tea"},
		"Ada, no topic":            {ada, []string{"narrow", `[["topic","general chat"]]`}, "empty"},
		"Ada, resolved":            {ada, []string{"narrow", `[["is","resolved"]]`}, "resolved"},
		"Ada, direct":              {ada, []string{"narrow", `[["is","private"]]`}, "direct"},
		"Ada, sent by Mei":         {ada, []string{"narrow", `[["sender","` + fmt.Sprintf("user%d@whisperwell.invalid", mei.id) + `"]]`}, "direct"},
		"Ada, other events":        {ada, []string{"event_types", `["realm_user"]`}, ""},
		"Ada, all types with none": {ada, []string{"event_types", `[]`}, ""},
		"Ada, copies":              {ada, []string{"client", "Test_Mirror"}, "tea resolved secret empty direct"},
		"Ada, the same copies":     {ada, []string{"client", "test_mirror"}, "tea resolved secret empty direct"},
	}
	queues := map[string]reply{}
	for name, p := range programs {
		queues[name] = p.who.register(t, n, p.values...)
	}
	names := map[int64]string{
		ada.say(t, n, tea, "Lunch", "a <b>", "queue_id", queues["Ada"].Queue, "local_id", "7.01"): "tea",
		ada.say(t, n, tea, "✔ Lunch", "b"):                                                        "resolved",
		ada.say(t, n, secret, "Plan", "c"):                                                        "secret",
		ada.say(t, n, tea, "", "d"):                                                               "empty",
	}
	names[mei.do(t, n, "POST", "/messages", "type", "direct", "to", fmt.Sprintf("[%d]", ada.id), "content", "e").ID] = "direct"
	ada.say(t, n, secret, "Plan", "copied", "client", "test_mirror")
	time.Sleep(300 * time.Millisecond)
	for name, p := range programs {
		got := []string{}
		for _, e := range p.who.events(t, n, queues[name].Queue, queues[name].Last, "dont_block", "true").Events {
			if e.Message.ID == 0 {
				continue // about topics that the sender follows now
			}
			if e.Message.Content == "copied" {
				if strings.Contains(name, "copies") {
					t.Errorf("%s gets a copy again", name)
				}
				continue
			}
			got = append(got, names[e.Message.ID])
			local := e.Local != nil && *e.Local == "7.01"
			equal(t, name+", local number of "+names[e.Message.ID], local, name == "Ada" && names[e.Message.ID] == "tea")
		}
		equal(t, name, strings.Join(got, " "), p.want)
	}
	q := ada.register(t, n, "event_types", `["message"]`)
	ada.say(t, n, tea, "Lunch", "a <b>")
	ada.say(t, n, tea, "", "d")
	settled(t, db)
	equal(t, "topic for old programs", ada.events(t, n, q.Queue, q.Last).Events[1].Message.Subject, "general chat")
	equal(t, "text", ada.events(t, n, q.Queue, q.Last).Events[0].Message.Content, "a <b>")
	fresh := ada.register(t, n, "apply_markdown", "true", "client_capabilities", `{"notification_settings_null":true,"empty_topic_name":true}`)
	m := ada.say(t, n, tea, "", "<b>")
	last := fresh.Last
	ada.until(t, n, fresh.Queue, &last, m)
	e := ada.events(t, n, fresh.Queue, fresh.Last).Events[0]
	equal(t, "HTML", e.Message.Content, "<p>&lt;b&gt;</p>")
	equal(t, "topic for new programs", e.Message.Subject, "")
}

// Rights count twice: when something happens, and when it's sent.
func TestRights(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	ada, mei, noam := add(t, db, "ada", auth.Owner), add(t, db, "mei", auth.Member), add(t, db, "noam", auth.Member)
	secret := channel(t, db, "Secret", true, true, ada, mei)
	closed := channel(t, db, "Closed", true, true, ada)
	n := serve(t, db)
	queues := map[int64]reply{}
	for _, p := range []person{mei, noam} {
		queues[p.id] = p.register(t, n, "all_public_streams", "true")
	}
	early := ada.say(t, n, secret, "T", "early")
	before := ada.say(t, n, closed, "T", "before it was public")
	time.Sleep(200 * time.Millisecond) // the server has read them
	exec(t, db, "UPDATE subscriptions SET active = false WHERE user_id = $1 AND channel_id = $2", mei.id, secret)
	join(t, db, secret, noam)
	exec(t, db, "UPDATE channels SET private = false WHERE channel_id = $1", closed)
	late := ada.say(t, n, secret, "T", "late")
	public := ada.say(t, n, closed, "T", "public now")
	for who, want := range map[person][]int64{mei: {public}, noam: {late, public}} {
		q := queues[who.id]
		last := q.Last
		equal(t, who.email, who.until(t, n, q.Queue, &last, public), want)
	}
	equal(t, "Noam may read what is no news", ids(t, db, "SELECT may_read($1, $2)", noam.id, []int64{early, before}), []int64{early, before})

	// A request that waits ends with the access that it came with.
	for what, end := range map[string]string{
		"the key":     "DELETE FROM api_tokens WHERE user_id = $1",
		"the account": "UPDATE users SET active = false WHERE user_id = $1",
	} {
		p := add(t, db, strings.ReplaceAll(what, " ", ""), auth.Member)
		q := p.register(t, n)
		waiting := make(chan reply)
		go func() {
			last := q.Last
			for {
				r, err := p.ask(t.Context(), n, "GET", "/events", "queue_id", q.Queue, "last_event_id", fmt.Sprint(last))
				if err != nil || r.Status != 200 || len(r.Events) != 1 || r.Events[0].Type != "heartbeat" {
					waiting <- r
					return
				}
				last = r.Events[0].ID // on a busy computer it can come first
			}
		}()
		time.Sleep(150 * time.Millisecond)
		exec(t, db, end, p.id)
		if r := <-waiting; r.Status != 401 {
			t.Errorf("after %s ended: %+v", what, r)
		}
	}
}

// What happens between two looks at the log is one batch, and rights that end and come
// back leave no trace in what is true now.
func TestRightsInBetween(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	ada, mei := add(t, db, "ada", auth.Owner), add(t, db, "mei", auth.Member)
	secret := channel(t, db, "Secret", true, true, ada, mei)
	open := channel(t, db, "Open", false, true, ada)
	n := serve(t, db)
	together := func(statements ...string) {
		t.Helper()
		tx, err := db.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, sql := range statements {
			sql = strings.NewReplacer("{mei}", fmt.Sprint(mei.id), "{ada}", fmt.Sprint(ada.id), "{secret}", fmt.Sprint(secret), "{open}", fmt.Sprint(open)).Replace(sql)
			if _, err := tx.Exec(t.Context(), sql); err != nil {
				t.Fatal(err)
			}
		}
		if err := tx.Commit(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	const say, sayOpen = "INSERT INTO messages (channel_id, sender_id, topic, content) VALUES ({secret}, {ada}, 'T', 'Hello')", "INSERT INTO messages (channel_id, sender_id, topic, content) VALUES ({open}, {ada}, 'T', 'Hello')"
	const leave, join = "UPDATE subscriptions SET active = false WHERE user_id = {mei} AND channel_id = {secret}", "UPDATE subscriptions SET active = true WHERE user_id = {mei} AND channel_id = {secret}"
	const hide, show = "UPDATE channels SET private = true WHERE channel_id = {open}", "UPDATE channels SET private = false, shared_history = true WHERE channel_id = {open}"

	for _, waits := range []bool{false, true} {
		q := mei.register(t, n, "all_public_streams", "true")
		answers := make(chan int, 1)
		read := func() {
			count, last := 0, q.Last
			for end := time.Now().Add(2500 * time.Millisecond); time.Now().Before(end) && count < 2; {
				r, _ := mei.ask(t.Context(), n, "GET", "/events", "queue_id", q.Queue, "last_event_id", fmt.Sprint(last))
				for _, e := range r.Events {
					last = e.ID
					if e.Type == "message" {
						count++
					}
				}
			}
			answers <- count
		}
		if waits {
			go read()
			time.Sleep(100 * time.Millisecond)
		}
		together(say, leave, sayOpen, hide)
		time.Sleep(150 * time.Millisecond) // the server has seen that they aren't for Mei
		together(join, show)
		if !waits {
			time.Sleep(150 * time.Millisecond)
			go read()
		}
		// Whoever waits is asked about at once, while Mei has no rights. A slow server may
		// do it after they came back.
		if got := <-answers; got != 2 && !(waits && got == 0) {
			t.Errorf("after the rights came back, waiting %v: %d messages", waits, got)
		}
	}

	q := mei.register(t, n)
	waiting := make(chan reply)
	go func() {
		r, _ := mei.ask(t.Context(), n, "GET", "/events", "queue_id", q.Queue, "last_event_id", fmt.Sprint(q.Last))
		waiting <- r
	}()
	time.Sleep(150 * time.Millisecond)
	together(say, "DELETE FROM api_tokens WHERE user_id = {mei}", say)
	r := <-waiting
	if r.Status == 200 && len(r.Events) == 1 && r.Events[0].Type == "heartbeat" {
		// On a slow computer it comes before the server knows. The next request hears it.
		r = mei.events(t, n, q.Queue, r.Events[0].ID)
	}
	if r.Status != 401 {
		t.Errorf("a key that ended between two messages: %+v", r)
	}
}

func TestLimits(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	ada, mei := add(t, db, "ada", auth.Owner), add(t, db, "mei", auth.Member)
	n := serve(t, db)
	equal(t, "a very long list", ada.do(t, n, "POST", "/register", "event_types", `["`+strings.Repeat("x", 10000)+`"]`).Status, 400)
	first, other := ada.register(t, n), mei.register(t, n)
	var all sync.WaitGroup
	for range 10 {
		all.Go(func() {
			for range 25 {
				if r, err := ada.ask(t.Context(), n, "POST", "/register", "event_types", "[]"); err != nil || r.Status != 200 {
					t.Errorf("register: %+v, %v", r, err)
				}
			}
		})
	}
	all.Wait()
	ada.register(t, n)
	equal(t, "queues", ids(t, db, "SELECT count(*) FROM event_queues WHERE user_id = $1", ada.id), []int64{200})
	equal(t, "the oldest", ada.events(t, n, first.Queue, first.Last).Code, "BAD_EVENT_QUEUE_ID")
	equal(t, "someone else's", mei.events(t, n, other.Queue, other.Last).Status, 200)

	// Nobody puts their own name for a message into someone else's queue.
	r := ada.do(t, n, "POST", "/messages", "type", "direct", "to", fmt.Sprintf("[%d]", mei.id), "content", "Hello", "queue_id", other.Queue, "local_id", "1")
	last := other.Last
	mei.until(t, n, other.Queue, &last, r.ID)
	for _, e := range mei.events(t, n, other.Queue, other.Last).Events {
		if e.Local != nil {
			t.Error("Mei gets Ada's name for a message")
		}
	}
}

// Queues live as long as they are used, and the log as long as a queue needs it.
func TestCleaning(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	ada := add(t, db, "ada", auth.Owner)
	tea := channel(t, db, "Tea", false, true, ada)
	n := serve(t, db)
	old, kept := ada.register(t, n), ada.register(t, n)
	first := ada.say(t, n, tea, "T", "1")
	last := kept.Last
	ada.until(t, n, kept.Queue, &last, first)
	clean := func(most int) {
		t.Helper()
		exec(t, db, "SELECT clean_events($1)", most)
	}
	left := func() int64 { return ids(t, db, "SELECT count(*) FROM events WHERE message_id = $1", first)[0] }
	clean(5000000)
	equal(t, "an event that is new", left(), 1)
	exec(t, db, "UPDATE events SET saved_at = saved_at - interval '1 hour'")
	clean(5000000)
	equal(t, "an event that a queue needs", left(), 1)
	exec(t, db, "UPDATE event_queues SET seen_at = seen_at - interval '13 minutes' WHERE name = $1", old.Queue)
	clean(5000000)
	equal(t, "a queue that nobody used", ada.events(t, n, old.Queue, old.Last).Code, "BAD_EVENT_QUEUE_ID")
	equal(t, "one that was used", ada.events(t, n, kept.Queue, last, "dont_block", "true").Status, 200)
	exec(t, db, "UPDATE event_queues SET place = $2 WHERE name = $1", kept.Queue, last/events.Steps)
	clean(5000000)
	equal(t, "an event that all have", left(), 0)
	second := ada.say(t, n, tea, "T", "2")
	equal(t, "go on after cleaning", ada.until(t, n, kept.Queue, &last, second), []int64{second})
	// More than may be kept.
	behind := ada.register(t, n)
	for range 30 { // more than memory has
		ada.say(t, n, tea, "T", "more")
	}
	time.Sleep(200 * time.Millisecond)
	clean(3)
	equal(t, "a queue whose events are gone", ada.events(t, n, behind.Queue, behind.Last).Code, "BAD_EVENT_QUEUE_ID")
}

// Those who wait and those who come back are asked about in two ways. After any changes
// both say the same, and nobody gets what they may not read.
func TestBothWaysAgree(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	people := []person{add(t, db, "ada", auth.Owner), add(t, db, "ines", auth.Administrator), add(t, db, "mei", auth.Member), add(t, db, "noam", auth.Member), add(t, db, "gus", auth.Guest)}
	channels := []int64{channel(t, db, "Public", false, true), channel(t, db, "Private", true, false), channel(t, db, "Shared", true, true)}
	exec(t, db, "INSERT INTO messages (conversation_id, sender_id, content) VALUES (conversation_of(ARRAY[$1, $2]::bigint[]), $1, 'Hello')", people[2].id, people[3].id)
	seed := rand.Uint64()
	random := rand.New(rand.NewPCG(seed, 0))
	for range 250 {
		c, p := channels[random.IntN(3)], people[random.IntN(5)]
		switch random.IntN(12) {
		case 0, 1:
			join(t, db, c, p)
		case 2:
			exec(t, db, "UPDATE subscriptions SET active = false WHERE user_id = $1 AND channel_id = $2", p.id, c)
		case 3:
			exec(t, db, "UPDATE channels SET private = NOT private, shared_history = true WHERE channel_id = $1", c)
		case 4:
			exec(t, db, "UPDATE channels SET shared_history = NOT shared_history WHERE channel_id = $1 AND private", c)
		case 5:
			if p != people[0] {
				exec(t, db, "UPDATE users SET active = NOT active WHERE user_id = $1", p.id)
			}
		default:
			exec(t, db, "INSERT INTO messages (channel_id, sender_id, topic, content) VALUES ($1, $2, 'T', 'Hello')", c, people[0].id)
		}
	}
	exec(t, db, "SELECT number_events()")
	wrong := func(what, sql string) {
		t.Helper()
		if n := ids(t, db, "SELECT count(*) FROM ("+sql+") x")[0]; n != 0 {
			t.Errorf("seed %d: %s, %d times", seed, what, n)
		}
	}
	waiting := "SELECT p, m.message_id FROM messages m CROSS JOIN LATERAL told(m.message_id) AS p"
	since := func(wide string) string {
		return "SELECT u.user_id, s.message_id FROM users u CROSS JOIN LATERAL told_since(u.user_id, 0, 1000, " + wide + ") s"
	}
	wrong("only those who wait get it", "("+waiting+") EXCEPT ("+since("false")+")")
	wrong("only those who come back get it", "("+since("false")+") EXCEPT ("+waiting+")")
	wrong("someone gets what they may not read", "("+since("true")+") EXCEPT (SELECT u.user_id, r FROM users u CROSS JOIN LATERAL may_read(u.user_id, ARRAY(SELECT message_id FROM messages)) r)")
	if ids(t, db, "SELECT count(*) FROM ("+waiting+") x")[0] == 0 {
		t.Error("nobody gets anything")
	}
}

func TestMentionQueue(t *testing.T) {
	db := storetest.New(t)
	a, b := add(t, db, "ada", auth.Owner), add(t, db, "mei", auth.Guest)
	c := channel(t, db, "Tea", false, true, a, b)
	n := serve(t, db)
	q := b.register(t, n, "narrow", `[["is","mentioned"]]`, "event_types", `["message"]`, "apply_markdown", "true")
	a.say(t, n, c, "Tea", "nothing")
	id := a.say(t, n, c, "Tea", "**hello** @**mei**")
	b.do(t, n, "POST", "/messages/flags", "messages", fmt.Sprintf("[%d]", id), "op", "add", "flag", "read")
	got := b.events(t, n, q.Queue, q.Last).Events
	if len(got) != 1 || got[0].Message.ID != id || !strings.Contains(got[0].Message.Content, "<strong>hello</strong>") || fmt.Sprint(got[0].Flags) != "[mentioned]" {
		t.Fatalf("%+v", got)
	}
}
