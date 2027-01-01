// Adapted from Zulip: zerver/views/reminders.py, zerver/actions/reminders.py and
// zerver/lib/reminders.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. A reminder is written when it comes, and
// quotes the message only if the person may still read it then.

package messages

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/markup"
	"github.com/occupysaas/whisperwell/internal/notices"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

// MaxNote is how many characters the note of a reminder can have.
const MaxNote = 1000

// reminder is a message that someone wants to be reminded of.
type reminder struct {
	ID      int64
	Person  int64
	Message int64
	Note    string
	At      int64
}

const reminderColumns = "r.reminder_id, r.user_id, r.message_id, r.note, r.send_at"

func (s *Service) remind(c *zulipapi.Call) (any, error) {
	var in struct {
		Message int64   `json:"message_id"`
		At      int64   `json:"scheduled_delivery_timestamp"`
		Note    *string `json:"note"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	if in.At <= time.Now().Unix() {
		return nil, errNotLater
	}
	note := ""
	if in.Note != nil {
		note = strings.TrimLeft(strings.TrimRight(*in.Note, " \t\r\n"), "\n")
	}
	if strings.ContainsRune(note, 0) {
		return nil, zulipapi.Fail("Message must not contain null bytes")
	}
	if len([]rune(note)) > MaxNote {
		return nil, zulipapi.Fail(fmt.Sprintf("Maximum reminder note length: %d characters", MaxNote))
	}
	ctx := c.Request.Context()
	var id int64
	err := s.People.Auth.Begin(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, "INSERT INTO reminders (user_id, message_id, note, send_at) SELECT $1, id, $3, $4 FROM may_read($1, ARRAY[$2::bigint]) AS a(id) RETURNING reminder_id",
			c.User.ID, in.Message, note, in.At).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return zulipapi.Fail("Invalid message(s)")
		}
		if err != nil {
			return err
		}
		return noteReminder(ctx, tx, "add", id, c.User.ID)
	})
	return map[string]any{"reminder_id": id}, err
}

func noteReminder(ctx context.Context, tx pgx.Tx, op string, id, person int64) error {
	_, err := tx.Exec(ctx, "INSERT INTO events (kind, op, object_id, people) VALUES ('reminders', $1, $2, ARRAY[$3::bigint])", op, id, person)
	return err
}

func (s *Service) unremind(c *zulipapi.Call) (any, error) {
	ctx, id := c.Request.Context(), c.ID("reminder_id")
	return nil, s.People.Auth.Begin(ctx, func(tx pgx.Tx) error {
		done, err := tx.Exec(ctx, "DELETE FROM reminders WHERE reminder_id = $1 AND user_id = $2", id, c.User.ID)
		if err != nil {
			return err
		}
		if done.RowsAffected() == 0 {
			return &zulipapi.Error{Status: http.StatusNotFound, Code: "BAD_REQUEST", Message: "Reminder does not exist"}
		}
		return noteReminder(ctx, tx, "remove", id, c.User.ID)
	})
}

// about finds what a reminder says of its message, as it is now.
func (r *reminder) about(ctx context.Context, tx pgx.Tx) (notices.Reminder, error) {
	out := notices.Reminder{Note: r.Note}
	var channel *int64
	var name, topic *string
	var others []int64
	err := tx.QueryRow(ctx, `SELECT m.content, u.user_id, u.display_name, m.channel_id, c.name, m.topic,
			ARRAY(SELECT p.user_id FROM conversation_people p WHERE p.conversation_id = m.conversation_id AND p.user_id <> $1 ORDER BY 1)
		FROM may_read($1, ARRAY[$2::bigint]) AS a(id) JOIN messages m ON m.message_id = a.id JOIN users u ON u.user_id = m.sender_id LEFT JOIN channels c ON c.channel_id = m.channel_id`,
		r.Person, r.Message).Scan(&out.Content, &out.By.ID, &out.By.Name, &channel, &name, &topic, &others)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if channel != nil {
		out.Link = fmt.Sprintf("/#narrow/channel/%s/topic/%s/near/%d", markup.ChannelInHash(*channel, *name), markup.InHash(*topic), r.Message)
		return out, nil
	}
	if len(others) == 0 {
		others = []int64{r.Person}
	}
	kind := "dm"
	if len(others) > 1 {
		kind = "group"
	}
	ids := strings.Trim(strings.ReplaceAll(fmt.Sprint(others), " ", ","), "[]")
	out.Link = fmt.Sprintf("/#narrow/dm/%s-%s/near/%d", ids, kind, r.Message)
	return out, nil
}

// remindersOf lists the reminders of someone, or only the one with an id.
func remindersOf(ctx context.Context, tx pgx.Tx, person, id int64) ([]map[string]any, error) {
	rows, err := tx.Query(ctx, "SELECT "+reminderColumns+" FROM reminders r WHERE ($1::bigint = 0 OR user_id = $1) AND ($2::bigint = 0 OR reminder_id = $2) ORDER BY send_at, reminder_id", person, id)
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[reminder])
	if err != nil {
		return nil, err
	}
	list := []map[string]any{}
	for _, r := range all {
		about, err := r.about(ctx, tx)
		if err != nil {
			return nil, err
		}
		content, err := about.Text(ctx, tx, r.Person)
		if err != nil {
			return nil, err
		}
		html, err := preview(ctx, tx, r.Person, content)
		if err != nil {
			return nil, err
		}
		list = append(list, map[string]any{"reminder_id": r.ID, "type": "private", "to": []int64{r.Person}, "content": content, "rendered_content": html,
			"scheduled_delivery_timestamp": r.At, "failed": false, "reminder_target_message_id": r.Message})
	}
	return list, nil
}

func (s *Service) listReminders(c *zulipapi.Call) (any, error) {
	var list []map[string]any
	err := s.view(c.Request.Context(), func(tx pgx.Tx) (err error) {
		list, err = remindersOf(c.Request.Context(), tx, c.User.ID, 0)
		return err
	})
	return map[string]any{"reminders": list}, err
}

func liveReminders(live *events.Service) {
	live.State("reminders", func(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, _ events.Wishes, state map[string]any) (err error) {
		state["reminders"], err = remindersOf(ctx, tx, c.User.ID, 0)
		return err
	})
	live.Kind("reminders", func(ctx context.Context, tx pgx.Tx, _ *events.Reader, c events.Change) ([]map[string]any, error) {
		if c.Op == "remove" {
			return []map[string]any{{"op": "remove", "reminder_id": c.Object}}, nil
		}
		list, err := remindersOf(ctx, tx, 0, c.Object)
		if err != nil || len(list) == 0 { // it came or was deleted, and another event says so
			return nil, err
		}
		return []map[string]any{{"op": "add", "reminders": list}}, nil
	})
}

// remindOne sends the next reminder that is due, besides those to skip, and returns its
// number. It comes late rather than never, and waits for an account that is off.
func (s *Service) remindOne(ctx context.Context, skip []int64) (id int64, err error) {
	err = s.People.Auth.Begin(ctx, func(tx pgx.Tx) error {
		id = 0
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock_shared(hashtext('account administration'))"); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, "SELECT "+reminderColumns+` FROM reminders r JOIN users u USING (user_id) WHERE u.active AND r.send_at <= extract(epoch FROM clock_timestamp())
			AND r.reminder_id <> ALL($1::bigint[]) ORDER BY r.send_at, r.reminder_id LIMIT 1 FOR UPDATE OF r SKIP LOCKED`, skip)
		if err != nil {
			return err
		}
		r, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[reminder])
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		id = r.ID
		about, err := r.about(ctx, tx)
		if err != nil {
			return err
		}
		if err := notices.Remind(ctx, tx, r.Person, about); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM reminders WHERE reminder_id = $1", r.ID); err != nil {
			return err
		}
		return noteReminder(ctx, tx, "remove", r.ID, r.Person)
	})
	return id, err
}
