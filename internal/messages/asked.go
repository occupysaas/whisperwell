// Adapted from Zulip: zerver/lib/outgoing_webhook.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. An answer needs the rights of the bot, and is
// saved together with the end of the question.

package messages

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

// Command is how the name of a command looks that a bot can have.
var Command = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

var begins = regexp.MustCompile(`^/([A-Za-z0-9][A-Za-z0-9_-]{0,31})(?:\s|$)`)

// askBots notes which bots the message is for. named are those that it mentions.
func (m *message) askBots(ctx context.Context, tx pgx.Tx, named []int) error {
	command := ""
	if found := begins.FindStringSubmatch(m.content); found != nil {
		command = strings.ToLower(found[1])
	}
	if m.channel != nil && command == "" && len(named) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, "SELECT ask_bots($1, $2, $3)", m.id, named, command)
	return err
}

// ErrGone means that the message isn't there any more.
var ErrGone = errors.New("messages: the message is gone")

// Asked is a message that a bot hears of.
type Asked struct {
	Shown                 json.RawMessage // in Zulip's format
	Text                  string
	Channel, Conversation *int64
	ChannelName, Topic    string
	Sent                  int64
	Sender                int64
	SenderName            string
}

// own is a request of the server itself.
func own(ctx context.Context, site string, u auth.User) (*zulipapi.Call, error) {
	at, err := url.Parse(site)
	if err != nil {
		return nil, err
	}
	return &zulipapi.Call{Request: (&http.Request{Method: http.MethodPost, URL: at, Host: at.Host, Header: http.Header{}}).WithContext(ctx), User: u}, nil
}

// Asked reads a message for a bot, as it is now. The caller has made sure that the bot may
// hear of it.
func (s *Service) Asked(ctx context.Context, tx pgx.Tx, site string, id int64) (Asked, error) {
	c, err := own(ctx, site, auth.User{})
	if err != nil {
		return Asked{}, err
	}
	posts, err := fetch(ctx, tx, []int64{id})
	if err != nil {
		return Asked{}, err
	}
	if len(posts) == 0 {
		return Asked{}, ErrGone
	}
	p := posts[0]
	one := p.show(format{Domain: s.People.Domain(c), EmptyTopic: true})
	out := Asked{Text: p.content, Channel: p.channel, Conversation: p.conversation, Topic: p.topic, Sent: p.sent, Sender: p.sender.id, SenderName: p.sender.name}
	if p.channelName != nil {
		out.ChannelName = *p.channelName
	}
	out.Shown, err = json.Marshal(struct {
		shown
		Rendered string `json:"rendered_content"`
	}{one, one.page})
	return out, err
}

// Reply sends what a bot has to say where a message is now. done is part of the same change.
// An error of the API is the reason why the bot can't say it there.
func (s *Service) Reply(ctx context.Context, site string, bot auth.User, to int64, text string, done func(pgx.Tx) error) error {
	c, err := own(ctx, site, bot)
	if err != nil {
		return err
	}
	return s.People.Auth.Begin(ctx, func(tx pgx.Tx) error {
		var channel *int64
		var topic *string
		var all []int64
		err := tx.QueryRow(ctx, `SELECT channel_id, topic, ARRAY(SELECT user_id FROM conversation_people p WHERE p.conversation_id = m.conversation_id)
			FROM messages m WHERE message_id = $1`, to).Scan(&channel, &topic, &all)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrGone
		}
		if err != nil {
			return err
		}
		m := message{sender: bot.ID, client: "OutgoingWebhookResponse"}
		if channel != nil {
			_, _, err = s.toChannel(c, tx, &m, strconv.AppendInt(nil, *channel, 10), topic, text)
		} else {
			slices.Sort(all)
			raw, _ := json.Marshal(all)
			_, err = s.toPeople(c, tx, &m, raw, text)
		}
		if err != nil {
			return err
		}
		return done(tx)
	})
}
