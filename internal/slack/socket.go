package slack

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/auth"
)

const (
	socketAddress = "/slack/socket/"
	appPrefix     = "xapp-"
	mostSockets   = 10 // of one program at this server
	pingEvery     = 10 * time.Second
)

func init() {
	methods["apps.connections.open"] = func(c *call) (answer, error) {
		if !strings.HasPrefix(c.key, appPrefix) {
			return nil, fail("not_allowed_token_type")
		}
		ticket := rand.Text() + rand.Text()
		hash := sha256.Sum256([]byte(ticket))
		ctx := c.r.Context()
		if _, err := c.DB.Exec(ctx, "DELETE FROM slack_tickets WHERE made_at < clock_timestamp() - interval '1 minute'"); err != nil {
			return nil, err
		}
		key := sha256.Sum256([]byte(c.key))
		tag, err := c.DB.Exec(ctx, "INSERT INTO slack_tickets (ticket_hash, bot_id, key_hash) SELECT $1, user_id, key_hash FROM slack_apps WHERE key_hash = $2 AND address IS NULL", hash[:], key[:])
		if err != nil {
			return nil, err
		}
		if tag.RowsAffected() == 0 {
			return nil, fail("invalid_auth") // it was changed just now
		}
		// http becomes ws, and https becomes wss.
		return answer{"url": "ws" + strings.TrimPrefix(c.site(), "http") + socketAddress + ticket}, nil
	}
}

func newAppKey() (key string, hash []byte) {
	key = appPrefix + rand.Text() + rand.Text()
	sum := sha256.Sum256([]byte(key))
	return key, sum[:]
}

// appByKey finds the bot whose program may open connections with this key.
func (s *Service) appByKey(ctx context.Context, key string) (auth.User, bool, error) {
	hash := sha256.Sum256([]byte(key))
	rows, err := s.DB.Query(ctx, "SELECT "+auth.Columns+" FROM users u JOIN slack_apps a USING (user_id) WHERE a.key_hash = $1 AND a.address IS NULL AND u.active", hash[:])
	if err != nil {
		return auth.User{}, false, err
	}
	bot, err := pgx.CollectExactlyOneRow(rows, auth.ScanUser)
	if errors.Is(err, pgx.ErrNoRows) {
		return auth.User{}, false, nil
	}
	return bot, err == nil, err
}

// enter counts the connections of a program, and refuses one too many or while the server stops.
func (s *Service) enter(bot int64) (count int, stop <-chan struct{}, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stop == nil {
		s.stop = make(chan struct{})
	}
	if s.stopped || s.sockets[bot] >= mostSockets {
		return 0, nil, false
	}
	if s.sockets == nil {
		s.sockets = map[int64]int{}
	}
	s.sockets[bot]++
	s.open.Add(1)
	return s.sockets[bot], s.stop, true
}

func (s *Service) leave(bot int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sockets[bot]--; s.sockets[bot] == 0 {
		delete(s.sockets, bot)
	}
	s.open.Done()
}

// closeSockets tells programs to connect again, which leads to a server that runs.
func (s *Service) closeSockets() {
	s.mu.Lock()
	if s.stop == nil {
		s.stop = make(chan struct{})
	}
	if !s.stopped {
		s.stopped = true
		close(s.stop)
	}
	s.mu.Unlock()
	s.open.Wait()
}

func (s *Service) socket(w http.ResponseWriter, r *http.Request) {
	hash := sha256.Sum256([]byte(r.PathValue("ticket")))
	var bot int64
	var key []byte
	err := s.DB.QueryRow(r.Context(), `DELETE FROM slack_tickets t USING slack_apps a WHERE ticket_hash = $1 AND made_at > clock_timestamp() - interval '1 minute' AND a.user_id = t.bot_id
			AND a.key_hash = t.key_hash AND a.address IS NULL
		RETURNING t.bot_id, a.key_hash`, hash[:]).Scan(&bot, &key)
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "This address doesn't work, or not any more.", http.StatusNotFound)
		return
	}
	if err != nil {
		slog.Error("a program for Slack couldn't connect", "error", err)
		http.Error(w, "Something went wrong on the server.", http.StatusInternalServerError)
		return
	}
	count, stop, ok := s.enter(bot)
	if !ok {
		http.Error(w, "This program has too many connections.", http.StatusTooManyRequests)
		return
	}
	defer s.leave(bot)
	// The address is the proof, so it doesn't matter which page opens it.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return // it has answered
	}
	defer func() { _ = conn.CloseNow() }()
	conn.SetReadLimit(1 << 20)
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	defer cancel()

	// One goroutine reads, as pings need that too.
	confirmed := make(chan int64, 16)
	var sent sync.Map // the events that went over this connection: only those can be confirmed here
	go func() {
		defer cancel()
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var in struct {
				Envelope string `json:"envelope_id"`
			}
			if json.Unmarshal(data, &in) != nil {
				continue
			}
			id, err := strconv.ParseInt(strings.TrimPrefix(in.Envelope, "event-"), 10, 64)
			if err != nil {
				continue
			}
			if _, ok := sent.LoadAndDelete(id); !ok {
				continue
			}
			// Also one that comes late.
			if _, err := s.DB.Exec(ctx, "DELETE FROM slack_events WHERE event_id = $1 AND bot_id = $2", id, bot); err != nil && ctx.Err() == nil {
				slog.Error("an event for a program for Slack wasn't confirmed", "error", err)
			}
			select {
			case confirmed <- id:
			default: // nobody waits for so many
			}
		}
	}()
	say := func(what answer) error {
		data, err := json.Marshal(what)
		if err != nil {
			return err
		}
		short, done := context.WithTimeout(ctx, 10*time.Second)
		defer done()
		return conn.Write(short, websocket.MessageText, data)
	}
	goodbye := func(reason string) {
		if say(answer{"type": "disconnect", "reason": reason, "debug_info": answer{"host": "whisperwell"}}) == nil {
			_ = conn.Close(websocket.StatusNormalClosure, reason)
		}
	}
	if say(answer{"type": "hello", "num_connections": count, "connection_info": answer{"app_id": ID(App, bot)}, "debug_info": answer{"host": "whisperwell"}}) != nil {
		return
	}

	look := time.NewTicker(250 * time.Millisecond)
	defer look.Stop()
	pinged := time.Now()
	for {
		// The key ends this connection, and so does a web address.
		var valid bool
		if err := s.DB.QueryRow(ctx, "SELECT EXISTS (SELECT FROM slack_apps a JOIN users u USING (user_id) WHERE a.user_id = $1 AND a.key_hash = $2 AND a.address IS NULL AND u.active)", bot, key).Scan(&valid); err == nil && !valid {
			goodbye("link_disabled")
			return
		}
		select {
		case <-stop:
			goodbye("refresh_requested")
			return
		default:
		}
		more, err := s.over(ctx, bot, key, say, &sent, confirmed)
		if err != nil && ctx.Err() == nil {
			slog.Error("a program for Slack wasn't told of an event", "error", err)
		}
		if time.Since(pinged) >= pingEvery {
			short, done := context.WithTimeout(ctx, pingEvery)
			err := conn.Ping(short)
			done()
			if err != nil {
				return // it's gone
			}
			pinged = time.Now()
		}
		if more && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-stop:
			goodbye("refresh_requested")
			return
		case <-look.C:
		}
	}
}

// over sends one event over a connection and waits until it's confirmed.
func (s *Service) over(ctx context.Context, bot int64, key []byte, say func(answer) error, sent *sync.Map, confirmed <-chan int64) (more bool, err error) {
	var e happened
	err = s.DB.QueryRow(ctx, `UPDATE slack_events SET taken_at = clock_timestamp(), tries = tries + 1 WHERE event_id = (
			SELECT event_id FROM slack_events WHERE bot_id = $1 AND `+ready+` ORDER BY next_at, event_id LIMIT 1 FOR UPDATE SKIP LOCKED)
			AND EXISTS (SELECT FROM slack_apps WHERE user_id = $1 AND key_hash = $2 AND address IS NULL)
		RETURNING event_id, bot_id, kind, channel_id, conversation_id, message_id, person, detail, happened_at, tries, reason`, bot, key).
		Scan(&e.id, &e.bot, &e.kind, &e.channel, &e.conversation, &e.message, &e.person, &e.detail, &e.at, &e.tries, &e.reason)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	body, err := s.envelope(ctx, e)
	if err != nil {
		return false, err
	}
	if body == nil {
		return true, s.told(ctx, e)
	}
	out := answer{"type": "events_api", "envelope_id": "event-" + num(e.id), "payload": json.RawMessage(body), "accepts_response_payload": false, "retry_attempt": e.tries - 1, "retry_reason": ""}
	if e.reason != nil && e.tries > 1 {
		out["retry_reason"] = *e.reason
	}
	for len(confirmed) > 0 { // late ones
		<-confirmed
	}
	sent.Store(e.id, true)
	why := "timeout"
	if say(out) != nil {
		why = "connection_failed"
	} else {
		late := time.NewTimer(patience)
		defer late.Stop()
	wait:
		for {
			select {
			case id := <-confirmed:
				if id == e.id {
					return true, nil
				}
			case <-ctx.Done():
				why = "connection_failed"
				break wait
			case <-late.C:
				break wait
			}
		}
	}
	if e.tries > len(pauses) {
		sent.Delete(e.id) // it was the last try
	}
	// The connection may have ended, and another one goes on.
	return ctx.Err() == nil, s.later(context.WithoutCancel(ctx), e, why)
}
