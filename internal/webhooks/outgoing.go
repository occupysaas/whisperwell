// Adapted from Zulip: zerver/lib/outgoing_webhook.py and zerver/worker/outgoing_webhooks.py,
// commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. The queue is a table, requests are signed, and
// only open addresses are asked. Nobody reads what a service said when it failed.

package webhooks

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/mail"
	"github.com/occupysaas/whisperwell/internal/messages"
	"github.com/occupysaas/whisperwell/internal/notices"
	"github.com/occupysaas/whisperwell/internal/outbound"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

const (
	askers        = 16
	askersForOne  = 4 // bot, so that a slow one doesn't hold up the others
	mostAnswer    = 1 << 20
	longestWait   = 10 * time.Minute
	inSlackFormat = 2
)

// pauses come before the second try and those after it.
var pauses = []time.Duration{5 * time.Second, 30 * time.Second, 2 * time.Minute}

// NewSecrets makes what a service needs to know that a request is from here: a token that
// each request has, and a secret that signs them.
func NewSecrets() (token, secret string) {
	token = rand.Text()[:16] + rand.Text()[:16] // 32 letters and digits, as in Zulip
	random := make([]byte, 24)
	_, _ = rand.Read(random) // it never fails
	return token, "whsec_" + base64.StdEncoding.EncodeToString(random)
}

// Asker passes messages on to the servers behind bots, and sends their answers.
type Asker struct {
	Service
	// Site is this server's own address.
	Site string
	// Sites can be in a local network.
	Sites   outbound.Sites
	Version string
	// Timeout is how long one try may take. Zero means 10 seconds.
	Timeout time.Duration

	once   sync.Once
	client *http.Client
}

// Run works until ctx ends.
func (s *Asker) Run(ctx context.Context) {
	var all sync.WaitGroup
	for range askers {
		all.Go(func() {
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			for {
				if err := s.Work(ctx); err != nil && ctx.Err() == nil {
					slog.Error("a bot was not asked", "error", err)
				}
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		})
	}
	all.Wait()
}

// Work does all that waits, one after the other. Several servers can do it at once.
func (s *Asker) Work(ctx context.Context) error {
	for {
		if found, err := s.next(ctx); err != nil || !found {
			return err
		}
	}
}

// call is a message that a bot is asked about.
type call struct {
	id, message, bot int64
	key, reason      string
	tries            int
	late             bool
}

// service is where a bot is, and what it needs there.
type service struct {
	address, token, secret string
	format                 int
}

func (s *Asker) next(ctx context.Context) (bool, error) {
	var c call
	err := pgx.BeginFunc(ctx, s.People.DB, func(tx pgx.Tx) error {
		var waiting bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM bot_calls WHERE next_at <= statement_timestamp()
			AND (taken_at IS NULL OR taken_at < statement_timestamp() - interval '1 minute'))`).Scan(&waiting); err != nil {
			return err
		}
		if !waiting {
			return pgx.ErrNoRows
		}
		// One at a time, or two could both take the last free place of a bot. What someone
		// took a minute ago and didn't finish was lost with its server. Only the first of each
		// bot is looked at, however many wait behind it.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('bot calls'))"); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `UPDATE bot_calls SET taken_at = clock_timestamp(), tries = tries + 1 WHERE call_id = (
				SELECT call_id FROM bot_services b CROSS JOIN LATERAL (
					SELECT call_id, next_at FROM bot_calls WHERE bot_id = b.user_id AND next_at <= statement_timestamp()
						AND (taken_at IS NULL OR taken_at < statement_timestamp() - interval '1 minute') ORDER BY next_at, call_id LIMIT 1) first
				WHERE b.user_id NOT IN (SELECT bot_id FROM bot_calls WHERE taken_at >= statement_timestamp() - interval '1 minute' GROUP BY bot_id HAVING count(*) >= $1)
				ORDER BY next_at, call_id LIMIT 1)
			RETURNING call_id, message_id, bot_id, 'msg_' || key, reason, tries, asked_at < clock_timestamp() - make_interval(secs => $2)`,
			askersForOne, longestWait.Seconds()).Scan(&c.id, &c.message, &c.bot, &c.key, &c.reason, &c.tries, &c.late)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, s.ask(ctx, c)
}

func (s *Asker) ask(ctx context.Context, c call) error {
	var bot auth.User
	var to service
	var asked messages.Asked
	err := pgx.BeginTxFunc(ctx, s.People.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "SELECT "+auth.Columns+" FROM users u WHERE u.user_id = $1 AND u.active", c.bot)
		if err != nil {
			return err
		}
		if bot, err = pgx.CollectExactlyOneRow(rows, auth.ScanUser); err != nil {
			return err
		}
		// A message can move to a channel that the bot may not hear of. What is sent is read
		// from the same snapshot, so it can't move in between.
		err = tx.QueryRow(ctx, `SELECT address, token, secret, format FROM bot_services, messages m
			WHERE user_id = $1 AND m.message_id = $2 AND (m.channel_id IS NULL OR bot_hears($1, m.channel_id))`, c.bot, c.message).Scan(&to.address, &to.token, &to.secret, &to.format)
		if err != nil {
			return err
		}
		asked, err = s.Posts.Asked(ctx, tx, s.Site, c.message)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, messages.ErrGone) {
		return s.drop(ctx, c) // the bot is off, or the message is gone
	}
	if err != nil {
		return err
	}
	if c.late {
		return s.fail(ctx, c, bot, asked, &problemOf{key: "notice.askLate"})
	}
	text, problem := s.post(ctx, c, bot, to, asked)
	if ctx.Err() != nil {
		return ctx.Err() // this server stops, and another tries again
	}
	if problem != nil {
		if problem.again && c.tries <= len(pauses) {
			_, err := s.People.DB.Exec(ctx, "UPDATE bot_calls SET taken_at = NULL, next_at = clock_timestamp() + make_interval(secs => $3) WHERE call_id = $1 AND tries = $2",
				c.id, c.tries, pauses[c.tries-1].Seconds())
			return err
		}
		return s.fail(ctx, c, bot, asked, problem)
	}
	if text = strings.ReplaceAll(text, "\x00", ""); strings.TrimSpace(text) == "" {
		return s.drop(ctx, c)
	}
	err = s.Posts.Reply(ctx, s.Site, bot, c.message, text, func(tx pgx.Tx) error { return s.finish(ctx, tx, c) })
	var refused *zulipapi.Error
	switch {
	case errors.Is(err, errTaken):
		return nil
	case errors.Is(err, messages.ErrGone):
		return s.drop(ctx, c)
	case errors.As(err, &refused):
		return s.fail(ctx, c, bot, asked, &problemOf{key: "notice.askRefused"})
	}
	return err
}

// errTaken means that another server took this over and answers.
var errTaken = errors.New("webhooks: someone else took the question")

// finish ends a question, as part of the change that answers it.
func (s *Asker) finish(ctx context.Context, tx pgx.Tx, c call) error {
	tag, err := tx.Exec(ctx, "DELETE FROM bot_calls WHERE call_id = $1 AND tries = $2", c.id, c.tries)
	if err == nil && tag.RowsAffected() == 0 {
		err = errTaken
	}
	return err
}

func (s *Asker) drop(ctx context.Context, c call) error {
	_, err := s.People.DB.Exec(ctx, "DELETE FROM bot_calls WHERE call_id = $1 AND tries = $2", c.id, c.tries)
	return err
}

// problemOf is why there's no answer: the key of a text for the owner, and the status of the
// service if it has one.
type problemOf struct {
	key    string
	status int
	again  bool // another try can help
}

// fail says that there's no answer: to the one who asked, and why to the owner.
func (s *Asker) fail(ctx context.Context, c call, bot auth.User, asked messages.Asked, why *problemOf) error {
	var language string
	err := s.People.DB.QueryRow(ctx, "SELECT coalesce(u.language, ''), coalesce(b.bot_owner_id, 0) FROM users u, users b WHERE u.user_id = $1 AND b.user_id = $2", asked.Sender, bot.ID).
		Scan(&language, &bot.BotOwner) // who can have changed while the service was asked
	if err != nil {
		return err
	}
	err = s.Posts.Reply(ctx, s.Site, bot, c.message, mail.Phrase{Key: "notice.askFailed"}.In(language), func(tx pgx.Tx) error { return s.finish(ctx, tx, c) })
	var refused *zulipapi.Error
	switch {
	case errors.Is(err, errTaken):
		return nil
	case errors.Is(err, messages.ErrGone), errors.As(err, &refused):
		err = s.drop(ctx, c)
	}
	if err != nil {
		return err
	}
	s.warn(ctx, bot, func(ctx context.Context, tx pgx.Tx) error {
		return notices.BotFailed(ctx, tx, bot.BotOwner, notices.Person{ID: bot.ID, Name: bot.DisplayName}, why.key, why.status)
	})
	return nil
}

var errClosed = errors.New("webhooks: the server doesn't open this address")

func (s *Asker) http() *http.Client {
	s.once.Do(func() {
		timeout := s.Timeout
		if timeout == 0 {
			timeout = 10 * time.Second
		}
		listed := outbound.Transport(func(netip.AddrPort) error { return nil })
		internet := outbound.Transport(func(to netip.AddrPort) error {
			if !(outbound.Networks{}).Allows(to.Addr()) {
				return errClosed
			}
			return nil
		})
		s.client = &http.Client{
			Timeout: timeout,
			Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				if s.Sites.Has(r.URL) {
					return listed.RoundTrip(r)
				}
				return internet.RoundTrip(r)
			}),
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	})
	return s.client
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// post asks the service once, and returns what the bot is to say. That can be nothing.
func (s *Asker) post(ctx context.Context, c call, bot auth.User, to service, asked messages.Asked) (string, *problemOf) {
	if _, ok := s.Sites.Post(to.address); !ok {
		return "", &problemOf{key: "notice.askClosed"}
	}
	body, kind, err := s.question(c, bot, to, asked)
	if err != nil {
		slog.Error("a question for a bot was not written", "error", err)
		return "", &problemOf{key: "notice.askUnreachable"}
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, to.address, bytes.NewReader(body))
	if err != nil {
		return "", &problemOf{key: "notice.askClosed"}
	}
	now := strconv.FormatInt(time.Now().Unix(), 10)
	r.Header.Set("Content-Type", kind)
	r.Header.Set("User-Agent", "WhisperwellOutgoingWebhook/"+s.Version)
	r.Header.Set("Webhook-Id", c.key)
	r.Header.Set("Webhook-Timestamp", now)
	r.Header.Set("Webhook-Signature", sign(to.secret, c.key, now, body))
	answer, err := s.http().Do(r)
	var data []byte
	if err == nil {
		defer func() { _ = answer.Body.Close() }()
		if answer.StatusCode/100 != 2 {
			again := map[int]bool{http.StatusTooManyRequests: true, http.StatusBadGateway: true, http.StatusServiceUnavailable: true, http.StatusGatewayTimeout: true}
			return "", &problemOf{key: "notice.askStatus", status: answer.StatusCode, again: again[answer.StatusCode]}
		}
		data, err = io.ReadAll(io.LimitReader(answer.Body, mostAnswer+1))
	}
	var slow net.Error
	switch {
	case errors.Is(err, errClosed):
		return "", &problemOf{key: "notice.askClosed"}
	case errors.As(err, &slow) && slow.Timeout():
		return "", &problemOf{key: "notice.askSlow", again: true}
	case err != nil:
		return "", &problemOf{key: "notice.askUnreachable", again: true}
	case len(data) > mostAnswer:
		return "", &problemOf{key: "notice.askFormat"}
	}
	text, ok := said(data, to.format)
	if !ok {
		return "", &problemOf{key: "notice.askFormat"}
	}
	return text, nil
}

// sign is the signature of the public description at www.standardwebhooks.com.
func sign(secret, id, at string, body []byte) string {
	key, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	h := hmac.New(sha256.New, key)
	_, _ = fmt.Fprintf(h, "%s.%s.%s", id, at, body)
	return "v1," + base64.StdEncoding.EncodeToString(h.Sum(nil))
}

// question is what a service gets, and its type.
func (s *Asker) question(c call, bot auth.User, to service, asked messages.Asked) ([]byte, string, error) {
	if to.format != inSlackFormat {
		body, err := json.Marshal(map[string]any{
			"data": asked.Text, "message": asked.Shown, "bot_email": bot.Email, "bot_full_name": bot.DisplayName, "token": to.token, "trigger": c.reason,
		})
		return body, "application/json", err
	}
	site, err := url.Parse(s.Site)
	if err != nil {
		return nil, "", err
	}
	place, name := "", "directmessage" // Slack's name for it
	if asked.Channel != nil {
		place, name = fmt.Sprintf("C%d", *asked.Channel), asked.ChannelName
	} else if asked.Conversation != nil {
		place = fmt.Sprintf("D%d", *asked.Conversation)
	}
	sent := strconv.FormatInt(asked.Sent, 10)
	return []byte(url.Values{
		"token": {to.token}, "team_id": {"T1"}, "team_domain": {site.Host}, "channel_id": {place}, "channel_name": {name}, "thread_ts": {sent}, "timestamp": {sent},
		"user_id": {fmt.Sprintf("U%d", asked.Sender)}, "user_name": {asked.SenderName}, "text": {asked.Text}, "trigger_word": {c.reason}, "service_id": {strconv.FormatInt(bot.ID, 10)},
	}.Encode()), "application/x-www-form-urlencoded", nil
}

// said reads an answer. ok is false if it isn't in the format.
func said(data []byte, format int) (text string, ok bool) {
	if len(bytes.TrimSpace(data)) == 0 {
		return "", true
	}
	var one *string
	if json.Unmarshal(data, &one) == nil {
		return "", one != nil && *one == "" // older libraries for Zulip say that they have nothing to say so
	}
	var in map[string]any
	if json.Unmarshal(data, &in) != nil || in == nil {
		return "", false
	}
	names := []string{"response_string", "content"}
	if format == inSlackFormat {
		names = []string{"text"}
	} else if quiet, _ := in["response_not_required"].(bool); quiet {
		return "", true
	}
	for _, name := range names {
		switch value := in[name].(type) {
		case nil:
		case string:
			return value, true
		default:
			return "", false
		}
	}
	return "", true
}
