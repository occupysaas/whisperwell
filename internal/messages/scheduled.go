// Adapted from Zulip: zerver/views/scheduled_messages.py, zerver/actions/scheduled_messages.py
// and zerver/lib/scheduled_messages.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. A message is checked by sending it and undoing
// that, and its row goes when it is sent.

package messages

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/httpapi"
	"github.com/occupysaas/whisperwell/internal/notices"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

// latest is how many seconds after its time a message is still sent.
const latest = 10 * 60

// lastTime is the end of the year 9999, in seconds. Programs can't show later ones.
const lastTime = 253402300799

var (
	errNotLater     = zulipapi.Fail("Scheduled delivery time must be in the future.")
	errTooFar       = zulipapi.Fail("Scheduled delivery time is too far in the future.")
	errNotScheduled = &zulipapi.Error{Status: http.StatusNotFound, Code: "BAD_REQUEST", Message: "Scheduled message does not exist"}
)

// ahead says whether a time, in seconds, is still to come, and one that programs can show.
func ahead(at int64) error {
	if at <= time.Now().Unix() {
		return errNotLater
	}
	if at > lastTime {
		return errTooFar
	}
	return nil
}

// scheduled is a message that someone wants to send later.
type scheduled struct {
	ID      int64
	Person  int64
	Channel *int64
	Topic   *string
	People  []int64
	Content string
	Client  string
	Read    bool
	At      int64
	Failed  *string
	Answers *int64 // what it answers, if it comes from a program for Slack
	slack   bool   // it's checked for such a program, and has no topic yet
}

const scheduledColumns = "scheduled_id, user_id, channel_id, topic, people, content, client, read_by_sender, send_at, failed, answers"

// to says where it goes, as in a request.
func (m *scheduled) to(channel bool, raw json.RawMessage) error {
	var list []int64
	isList := json.Unmarshal(raw, &list) == nil && list != nil
	if channel {
		var id int64
		if isList || json.Unmarshal(raw, &id) != nil {
			return zulipapi.Fail("Invalid data type for channel ID")
		}
		m.Channel, m.People = &id, nil
		return nil
	}
	if !isList {
		if json.Unmarshal(raw, &[]json.RawMessage{}) == nil {
			return zulipapi.Fail(`to["int"] is not an integer`) // Zulip's words for a list of other things
		}
		return zulipapi.Fail("Invalid data type for recipients")
	}
	slices.Sort(list)
	m.Channel, m.Topic, m.People = nil, nil, slices.Compact(list)
	if others := slices.DeleteFunc(slices.Clone(m.People), func(id int64) bool { return id == m.Person }); len(others) > 0 {
		m.People = others
	}
	return nil
}

// sendNow sends it, in tx.
func (s *Service) sendNow(c *zulipapi.Call, tx pgx.Tx, m *scheduled) (message, error) {
	one := message{sender: m.Person, client: m.Client, read: m.Read}
	if m.Channel != nil {
		raw, err := json.Marshal(*m.Channel)
		if err != nil {
			return one, err
		}
		topic := m.Topic
		if m.Answers != nil || m.slack {
			one.thread = &thread{text: m.Content, instead: m.Topic}
			if m.Answers != nil {
				one.thread.about = *m.Answers
			}
			topic = new(string)
		}
		_, _, err = s.toChannel(c, tx, &one, raw, topic, m.Content)
		return one, err
	}
	raw, err := json.Marshal(m.People)
	if err != nil {
		return one, err
	}
	_, err = s.toPeople(c, tx, &one, raw, m.Content)
	return one, err
}

// check says whether it could be sent now, and takes the topic and the text as they would
// be saved. It sends the message and undoes that, so the rules are the same.
func (s *Service) check(c *zulipapi.Call, tx pgx.Tx, m *scheduled) error {
	ctx := c.Request.Context()
	trial, err := tx.Begin(ctx)
	if err != nil {
		return err
	}
	sent, refused := s.sendNow(c, trial, m)
	if err := trial.Rollback(ctx); err != nil {
		return err
	}
	if refused == nil {
		m.Topic, m.Content = sent.topic, sent.content
		if sent.thread != nil {
			m.Content = strings.TrimPrefix(m.Content, sent.thread.link) // it gets that when it's sent
		}
	}
	return refused
}

func isChannel(kind string) bool { return kind == "channel" || kind == "stream" }

func (s *Service) schedule(c *zulipapi.Call) (any, error) {
	var in struct {
		Type    string          `json:"type"`
		To      json.RawMessage `json:"to"`
		Content string          `json:"content"`
		Topic   *string         `json:"topic"`
		At      int64           `json:"scheduled_delivery_timestamp"`
		Read    *bool           `json:"read_by_sender"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	if err := ahead(in.At); err != nil {
		return nil, err
	}
	m := scheduled{Person: c.User.ID, Topic: in.Topic, Content: in.Content, Client: c.Client(), At: in.At}
	if err := m.to(isChannel(in.Type), in.To); err != nil {
		return nil, err
	}
	m.Read = readBySender(m.Client) && !slices.Equal(m.People, []int64{m.Person})
	if in.Read != nil {
		m.Read = *in.Read
	}
	ctx := c.Request.Context()
	err := s.People.Auth.Begin(ctx, func(tx pgx.Tx) error {
		one := m // another try begins anew
		if err := s.check(c, tx, &one); err != nil {
			return err
		}
		err := one.save(ctx, tx)
		m.ID = one.ID
		return err
	})
	return map[string]any{"scheduled_message_id": m.ID}, err
}

func (m *scheduled) save(ctx context.Context, tx pgx.Tx) error {
	if err := tx.QueryRow(ctx, `INSERT INTO scheduled_messages (user_id, channel_id, topic, people, content, client, read_by_sender, send_at, answers)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING scheduled_id`, m.Person, m.Channel, m.Topic, m.People, m.Content, m.Client, m.Read, m.At, m.Answers).Scan(&m.ID); err != nil {
		return err
	}
	return noteScheduled(ctx, tx, "add", m.ID, m.Person)
}

func noteScheduled(ctx context.Context, tx pgx.Tx, op string, id, person int64) error {
	_, err := tx.Exec(ctx, "INSERT INTO events (kind, op, object_id, people) VALUES ('scheduled_messages', $1, $2, ARRAY[$3::bigint])", op, id, person)
	return err
}

func (s *Service) reschedule(c *zulipapi.Call) (any, error) {
	var in struct {
		Type    *string         `json:"type"`
		To      json.RawMessage `json:"to"`
		Content *string         `json:"content"`
		Topic   *string         `json:"topic"`
		At      *int64          `json:"scheduled_delivery_timestamp"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	switch {
	case in.Type == nil && in.To == nil && in.Topic == nil && in.Content == nil && in.At == nil:
		return nil, zulipapi.Fail("Nothing to change")
	case in.Type != nil && in.To == nil:
		return nil, zulipapi.Fail("Recipient required when updating type of scheduled message.")
	case in.Type != nil && isChannel(*in.Type) && in.Topic == nil:
		return nil, zulipapi.Fail("Topic required when updating scheduled message type to channel.")
	case in.At != nil && ahead(*in.At) != nil:
		return nil, ahead(*in.At)
	}
	ctx := c.Request.Context()
	return nil, s.People.Auth.Begin(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "SELECT "+scheduledColumns+" FROM scheduled_messages WHERE scheduled_id = $1 AND user_id = $2 FOR UPDATE", c.ID("scheduled_message_id"), c.User.ID)
		if err != nil {
			return err
		}
		m, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[scheduled])
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotScheduled
		}
		if err != nil {
			return err
		}
		if m.Failed != nil && in.At == nil {
			return errNotLater
		}
		channel, before := m.Channel != nil, m
		if in.Type != nil {
			channel = isChannel(*in.Type)
		}
		if in.To != nil {
			if err := m.to(channel, in.To); err != nil {
				return err
			}
		}
		if in.Topic != nil && channel {
			m.Topic = in.Topic
		}
		if m.Channel == nil || before.Channel == nil || *m.Channel != *before.Channel || m.Topic == nil || *m.Topic != *before.Topic {
			m.Answers = nil // it goes where they say
		}
		if in.Content != nil {
			m.Content = *in.Content
		}
		if in.At != nil {
			m.At = *in.At
		}
		m.Client = c.Client()
		if in.To != nil || in.Content != nil || in.Topic != nil && channel {
			if err := s.check(c, tx, &m); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE scheduled_messages SET channel_id = $2, topic = $3, people = $4, content = $5, client = $6, send_at = $7, answers = $8, failed = NULL
			WHERE scheduled_id = $1`, m.ID, m.Channel, m.Topic, m.People, m.Content, m.Client, m.At, m.Answers); err != nil {
			return err
		}
		return noteScheduled(ctx, tx, "update", m.ID, m.Person)
	})
}

// sendScheduled sends one at once, as it is now. It stays if that fails.
func (s *Service) sendScheduled(w http.ResponseWriter, r *http.Request, u auth.User) error {
	id, err := strconv.ParseInt(r.PathValue("scheduledId"), 10, 64)
	if err != nil {
		return httpapi.Fail(http.StatusNotFound, errNotScheduled.Message)
	}
	ctx := r.Context()
	err = s.People.Auth.Begin(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "SELECT "+scheduledColumns+" FROM scheduled_messages WHERE scheduled_id = $1 AND user_id = $2 FOR UPDATE", id, u.ID)
		if err != nil {
			return err
		}
		m, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[scheduled])
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotScheduled
		}
		if err != nil {
			return err
		}
		if _, err := s.sendNow(&zulipapi.Call{Request: r, User: u}, tx, &m); err != nil {
			return err
		}
		return sentScheduled(ctx, tx, &m)
	})
	var refused *zulipapi.Error
	if errors.As(err, &refused) {
		return httpapi.Fail(cmp.Or(refused.Status, http.StatusBadRequest), refused.Message)
	}
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// sentScheduled takes one that was just sent off the list.
func sentScheduled(ctx context.Context, tx pgx.Tx, m *scheduled) error {
	if _, err := tx.Exec(ctx, "DELETE FROM scheduled_messages WHERE scheduled_id = $1", m.ID); err != nil {
		return err
	}
	return noteScheduled(ctx, tx, "remove", m.ID, m.Person)
}

func (s *Service) unschedule(c *zulipapi.Call) (any, error) {
	return nil, s.Unschedule(c.Request.Context(), c.User, c.ID("scheduled_message_id"), 0, nil)
}

// Unschedule deletes one. With a channel, or the people of a conversation, it has to go there.
func (s *Service) Unschedule(ctx context.Context, user auth.User, id, channel int64, people []int64) error {
	return s.People.Auth.Begin(ctx, func(tx pgx.Tx) error {
		done, err := tx.Exec(ctx, `DELETE FROM scheduled_messages s WHERE scheduled_id = $1 AND user_id = $2 AND CASE
			WHEN $3::bigint <> 0 THEN channel_id IS NOT DISTINCT FROM $3
			WHEN $4::bigint[] IS NOT NULL THEN channel_id IS NULL AND ARRAY(SELECT DISTINCT one FROM unnest(s.people || s.user_id) AS one ORDER BY one) = $4
			ELSE true END`, id, user.ID, channel, people)
		if err != nil {
			return err
		}
		if done.RowsAffected() == 0 {
			return errNotScheduled
		}
		return noteScheduled(ctx, tx, "remove", id, user.ID)
	})
}

// scheduledOf lists what someone wants to send later, or only the one with an id.
func scheduledOf(ctx context.Context, tx pgx.Tx, person, id int64) ([]map[string]any, error) {
	rows, err := tx.Query(ctx, "SELECT "+scheduledColumns+" FROM scheduled_messages WHERE ($1::bigint = 0 OR user_id = $1) AND ($2::bigint = 0 OR scheduled_id = $2) ORDER BY send_at, scheduled_id", person, id)
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[scheduled])
	list := []map[string]any{}
	for _, m := range all {
		// As it looks now. What it names can have changed.
		html, err := preview(ctx, tx, m.Person, m.Content)
		if err != nil {
			return nil, err
		}
		one := map[string]any{"scheduled_message_id": m.ID, "type": "private", "to": m.People, "content": m.Content, "rendered_content": html,
			"scheduled_delivery_timestamp": m.At, "failed": m.Failed != nil}
		if m.Channel != nil {
			one["type"], one["to"], one["topic"] = "stream", *m.Channel, *m.Topic
		}
		list = append(list, one)
	}
	return list, err
}

// preview renders a text for its author. One that is too much to render is shown as written.
func preview(ctx context.Context, tx pgx.Tx, person int64, text string) (string, error) {
	r, err := render(ctx, tx, person, text)
	if refused := (*zulipapi.Error)(nil); errors.As(err, &refused) {
		return AsHTML(text), nil
	}
	return r.HTML, err
}

func (s *Service) listScheduled(c *zulipapi.Call) (any, error) {
	var list []map[string]any
	err := s.view(c.Request.Context(), func(tx pgx.Tx) (err error) {
		list, err = scheduledOf(c.Request.Context(), tx, c.User.ID, 0)
		return err
	})
	return map[string]any{"scheduled_messages": list}, err
}

func liveScheduled(live *events.Service) {
	live.State("scheduled_messages", func(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, _ events.Wishes, state map[string]any) (err error) {
		state["scheduled_messages"], err = scheduledOf(ctx, tx, c.User.ID, 0)
		return err
	})
	live.Kind("scheduled_messages", func(ctx context.Context, tx pgx.Tx, _ *events.Reader, c events.Change) ([]map[string]any, error) {
		if c.Op == "remove" {
			return []map[string]any{{"op": "remove", "scheduled_message_id": c.Object}}, nil
		}
		list, err := scheduledOf(ctx, tx, 0, c.Object)
		if err != nil || len(list) == 0 { // it's sent or deleted, and another event says so
			return nil, err
		}
		if c.Op == "add" {
			return []map[string]any{{"op": "add", "scheduled_messages": list}}, nil
		}
		return []map[string]any{{"op": "update", "scheduled_message": list[0]}}, nil
	})
}

// RunScheduled sends messages and reminders when their time comes, until ctx ends. site is the address
// of this server.
func (s *Service) RunScheduled(ctx context.Context, site string) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		if err := s.SendDue(ctx, site); err != nil && ctx.Err() == nil {
			slog.Error("scheduled messages were not sent", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// SendDue sends the messages and reminders whose time has come. Several servers can do it
// at once.
func (s *Service) SendDue(ctx context.Context, site string) error {
	return errors.Join(
		sendAll(ctx, "a scheduled message", func(skip []int64) (int64, error) { return s.sendOne(ctx, site, skip) }),
		sendAll(ctx, "a reminder", func(skip []int64) (int64, error) { return s.remindOne(ctx, skip) }))
}

func sendAll(ctx context.Context, what string, next func(skip []int64) (int64, error)) error {
	skip := []int64{}
	for {
		id, err := next(skip)
		if err != nil && id != 0 && ctx.Err() == nil {
			// Others don't wait for this one. It's tried again next time, and a message
			// only until it's too late.
			slog.Error(what+" was not sent", "id", id, "error", err)
			skip = append(skip, id)
			continue
		}
		if err != nil || id == 0 {
			return err
		}
	}
}

// sendOne sends the next message that is due, besides those to skip, and returns its
// number. The message and its row change together, so it's sent once.
func (s *Service) sendOne(ctx context.Context, site string, skip []int64) (id int64, err error) {
	at, err := url.Parse(site)
	if err != nil {
		return 0, err
	}
	err = s.People.Auth.Begin(ctx, func(tx pgx.Tx) error {
		id = 0
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock_shared(hashtext('account administration'))"); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, "SELECT "+scheduledColumns+` FROM scheduled_messages WHERE failed IS NULL AND send_at <= extract(epoch FROM clock_timestamp())
			AND scheduled_id <> ALL($1::bigint[]) ORDER BY send_at, scheduled_id LIMIT 1 FOR UPDATE SKIP LOCKED`, skip)
		if err != nil {
			return err
		}
		m, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[scheduled])
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		id = m.ID
		var active bool
		if err := tx.QueryRow(ctx, "SELECT active FROM users WHERE user_id = $1", m.Person).Scan(&active); err != nil {
			return err
		}
		var refused *zulipapi.Error
		switch {
		case !active:
			refused = zulipapi.Fail("Account is deactivated")
		case time.Now().Unix() > m.At+latest:
			refused = zulipapi.Fail("Message could not be sent at the scheduled time.")
		default:
			request := (&http.Request{Method: http.MethodPost, URL: at, Host: at.Host, Header: http.Header{}}).WithContext(ctx)
			trial, err := tx.Begin(ctx)
			if err != nil {
				return err
			}
			_, err = s.sendNow(&zulipapi.Call{Request: request, User: auth.User{ID: m.Person}}, trial, &m)
			if err == nil {
				if err := trial.Commit(ctx); err != nil {
					return err
				}
				return sentScheduled(ctx, tx, &m)
			}
			if !errors.As(err, &refused) {
				return err
			}
			if err := trial.Rollback(ctx); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, "UPDATE scheduled_messages SET failed = $2 WHERE scheduled_id = $1", m.ID, refused.Message); err != nil || !active {
			return err
		}
		if err := noteScheduled(ctx, tx, "update", m.ID, m.Person); err != nil {
			return err
		}
		return notices.NotSent(ctx, tx, m.Person, time.Unix(m.At, 0), refused.Message)
	})
	return id, err
}
