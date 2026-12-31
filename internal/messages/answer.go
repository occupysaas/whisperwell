package messages

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

// Answer writes in the conversation of a message, as if the person had sent it in the
// app. A *zulipapi.Error says why they may not.
func (s *Service) Answer(ctx context.Context, tx pgx.Tx, person, about int64, site, client, text string) error {
	at, err := url.Parse(site)
	if err != nil {
		return err
	}
	request := (&http.Request{Method: http.MethodPost, URL: at, Host: at.Host, Header: http.Header{}}).WithContext(ctx)
	c := &zulipapi.Call{Request: request, User: auth.User{ID: person}}
	m := message{sender: person, client: client, read: true}
	var channel *int64
	var topic *string
	var people []int64
	var active bool
	err = tx.QueryRow(ctx, `SELECT m.channel_id, m.topic, ARRAY(SELECT p.user_id FROM conversation_people p WHERE p.conversation_id = m.conversation_id ORDER BY 1),
		(SELECT active FROM users WHERE user_id = $2) AND m.message_id IN (SELECT may_read($2, ARRAY[$1::bigint])) FROM messages m WHERE m.message_id = $1`, about, person).Scan(&channel, &topic, &people, &active)
	if err != nil {
		return err
	}
	if !active {
		return zulipapi.Fail("Invalid message(s)")
	}
	var to any = people
	if channel != nil {
		to = *channel
	}
	raw, err := json.Marshal(to)
	if err != nil {
		return err
	}
	if channel != nil {
		_, _, err = s.toChannel(c, tx, &m, raw, topic, text)
	} else {
		_, err = s.toPeople(c, tx, &m, raw, text)
	}
	if err != nil || channel == nil {
		return err
	}
	// If the conversation moved in the meantime, all this is undone and tried again.
	var same bool
	if err := tx.QueryRow(ctx, "SELECT channel_id = $2 AND topic = $3 FROM messages WHERE message_id = $1", about, channel, topic).Scan(&same); err != nil {
		return err
	}
	if !same {
		return errors.New("the conversation moved while an answer was written")
	}
	return nil
}
