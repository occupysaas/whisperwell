// Adapted from Zulip: zerver/worker/missedmessage_emails.py and
// zerver/lib/email_notifications.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go, with rows that one of several servers takes,
// another try when the mail server fails, and texts of our own.

// Package notifications sends emails about messages that people missed.
package notifications

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/whisperwell/internal/mail"
	"github.com/occupysaas/whisperwell/internal/markup"
	"github.com/occupysaas/whisperwell/internal/messages"
)

const (
	pause = 5 * time.Second
	batch = 200
	// senders is how many emails are on their way at once.
	senders = 4
	// mostQuoted is how many messages one email shows.
	mostQuoted = 20
)

// Service sends the emails. Without a Sender it only throws away what waits.
type Service struct {
	DB   *pgxpool.Pool
	Mail *mail.Sender
	// Site is the site's address, without a final slash.
	Site string
	// Mailbox gets answers to the emails, and Messages writes them. Both can be nil.
	Mailbox  *Mailbox
	Messages *messages.Service
}

// Run works until ctx ends.
func (s *Service) Run(ctx context.Context) {
	for ctx.Err() == nil {
		if err := s.Once(ctx); err != nil && ctx.Err() == nil {
			slog.Error("emails about missed messages", "error", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(pause):
		}
	}
}

// Once looks at the new messages and sends what is due.
func (s *Service) Once(ctx context.Context) error {
	if s.Mail == nil {
		_, err := s.DB.Exec(ctx, "DELETE FROM new_messages")
		if err == nil {
			_, err = s.DB.Exec(ctx, "DELETE FROM missed_messages")
		}
		return err
	}
	for {
		var looked int
		if err := s.DB.QueryRow(ctx, "SELECT note_missed($1)", batch).Scan(&looked); err != nil {
			return fmt.Errorf("look at new messages: %w", err)
		}
		if looked < batch {
			break
		}
	}
	// A server stopped while it was sending these. They may have arrived.
	if _, err := s.DB.Exec(ctx, "DELETE FROM missed_messages WHERE taken < clock_timestamp() - interval '15 minutes'"); err != nil {
		return err
	}
	if _, err := s.DB.Exec(ctx, `WITH old AS (DELETE FROM reply_addresses WHERE made < now() - interval '60 days')
		DELETE FROM answered_emails WHERE done < now() - interval '60 days'`); err != nil {
		return err
	}
	var all sync.WaitGroup
	problems := make([]error, senders)
	for i := range senders {
		all.Go(func() {
			for ctx.Err() == nil {
				more, err := s.next(ctx)
				if err != nil {
					problems[i] = err
				}
				if err != nil || !more {
					return
				}
			}
		})
	}
	all.Wait()
	return errors.Join(problems...)
}

// next sends what is due for one person. It says whether there was someone.
func (s *Service) next(ctx context.Context) (bool, error) {
	var person *int64
	var ids []int64
	if err := s.DB.QueryRow(ctx, "SELECT person, ids FROM take_missed()").Scan(&person, &ids); err != nil {
		return false, fmt.Errorf("take missed messages: %w", err)
	}
	if person == nil || len(ids) == 0 {
		return person != nil, nil
	}
	emails, err := s.write(ctx, *person, ids)
	if err != nil {
		s.settle(*person, ids, true)
		return false, fmt.Errorf("write an email about missed messages: %w", err)
	}
	for _, one := range emails {
		err := s.Mail.Send(ctx, one.Message)
		// Whatever may have arrived isn't sent again.
		again := err != nil && !errors.Is(err, mail.ErrRefused) && !errors.Is(err, mail.ErrUnsure)
		if err != nil {
			slog.Warn("an email about missed messages was not sent", "again", again, "error", err)
		}
		s.settle(*person, one.ids, again)
	}
	return true, nil
}

// settle forgets messages, or lets them wait for another try. That happens even while
// the server stops.
func (s *Service) settle(person int64, ids []int64, again bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sql := "DELETE FROM missed_messages WHERE user_id = $1 AND message_id = ANY($2)"
	if again {
		sql = `WITH old AS (DELETE FROM missed_messages WHERE user_id = $1 AND message_id = ANY($2) AND noted < clock_timestamp() - interval '1 day')
			UPDATE missed_messages SET taken = NULL, tries = least(tries + 1, 10), due = clock_timestamp() + least(interval '1 minute' * power(3, tries), interval '1 hour')
			WHERE user_id = $1 AND message_id = ANY($2) AND noted >= clock_timestamp() - interval '1 day'`
	}
	if _, err := s.DB.Exec(ctx, sql, person, ids); err != nil {
		slog.Error("settle missed messages", "error", err)
	}
}

type email struct {
	mail.Message
	ids []int64
}

// message is one that someone missed.
type message struct {
	ID           int64
	Sender       string
	Content      string
	HTML         *string
	Version      *int32
	Channel      *int64
	Conversation *int64
	Name, Topic  *string
}

// write makes one email for each conversation, the least recent first.
func (s *Service) write(ctx context.Context, person int64, ids []int64) ([]email, error) {
	var to, language, token string
	var shows bool
	err := s.DB.QueryRow(ctx, `SELECT u.email::text, coalesce(u.language, ''), p.token,
			m.message_content_allowed_in_email_notifications AND coalesce((u.settings->>'message_content_in_email_notifications')::boolean, true)
		FROM users u JOIN email_people p USING (user_id) CROSS JOIN message_settings m WHERE u.user_id = $1`, person).Scan(&to, &language, &token, &shows)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, `SELECT m.message_id, u.display_name, m.content, m.rendered_content, m.rendered_content_version, m.channel_id, m.conversation_id, c.name, m.topic
		FROM messages m JOIN users u ON u.user_id = m.sender_id LEFT JOIN channels c USING (channel_id)
		WHERE m.message_id = ANY($1) AND m.message_id IN (SELECT may_read($2, $1)) ORDER BY m.message_id`, ids, person)
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[message])
	if err != nil {
		return nil, err
	}
	// What is gone since it was taken needs no email.
	if len(all) < len(ids) {
		s.settle(person, slices.DeleteFunc(slices.Clone(ids), func(id int64) bool {
			return slices.ContainsFunc(all, func(m message) bool { return m.ID == id })
		}), false)
	}
	places := map[string][]message{}
	order := []string{}
	for i := len(all) - 1; i >= 0; i-- {
		key := all[i].place()
		if places[key] == nil {
			order = append(order, key)
		}
		places[key] = append(places[key], all[i])
	}
	slices.Reverse(order)
	var out []email
	for _, key := range order {
		some := places[key] // the newest first
		slices.Reverse(some)
		one := email{Message: mail.Message{To: to, Language: language, Button: mail.Phrase{Key: "email.open"}, Stop: s.Site + "/email/stop/" + token,
			ID: fmt.Sprintf("missed-%d-%d", person, some[len(some)-1].ID), Thread: "conversation-" + short(fmt.Sprint(person, " ", key))}}
		for _, m := range some {
			one.ids = append(one.ids, m.ID)
		}
		link, title, err := s.about(ctx, person, some, shows)
		if err != nil {
			return nil, err
		}
		one.Link = s.Site + link
		if shows {
			one.Text = title
			if len(some) > mostQuoted {
				some = some[len(some)-mostQuoted:]
				one.Note = mail.Phrase{Key: "email.more"}
			}
			for _, m := range some {
				one.Quotes = append(one.Quotes, mail.Quote{Name: m.Sender, Text: plain(m.page())})
			}
		} else {
			one.Text = mail.Phrase{Key: "email.missed"}
		}
		if s.Mailbox != nil {
			one.Above = above
			if one.ReplyTo, err = s.replyTo(ctx, person, one.ids[len(one.ids)-1]); err != nil {
				return nil, err
			}
		}
		out = append(out, one)
	}
	return out, nil
}

func (m message) place() string {
	if m.Channel != nil {
		return fmt.Sprint("c", *m.Channel, " ", strings.ToLower(*m.Topic))
	}
	return fmt.Sprint("d", *m.Conversation)
}

func (m message) page() string {
	if m.HTML == nil || m.Version == nil || *m.Version <= 0 || slices.Contains(markup.Unsafe, *m.Version) {
		return messages.AsHTML(m.Content)
	}
	return *m.HTML
}

// about is the address of a conversation at its first missed message, and what its
// emails are called.
func (s *Service) about(ctx context.Context, person int64, some []message, shows bool) (link string, title mail.Phrase, err error) {
	first := some[0]
	if first.Channel != nil {
		topic := *some[len(some)-1].Topic
		query := url.Values{"near": {fmt.Sprint(first.ID)}}
		if shows { // the topic is something that people wrote
			query.Set("topic", topic)
		}
		link = fmt.Sprintf("/channel/%d?%s", *first.Channel, query.Encode())
		place := *first.Name
		if topic != "" {
			place += ", " + topic
		}
		return link, mail.Phrase{Key: "email.missedIn", Values: map[string]string{"place": place}}, nil
	}
	rows, err := s.DB.Query(ctx, `SELECT user_id, display_name FROM conversation_people JOIN users USING (user_id)
		WHERE conversation_id = $1 AND user_id <> $2 ORDER BY user_id`, *first.Conversation, person)
	if err != nil {
		return "", title, err
	}
	var ids, names []string
	var id int64
	var name string
	_, err = pgx.ForEachRow(rows, []any{&id, &name}, func() error {
		ids, names = append(ids, fmt.Sprint(id)), append(names, name)
		return nil
	})
	return fmt.Sprintf("/direct/%s?near=%d", strings.Join(ids, ","), first.ID), mail.Phrase{Key: "email.missedFrom", Values: map[string]string{"people": strings.Join(names, ", ")}}, err
}

func short(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:12])
}
