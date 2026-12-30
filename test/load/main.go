// Command load keeps many people online at one or more Whisperwell servers, sends
// messages at a steady rate, and checks that everyone got each event once. It fills the
// database with made-up people, so give it an empty one that only it uses.
//
//	go run ./test/load -database postgres://… -people 5000 -for 10m http://127.0.0.1:8080 …
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	key     = "whisperwell_loadloadloadloadloadloadloadloadloadloadloadloadload"
	general = "general"
)

var (
	database = flag.String("database", "", "address of the database that the servers use")
	people   = flag.Int("people", 5000, "how many people are online")
	places   = flag.Int("channels", 50, "how many channels, with 10 to 500 people each")
	rate     = flag.Float64("rate", 20, "messages a second to these channels")
	every    = flag.Duration("everyone", 5*time.Second, "how often a message goes to everyone")
	duration = flag.Duration("for", time.Minute, "how long")
	settle   = flag.Duration("settle", 15*time.Second, "how long the last events may take")
)

func main() {
	log.SetFlags(log.Ltime)
	flag.Parse()
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

type answer struct {
	Msg    string `json:"msg"`
	Queue  string `json:"queue_id"`
	Last   int64  `json:"last_event_id"`
	Events []struct {
		ID      int64  `json:"id"`
		Type    string `json:"type"`
		Message struct {
			ID      int64  `json:"id"`
			Content string `json:"content"`
		} `json:"message"`
	} `json:"events"`
}

var client = &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 20000, MaxConnsPerHost: 0}}

func ask(ctx context.Context, server string, person int, method, path string, values url.Values, into *answer) error {
	address, body := server+"/api/v1"+path, values.Encode()
	if method == http.MethodGet {
		address, body = address+"?"+body, ""
	}
	req, err := http.NewRequestWithContext(ctx, method, address, strings.NewReader(body))
	if err != nil {
		return err
	}
	req.SetBasicAuth(fmt.Sprintf("load%d@example.com", person), key+fmt.Sprint(person))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, into); err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		return refused(fmt.Sprintf("%s %s: %d %s", method, path, res.StatusCode, into.Msg))
	}
	return nil
}

// refused is an answer that isn't what was asked for, unlike no answer at all.
type refused string

func (r refused) Error() string { return string(r) }

// one is somebody who is online.
type one struct {
	started  int64 // the place in the log where the queue began
	got      []int64
	latency  []time.Duration
	again    int // events that came twice or out of order
	problems []string
}

func run() error {
	servers := flag.Args()
	if len(servers) == 0 || *database == "" {
		return errors.New("name the database and at least one server")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	db, err := pgxpool.New(ctx, *database)
	if err != nil {
		return err
	}
	defer db.Close()
	channels, err := prepare(ctx, db)
	if err != nil {
		return err
	}
	log.Printf("%d people, %d channels", *people, len(channels))

	online, leave := context.WithCancel(ctx)
	defer leave()
	all := make([]*one, *people)
	var registered atomic.Int64
	var working sync.WaitGroup
	began := time.Now()
	for i := range all {
		all[i] = &one{}
		working.Go(func() { all[i].stay(online, servers, i, &registered) })
	}
	for registered.Load() < int64(*people) && ctx.Err() == nil {
		if time.Since(began) > 5*time.Minute {
			return fmt.Errorf("only %d people could register", registered.Load())
		}
		time.Sleep(50 * time.Millisecond)
	}
	log.Printf("everyone is online after %s", time.Since(began).Round(time.Millisecond))

	var sending sync.WaitGroup
	var sent, failed atomic.Int64
	send := func(to string) {
		sending.Go(func() {
			values := url.Values{"type": {"channel"}, "to": {to}, "topic": {"Load"}, "content": {strconv.FormatInt(time.Now().UnixNano(), 10)}}
			for try := range 5 {
				if err := ask(ctx, servers[(int(sent.Load())+try)%len(servers)], 0, http.MethodPost, "/messages", values, &answer{}); err == nil {
					sent.Add(1)
					return
				}
			}
			failed.Add(1)
		})
	}
	steady, everyone, end := time.NewTicker(time.Duration(float64(time.Second) / *rate)), time.NewTicker(*every), time.After(*duration)
	for going := true; going; {
		select {
		case <-steady.C:
			send(channels[rand.IntN(len(channels))])
		case <-everyone.C:
			send(general)
		case <-end:
			going = false
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	sending.Wait()
	time.Sleep(*settle)
	leave()
	working.Wait()
	log.Printf("%d messages sent, %d not", sent.Load(), failed.Load())
	if failed.Load() > 0 {
		return errors.New("not all messages could be sent")
	}
	return check(ctx, db, all)
}

// prepare adds the people, and channels with fewer and fewer of them.
func prepare(ctx context.Context, db *pgxpool.Pool) (names []string, err error) {
	for _, sql := range []string{
		// The first one sends everything.
		`INSERT INTO users (email, password_hash, display_name, role) SELECT 'load' || n || '@example.com', '', 'Person ' || n, 400 FROM generate_series(0, $1::int - 1) n`,
		`INSERT INTO api_tokens (user_id, name, token_hash) SELECT user_id, 'load', sha256(convert_to('` + key + `' || substring(email::text from 'load(\d+)@'), 'UTF8')) FROM users WHERE $1 > 0 AND email::text LIKE 'load%'`,
		`SELECT join_channels(ARRAY(SELECT user_id FROM users WHERE email::text LIKE 'load%'), ARRAY[channel_id], array_fill('#76ce90'::text, ARRAY[$1::int])) FROM channels WHERE name = 'general'`,
	} {
		if _, err := db.Exec(ctx, sql, *people); err != nil {
			return nil, fmt.Errorf("%s: %w", sql, err)
		}
	}
	for n := range *places {
		name := fmt.Sprintf("load %d", n)
		size := min(*people, max(10, 500/(n+1)))
		_, err := db.Exec(ctx, `WITH new AS (INSERT INTO channels OVERRIDING SYSTEM VALUE SELECT (jsonb_populate_record(c, jsonb_build_object('name', $1::text, 'is_default', false,
				'channel_id', (SELECT max(channel_id) + 1 FROM channels)))).* FROM channels c WHERE name = 'general' RETURNING channel_id)
			SELECT channel_id FROM new`, name)
		if err != nil {
			return nil, err
		}
		_, err = db.Exec(ctx, `SELECT join_channels(p.ids, ARRAY[c.channel_id], array_fill('#76ce90'::text, ARRAY[cardinality(p.ids)])) FROM channels c,
				(SELECT array_agg(user_id) AS ids FROM (SELECT user_id FROM users WHERE email::text LIKE 'load%' ORDER BY email::text <> 'load0@example.com', random() LIMIT $2) x) p WHERE c.name = $1`, name, size)
		if err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	_, err = db.Exec(ctx, "ANALYZE")
	return names, err
}

// stay registers and then waits for events again and again, also when a server is gone.
func (o *one) stay(ctx context.Context, servers []string, person int, registered *atomic.Int64) {
	var queue answer
	turn := person
	for {
		err := ask(ctx, servers[turn%len(servers)], person, http.MethodPost, "/register", url.Values{"event_types": {`["message"]`}}, &queue)
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			return
		}
		turn++
		time.Sleep(time.Duration(rand.IntN(1000)) * time.Millisecond)
	}
	o.started = queue.Last >> 16
	registered.Add(1)
	last := queue.Last
	for ctx.Err() == nil {
		var next answer
		err := ask(ctx, servers[turn%len(servers)], person, http.MethodGet, "/events", url.Values{"queue_id": {queue.Queue}, "last_event_id": {fmt.Sprint(last)}}, &next)
		var no refused
		switch {
		case ctx.Err() != nil:
			return
		case errors.As(err, &no):
			o.problems = append(o.problems, no.Error())
			if len(o.problems) > 10 {
				return
			}
			fallthrough
		case err != nil:
			turn++
			time.Sleep(time.Duration(rand.IntN(200)) * time.Millisecond)
			continue
		}
		now := time.Now()
		for _, e := range next.Events {
			if e.ID <= last {
				o.again++
			}
			last = e.ID
			if e.Type == "message" {
				o.got = append(o.got, e.Message.ID)
				if at, err := strconv.ParseInt(e.Message.Content, 10, 64); err == nil {
					o.latency = append(o.latency, now.Sub(time.Unix(0, at)))
				}
			}
		}
	}
}

// check compares what people got with who should have got what, by the database.
func check(ctx context.Context, db *pgxpool.Pool, all []*one) error {
	var missing, extra, again, refusals, events int
	var latency []time.Duration
	var forgotten int
	if err := db.QueryRow(ctx, "SELECT count(*) FROM (SELECT FROM messages m LEFT JOIN events e USING (message_id) GROUP BY m.message_id HAVING count(e.place) <> 1) x").Scan(&forgotten); err != nil {
		return err
	}
	if forgotten > 0 {
		return fmt.Errorf("%d messages don't have one event with a place", forgotten)
	}
	for i, o := range all {
		rows, err := db.Query(ctx, `SELECT e.message_id FROM events e JOIN messages m USING (message_id) JOIN subscriptions s USING (channel_id) JOIN users u USING (user_id)
			WHERE e.place > $1 AND u.email = $2`, o.started, fmt.Sprintf("load%d@example.com", i))
		if err != nil {
			return err
		}
		wanted := map[int64]bool{}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return err
			}
			wanted[id] = true
		}
		if rows.Err() != nil {
			return rows.Err()
		}
		for _, id := range o.got {
			if !wanted[id] {
				extra++ // or a second time
			}
			delete(wanted, id)
		}
		missing += len(wanted)
		again += o.again
		refusals += len(o.problems)
		if len(o.problems) > 0 && refusals == len(o.problems) {
			log.Printf("for example: %s", o.problems[0])
		}
		events += len(o.got)
		latency = append(latency, o.latency...)
	}
	log.Printf("%d events arrived: %d missing, %d twice or not theirs, %d out of order, %d requests refused", events, missing, extra, again, refusals)
	if len(latency) > 0 {
		slices.Sort(latency)
		at := func(part float64) time.Duration {
			return latency[int(part*float64(len(latency)-1))].Round(time.Millisecond)
		}
		log.Printf("from sending to arriving: half within %s, 99 of 100 within %s, 999 of 1000 within %s, the last after %s", at(0.5), at(0.99), at(0.999), at(1))
	}
	if missing+extra+again+refusals > 0 || events == 0 {
		return errors.New("not everyone got everything once")
	}
	return nil
}
