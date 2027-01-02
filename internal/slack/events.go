package slack

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/outbound"
)

const (
	senders       = 8
	sendersForOne = 4 // program, so that a slow one doesn't hold up the others
)

// pauses come before the second try and those after it, as at Slack.
var pauses = []time.Duration{time.Second, time.Minute, 5 * time.Minute}

// Run tells programs what happens, until ctx ends. Several servers can do it at once.
func (s *Service) Run(ctx context.Context) {
	var all sync.WaitGroup
	wake := make(chan struct{}, senders)
	again := func(every time.Duration, wake <-chan struct{}, do func(context.Context) error) {
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for {
			if err := do(ctx); err != nil && ctx.Err() == nil {
				slog.Error("a program for Slack wasn't told of an event", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			case <-wake:
			}
		}
	}
	all.Go(func() {
		// Without such programs, this is one short question.
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			some, err := s.Spread(ctx)
			if err != nil && ctx.Err() == nil {
				slog.Error("events for programs for Slack weren't read", "error", err)
			}
			for range senders {
				if !some {
					break
				}
				select {
				case wake <- struct{}{}:
				default:
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	})
	for range senders {
		all.Go(func() { again(time.Second, wake, s.Deliver) })
	}
	all.Go(func() { again(time.Minute, nil, s.clean) })
	<-ctx.Done()
	s.closeSockets()
	all.Wait()
}

// Spread notes what each program is to hear. some says whether there was anything.
func (s *Service) Spread(ctx context.Context) (some bool, err error) {
	for {
		var noted int
		if err := s.DB.QueryRow(ctx, "SELECT spread_slack_events()").Scan(&noted); err != nil || noted < 0 {
			return some, err
		}
		some = some || noted > 0
	}
}

// Deliver sends all that waits, one after the other.
func (s *Service) Deliver(ctx context.Context) error {
	for {
		if found, err := s.next(ctx); err != nil || !found {
			return err
		}
	}
}

// ready are events to send. What someone took a minute ago and didn't finish was lost with its server.
const ready = "happened_at > statement_timestamp() - interval '1 hour' AND next_at <= statement_timestamp() AND (taken_at IS NULL OR taken_at < statement_timestamp() - interval '1 minute')"

// happened is an event for one program.
type happened struct {
	id, bot                                int64
	kind                                   string
	channel, conversation, message, person *int64
	detail                                 []byte
	at                                     time.Time
	tries                                  int
	reason                                 *string
	address, secret                        string
	wanted                                 []string // what the program listens for now
}

func (s *Service) next(ctx context.Context) (bool, error) {
	var e happened
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var waiting bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM slack_apps a WHERE address IS NOT NULL AND EXISTS (SELECT FROM slack_events WHERE bot_id = a.user_id AND "+ready+"))").Scan(&waiting); err != nil {
			return err
		}
		if !waiting {
			return pgx.ErrNoRows
		}
		// One at a time, or two could both take the last free place of a program.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('slack event senders', 0))"); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `UPDATE slack_events e SET taken_at = clock_timestamp(), tries = tries + 1 FROM slack_apps a WHERE a.user_id = e.bot_id AND event_id = (
				SELECT event_id FROM slack_apps b CROSS JOIN LATERAL (
					SELECT event_id, next_at FROM slack_events WHERE bot_id = b.user_id AND `+ready+` ORDER BY next_at, event_id LIMIT 1) first
				WHERE b.address IS NOT NULL
					AND b.user_id NOT IN (SELECT bot_id FROM slack_events WHERE taken_at >= statement_timestamp() - interval '1 minute' GROUP BY bot_id HAVING count(*) >= $1)
				ORDER BY next_at, event_id LIMIT 1)
			RETURNING e.event_id, e.bot_id, e.kind, e.channel_id, e.conversation_id, e.message_id, e.person, e.detail, e.happened_at, e.tries, e.reason, a.address, a.secret`, sendersForOne).
			Scan(&e.id, &e.bot, &e.kind, &e.channel, &e.conversation, &e.message, &e.person, &e.detail, &e.at, &e.tries, &e.reason, &e.address, &e.secret)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, s.tell(ctx, e)
}

func (s *Service) tell(ctx context.Context, e happened) error {
	body, err := s.envelope(ctx, e)
	if err != nil {
		return err
	}
	if body == nil { // the program may not know it any more
		return s.told(ctx, e)
	}
	header := http.Header{}
	if e.tries > 1 {
		header.Set("X-Slack-Retry-Num", strconv.Itoa(e.tries-1))
		if e.reason != nil {
			header.Set("X-Slack-Retry-Reason", *e.reason)
		}
	}
	res, err := s.send(ctx, e.address, e.secret, body, header)
	if ctx.Err() != nil {
		return ctx.Err() // this server stops, and another tries again
	}
	var slow net.Error
	why := ""
	switch {
	case errors.As(err, &slow) && slow.Timeout():
		why = "http_timeout"
	case err != nil:
		why = "connection_failed"
	default:
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10)) // so that the connection is used again
		_ = res.Body.Close()
		if res.StatusCode/100 == 2 || res.Header.Get("X-Slack-No-Retry") == "1" {
			return s.told(ctx, e)
		}
		why = "http_error"
	}
	if errors.Is(err, outbound.ErrClosed) {
		s.warn(ctx, e.bot)
		return s.told(ctx, e)
	}
	return s.later(ctx, e, why)
}

// later tries an event again, if it wasn't tried often enough.
func (s *Service) later(ctx context.Context, e happened, why string) error {
	if e.tries > len(pauses) {
		s.warn(ctx, e.bot)
		return s.told(ctx, e)
	}
	_, err := s.DB.Exec(ctx, "UPDATE slack_events SET taken_at = NULL, reason = $3, next_at = clock_timestamp() + make_interval(secs => $4) WHERE event_id = $1 AND tries = $2",
		e.id, e.tries, why, pauses[e.tries-1].Seconds())
	return err
}

func (s *Service) told(ctx context.Context, e happened) error {
	_, err := s.DB.Exec(ctx, "DELETE FROM slack_events WHERE event_id = $1 AND tries = $2", e.id, e.tries)
	return err
}

// send makes one signed request.
func (s *Service) send(ctx context.Context, address, secret string, body []byte, header http.Header) (*http.Response, error) {
	if _, ok := s.Sites.Post(address); !ok {
		return nil, outbound.ErrClosed
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if header != nil {
		r.Header = header
	}
	now := strconv.FormatInt(time.Now().Unix(), 10)
	h := hmac.New(sha256.New, []byte(secret))
	_, _ = fmt.Fprintf(h, "v0:%s:%s", now, body)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("User-Agent", "WhisperwellSlackEvents/"+s.Version)
	r.Header.Set("X-Slack-Request-Timestamp", now)
	r.Header.Set("X-Slack-Signature", "v0="+hex.EncodeToString(h.Sum(nil)))
	s.once.Do(func() { s.client = s.Sites.Client(patience) })
	return s.client.Do(r)
}

// envelope is an event with what goes around it, or nil if the program may not know of it.
func (s *Service) envelope(ctx context.Context, e happened) ([]byte, error) {
	rows, err := s.DB.Query(ctx, "SELECT "+auth.Columns+" FROM users u WHERE u.user_id = $1 AND u.active", e.bot)
	if err != nil {
		return nil, err
	}
	bot, err := pgx.CollectExactlyOneRow(rows, auth.ScanUser)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	at, err := url.Parse(s.Site)
	if err != nil {
		return nil, err
	}
	r := (&http.Request{Method: http.MethodPost, URL: at, Host: at.Host, Header: http.Header{}, Body: http.NoBody}).WithContext(ctx)
	c := &call{Service: s, w: nowhere{}, r: r, user: bot, args: map[string]string{}}
	if err := s.DB.QueryRow(ctx, "SELECT events FROM slack_apps WHERE user_id = $1", bot.ID).Scan(&e.wanted); errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	event, err := c.event(e)
	var gone failure
	if errors.As(err, &gone) && gone.name != "internal_error" {
		return nil, nil
	}
	if err != nil || event == nil {
		return nil, err
	}
	return json.Marshal(answer{"team_id": teamID, "api_app_id": ID(App, bot.ID), "event": event, "type": "event_callback", "event_id": fmt.Sprintf("Ev%09d", e.id), "event_time": e.at.Unix(),
		"authorizations":        []answer{{"enterprise_id": nil, "team_id": teamID, "user_id": ID(Person, bot.ID), "is_bot": true, "is_enterprise_install": false}},
		"is_ext_shared_channel": false})
}

// nowhere takes the headers that operations set for an answer.
type nowhere struct{}

func (nowhere) Header() http.Header         { return http.Header{} }
func (nowhere) Write(b []byte) (int, error) { return len(b), nil }
func (nowhere) WriteHeader(int)             {}

// event writes what happened as the bot may see it now.
func (c *call) event(e happened) (answer, error) {
	out := answer{"type": e.kind, "event_ts": TS(e.at, e.id)}
	if !strings.HasPrefix(e.kind, "message") && !slices.Contains(e.wanted, e.kind) {
		return nil, nil
	}
	if e.channel == nil && e.conversation == nil {
		p, err := c.person(ID(Person, *e.person))
		out["user"] = c.show(p)
		return out, err
	}
	var p place
	var err error
	if e.channel != nil {
		p, err = c.placeAt(Channel, *e.channel)
	} else if err = c.DB.QueryRow(c.r.Context(), "SELECT people FROM conversations WHERE conversation_id = $1 AND $2 = ANY(people)", *e.conversation, c.user.ID).Scan(&p.people); err == nil {
		p.ID, p.Inside = *e.conversation, true
	} else if errors.Is(err, pgx.ErrNoRows) {
		err = fail("channel_not_found")
	}
	if err != nil {
		return nil, err
	}
	kind := "channel"
	switch {
	case p.people != nil && len(p.people) > 2:
		kind = "mpim"
	case p.people != nil:
		kind = "im"
	case p.Private:
		kind = "group"
	}
	if strings.HasPrefix(e.kind, "message") {
		name := map[string]string{"channel": "message.channels", "group": "message.groups", "im": "message.im", "mpim": "message.mpim"}[kind]
		if !slices.Contains(e.wanted, name) {
			return nil, nil
		}
	}
	switch e.kind {
	case "channel_created", "channel_rename", "group_rename":
		one := answer{"id": p.id(), "name": p.Name, "name_normalized": p.Name, "created": p.Created, "is_channel": !p.Private, "is_mpim": false}
		if e.kind == "channel_created" && p.Creator != nil {
			one["creator"] = ID(Person, *p.Creator)
		}
		out["channel"] = one
		return out, nil
	case "channel_archive", "channel_unarchive", "group_archive", "group_unarchive":
		out["channel"] = p.id()
		return out, nil
	}
	if !p.Inside {
		return nil, nil
	}
	if e.kind == "member_joined_channel" || e.kind == "member_left_channel" {
		out["user"], out["channel"], out["channel_type"], out["team"] = ID(Person, *e.person), p.id(), p.id()[:1], teamID
		return out, nil
	}
	if e.kind == "message_deleted" {
		var sent time.Time
		if err := c.DB.QueryRow(c.r.Context(), "SELECT sent_at FROM slack_deleted WHERE message_id = $1", *e.message).Scan(&sent); errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		} else if err != nil {
			return nil, err
		}
		ts := TS(sent, *e.message)
		return answer{"type": "message", "subtype": "message_deleted", "hidden": true, "channel": p.id(), "channel_type": kind, "deleted_ts": ts, "ts": out["event_ts"], "event_ts": out["event_ts"],
			"previous_message": answer{"type": "message", "ts": ts}}, nil
	}
	all, err := c.byID(p, []int64{*e.message}, false)
	if err != nil {
		return nil, err
	}
	m := all[*e.message]
	if m == nil {
		return nil, nil
	}
	switch e.kind {
	case "reaction_added", "reaction_removed":
		var r struct {
			User int64  `json:"user_id"`
			Name string `json:"emoji_name"`
			Code string `json:"emoji_code"`
			Kind string `json:"reaction_type"`
		}
		if err := json.Unmarshal(e.detail, &r); err != nil {
			return nil, err
		}
		out["user"], out["reaction"], out["item_user"] = ID(Person, r.User), reactionName(r.Name, r.Code, r.Kind), m["user"]
		out["item"] = answer{"type": "message", "channel": p.id(), "ts": m["ts"]}
		return out, nil
	case "message_changed":
		for _, name := range []string{"reply_count", "reply_users", "reply_users_count", "latest_reply", "reactions"} {
			delete(m, name)
		}
		return answer{"type": "message", "subtype": "message_changed", "hidden": true, "channel": p.id(), "channel_type": kind, "message": m, "ts": out["event_ts"], "event_ts": out["event_ts"],
			"previous_message": answer{"type": "message", "user": m["user"], "ts": m["ts"]}}, nil
	}
	for _, name := range []string{"reply_count", "reply_users", "reply_users_count", "latest_reply", "reactions"} {
		delete(m, name)
	}
	m["type"], m["channel"], m["event_ts"] = e.kind, p.id(), m["ts"]
	if e.kind == "message" {
		m["channel_type"] = kind
		if m["files"] != nil && m["subtype"] == nil {
			m["subtype"] = "file_share"
		}
	}
	return m, nil
}
