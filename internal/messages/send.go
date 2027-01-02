// Adapted from Zulip: zerver/views/message_send.py, zerver/actions/message_send.py,
// zerver/lib/addressee.py, zerver/lib/message.py, zerver/lib/recipient_users.py and
// zerver/lib/streams.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. The database decides who may send to a
// channel, after it has locked it, and nobody sends in someone else's name.

// Package messages sends messages and reads them back.
package messages

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/whisperwell/internal/access"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/files"
	"github.com/occupysaas/whisperwell/internal/markup"
	"github.com/occupysaas/whisperwell/internal/people"
	"github.com/occupysaas/whisperwell/internal/previews"
	"github.com/occupysaas/whisperwell/internal/store"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

// Service answers the operations for messages.
type Service struct {
	DB     *pgxpool.Pool
	People *people.Service
	// Files ties uploaded files to a message as it is sent. Nil skips that.
	Files *files.Service

	once     sync.Once
	searches chan struct{}
}

// Messages adds Zulip's operations for messages.
func (s *Service) Messages(a *zulipapi.API) {
	a.Handle("update-message", s.edit)
	a.Handle("delete-message", s.edit)
	a.Handle("delete-topic", s.deleteTopic)
	a.Handle("get-message-history", s.history)
	a.Handle("add-reaction", s.react)
	a.Handle("remove-reaction", s.react)
	a.Handle("change-poll", s.changePoll)
	a.Handle("render-message", s.preview)
	a.Handle("send-message", s.send)
	a.Handle("get-scheduled-messages", s.listScheduled)
	a.Handle("create-scheduled-message", s.schedule)
	a.Handle("update-scheduled-message", s.reschedule)
	a.Handle("delete-scheduled-message", s.unschedule)
	a.Handle("get-reminders", s.listReminders)
	a.Handle("create-message-reminder", s.remind)
	a.Handle("delete-reminder", s.unremind)
	a.Handle("get-drafts", s.listDrafts)
	a.Handle("create-drafts", s.addDrafts)
	a.Handle("edit-draft", s.changeDraft)
	a.Handle("delete-draft", s.deleteDraft)
	a.Handle("set-typing-status", s.typing)
	a.Handle("set-typing-status-for-message-edit", s.typingEdit)
	a.Handle("get-messages", s.list)
	a.Handle("check-messages-match-narrow", s.matches)
	a.Handle("get-message", s.get)
	a.Handle("get-stream-topics", s.topics)
	a.Handle("update-message-flags", s.flag)
	a.Handle("update-message-flags-for-narrow", s.flagNarrow)
	a.Handle("mark-all-as-read", s.readAll)
	a.Handle("mark-stream-as-read", s.readChannel)
	a.Handle("mark-topic-as-read", s.readTopic)
	a.Handle("get-read-receipts", s.receipts)
	a.Handle("update-user-topic", s.setTopic)
	a.Handle("mute-topic", s.muteTopic)
}

const hasMention = "f.flags && '{mentioned,group_mentioned,stream_wildcard_mentioned,topic_wildcard_mentioned}'"

const hasAlert = "'has_alert_word' = ANY(f.flags)"

// Live gives live events the messages that they are about, and what a program reads
// before them.
func (s *Service) Live(live *events.Service) {
	live.Messages = func(ctx context.Context, tx pgx.Tx, ids []int64) ([]*events.Message, error) {
		posts, err := fetch(ctx, tx, ids)
		if err != nil {
			return nil, err
		}
		byID := make(map[int64]*events.Message, len(posts))
		all := make([]*events.Message, len(posts))
		for i := range posts {
			p := posts[i] // a copy: memory may keep this one and not the others
			// Reactions and edits since then have events of their own.
			p.reactions, p.history = votes{}, nil
			p.submessages = slices.Clone(p.submessages[:min(1, len(p.submessages))])
			size := len(p.content) + p.htmlSize() + size(p.parts)
			for _, one := range p.submessages {
				size += len(one.Content) + 64
			}
			for _, link := range p.links {
				size += len(link.Text) + len(link.URL) + 32
			}
			all[i] = events.NewMessage(p.id, p.sender.id, p.channelName, p.topic, p.client, p.read, size, func(f format) any { return p.show(f) })
			all[i].MutedBy = p.mutedBy
			byID[p.id] = all[i]
		}
		rows, err := tx.Query(ctx, `SELECT message_id, user_id, flags FROM message_flags f WHERE message_id = ANY($1) AND (`+hasMention+` OR `+hasAlert+`)`, ids)
		if err != nil {
			return nil, err
		}
		var id, person int64
		var flags []string
		_, err = pgx.ForEachRow(rows, []any{&id, &person, &flags}, func() error {
			var sent []string
			for _, f := range textFlags {
				if slices.Contains(flags, f) {
					sent = append(sent, f)
				}
			}
			byID[id].SetMentions(person, wireFlags(sent))
			return nil
		})
		return all, err
	}
	s.liveFlags(live)
	live.Kind("reaction", readReaction)
	live.Kind("submessage", readPollEvent)
	live.Kind("update_message", readEdit)
	live.Kind("delete_message", readDeletion)
	live.Kind("typing", readTyping)
	live.Kind("typing_edit_message", readTypingEdit)
	s.liveTopics(live)
	liveScheduled(live)
	liveReminders(live)
	liveDrafts(live)
	live.State("message", func(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, _ events.Wishes, state map[string]any) error {
		var newest *int64
		if err := tx.QueryRow(ctx, "SELECT newest_received($1)", c.User.ID).Scan(&newest); err != nil {
			return err
		}
		state["max_message_id"] = int64(-1)
		if newest != nil {
			state["max_message_id"] = *newest
		}
		return nil
	})
}

const (
	// MaxTopic is how many characters a topic can have.
	MaxTopic  = 60
	maxPeople = 100

	// EmptyTopic stands for the topic without a name, for programs that don't know it.
	EmptyTopic = "general chat"
)

func (s *Service) send(c *zulipapi.Call) (any, error) {
	var in struct {
		Type    string          `json:"type"`
		To      json.RawMessage `json:"to"`
		Content string          `json:"content"`
		Topic   *string         `json:"topic"`
		Queue   *string         `json:"queue_id"`
		Local   *string         `json:"local_id"`
		Read    *bool           `json:"read_by_sender"`
	}
	if _, ok := c.Undocumented("to"); !ok && c.User.BotType != 0 {
		// Bots can have a channel for what they send without saying where.
		var id *int64
		if err := s.DB.QueryRow(c.Request.Context(), "SELECT sends_to FROM users WHERE user_id = $1", c.User.ID).Scan(&id); err != nil {
			return nil, err
		}
		if kind, _ := c.Undocumented("type"); id != nil && (kind == "channel" || kind == "stream") {
			c.Default("to", strconv.FormatInt(*id, 10))
		}
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	// Only programs that import may do this in Zulip, and nobody may here.
	_, sender := c.Undocumented("sender")
	if forged, _ := c.Undocumented("forged"); sender || forged == "yes" || forged == "true" {
		return nil, zulipapi.Fail("User not authorized for this query")
	}
	m := message{sender: c.User.ID, client: c.Client()}
	m.read = readBySender(m.client)
	if in.Read != nil {
		m.read = *in.Read
	}
	var url, link string
	err := s.People.Auth.Begin(c.Request.Context(), func(tx pgx.Tx) (err error) {
		if in.Type == "direct" || in.Type == "private" {
			url, err = s.toPeople(c, tx, &m, in.To, in.Content)
			link = url
		} else {
			url, link, err = s.toChannel(c, tx, &m, in.To, in.Topic, in.Content)
		}
		if err == nil && in.Queue != nil && in.Local != nil {
			err = events.Local(c.Request.Context(), tx, m.id, m.sender, *in.Queue, *in.Local)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	answer := map[string]any{"id": m.id, "message_url": url, "message_link": link}
	if m.policy != nil {
		answer["automatic_new_visibility_policy"] = *m.policy
	}
	return answer, nil
}

// Report sends what another tool has to say, as a webhook bot: to a channel by its name or
// number, or to the bot's owner.
func (s *Service) Report(r *http.Request, bot auth.User, in Report) error {
	c := &zulipapi.Call{Request: r, User: bot}
	m := message{sender: bot.ID, client: in.Client}
	return s.People.Auth.Begin(r.Context(), func(tx pgx.Tx) error {
		if in.Channel == "" {
			_, err := s.toPeople(c, tx, &m, fmt.Appendf(nil, "[%d]", bot.BotOwner), in.Text)
			return err
		}
		var to json.RawMessage
		if strings.Trim(in.Channel, "0123456789") != "" || len(in.Channel) > 18 {
			to, _ = json.Marshal(in.Channel)
		} else {
			id, _ := strconv.ParseInt(in.Channel, 10, 64) // JSON has no 007
			to = strconv.AppendInt(nil, id, 10)
		}
		if in.Record != "" {
			m.report = &in
		}
		_, _, err := s.toChannel(c, tx, &m, to, &in.Topic, in.Text)
		if errors.Is(err, errAgain) {
			return nil
		}
		if err != nil || in.Record == "" {
			return err
		}
		_, err = tx.Exec(r.Context(), `INSERT INTO reported_records (bot_id, channel_id, record, message_id, delivery) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (bot_id, channel_id, record) DO UPDATE SET message_id = excluded.message_id, delivery = excluded.delivery`, bot.ID, m.channel, in.Record, m.id, in.Delivery)
		return err
	})
}

// Report is what another tool has to say.
type Report struct {
	Client  string
	Channel string // its name or number. Without one, the owner of the bot gets it
	Topic   string
	Text    string
	// Record is what it's about, or empty. What follows about it goes to the same topic.
	Record string
	// Fixed is for one that stays in its topic.
	Fixed bool
	// Delivery is the tool's own number for it, or empty.
	Delivery string
}

// errAgain is a delivery that is there already.
var errAgain = errors.New("messages: the same delivery again")

// follow is the topic where the last message about the record is now. Nobody changes topics
// in the channel until the new one is saved, because the channel is locked.
func (in *Report) follow(ctx context.Context, tx pgx.Tx, bot, channel int64, topic string) (string, error) {
	if in.Fixed {
		in.Record += " in " + strings.ToLower(topic)
	}
	in.Record = fmt.Sprintf("%x", sha256.Sum256([]byte(in.Record)))
	// Two about the same record wait for each other.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended(concat_ws(' ', 'record', $1::bigint, $2::bigint, $3::text), 0))", bot, channel, in.Record); err != nil {
		return "", err
	}
	var now, delivery string
	err := tx.QueryRow(ctx, `SELECT m.topic, r.delivery FROM reported_records r JOIN messages m USING (message_id)
		WHERE r.bot_id = $1 AND r.channel_id = $2 AND r.record = $3 AND m.channel_id = $2`, bot, channel, in.Record).Scan(&now, &delivery)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return topic, nil
	case err != nil:
		return "", err
	case delivery != "" && delivery == in.Delivery:
		return "", errAgain
	case in.Fixed:
		return topic, nil
	}
	return now, nil
}

// message is one that is about to be saved.
type message struct {
	id                    int64
	channel, conversation *int64
	sender                int64
	topic                 *string
	content, client       string
	read                  bool // by the sender
	html                  string
	policy                *int    // what the sender now has for the topic, if that is new
	readers               []int64 // who has read it already, besides those who mute the sender
	resolution            bool    // a notice that the topic was resolved or not
	report                *Report // another tool says it about a record
	thread                *thread // it comes from a program for Slack
	parts                 Parts
}

// claim ties the files that the message links to, to it.
func (s *Service) claim(c *zulipapi.Call, tx pgx.Tx, m *message) error {
	if s.Files == nil {
		return nil
	}
	origin := ""
	if s.People != nil && s.People.Auth != nil && s.People.Auth.Origin != nil {
		origin = s.People.Auth.Origin(c.Request)
	}
	return s.Files.Claim(c.Request.Context(), tx, m.sender, m.id, m.html, origin)
}

func (m *message) save(ctx context.Context, tx pgx.Tx) error {
	r, err := render(ctx, tx, m.sender, m.content)
	if err != nil {
		return err
	}
	m.html = r.HTML
	err = tx.QueryRow(ctx, `INSERT INTO messages (channel_id, conversation_id, sender_id, topic, content, client, read_by_sender, rendered_content, rendered_content_version, muted_by, resolution_notice)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11) RETURNING message_id`, m.channel, m.conversation, m.sender, m.topic, m.content, m.client, m.read, r.HTML, markup.Version, m.readers, m.resolution).Scan(&m.id)
	if err == nil {
		err = store.IndexMessage(ctx, tx, m.id, m.topic, m.html)
	}
	if err == nil && (len(r.People)+len(r.Groups) > 0 || r.StreamWildcard || r.TopicWildcard) {
		err = m.mentions(ctx, tx, r, false)
	}
	if err == nil {
		_, err = tx.Exec(ctx, "SELECT mark_alerts($1)", m.id)
	}
	if err == nil {
		err = m.savePoll(ctx, tx)
	}
	if err == nil && len(m.parts.All) > 0 {
		err = m.parts.save(ctx, tx, m.id, m.sender, m.content)
	}
	if err == nil && len(r.Links) > 0 {
		err = previews.Want(ctx, tx, m.id, r.Links)
	}
	if err == nil {
		err = m.askBots(ctx, tx, slices.Collect(maps.Keys(r.People)))
	}
	return err
}

func (m *message) mentions(ctx context.Context, tx pgx.Tx, r markup.Result, editing bool) error {
	fn := "save_mentions"
	if editing {
		fn = "replace_mentions"
	}
	var denied string
	err := tx.QueryRow(ctx, "SELECT "+fn+"($1, $2, $3, $4, $5)", m.id, slices.Collect(maps.Keys(r.People)), slices.Collect(maps.Keys(r.Groups)), r.StreamWildcard, r.TopicWildcard).Scan(&denied)
	if err != nil {
		return err
	}
	switch denied {
	case "":
		return nil
	case "channel":
		return &zulipapi.Error{Code: "STREAM_WILDCARD_MENTION_NOT_ALLOWED", Message: "You do not have permission to use channel wildcard mentions in this channel."}
	case "topic":
		return &zulipapi.Error{Code: "TOPIC_WILDCARD_MENTION_NOT_ALLOWED", Message: "You do not have permission to use topic wildcard mentions in this topic."}
	}
	return zulipapi.Fail("You are not allowed to mention user group '" + strings.TrimPrefix(denied, "group:") + "'.")
}

func render(ctx context.Context, tx pgx.Tx, person int64, text string) (markup.Result, error) {
	r, err := access.Render(ctx, tx, person, text)
	if errors.Is(err, markup.ErrLimit) {
		err = zulipapi.Fail("Unable to render message")
	}
	return r, err
}

func (s *Service) preview(c *zulipapi.Call) (any, error) {
	var in struct {
		Content string `json:"content"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	ctx := c.Request.Context()
	var r markup.Result
	err := s.view(ctx, func(tx pgx.Tx) (err error) {
		r, err = render(ctx, tx, c.User.ID, in.Content)
		return err
	})
	return map[string]string{"rendered": r.HTML}, err
}

func cleanContent(text string) (string, error) {
	text = strings.TrimLeft(strings.TrimRightFunc(text, unicode.IsSpace), "\n")
	if text == "" {
		return "", zulipapi.Fail("Message must not be empty")
	}
	if strings.ContainsRune(text, 0) {
		return "", zulipapi.Fail("Message must not contain null bytes")
	}
	return markup.Content(text), nil
}

// cleanTopic is a topic as it's saved. Older programs have two names for the one
// without a name.
func cleanTopic(text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == EmptyTopic || text == "(no topic)" {
		return "", nil
	}
	if at := people.InvalidCharacter(text); at > 0 {
		return "", zulipapi.Fail(fmt.Sprintf("Invalid character in topic, at position %d!", at))
	}
	return markup.Cut(text, MaxTopic, "..."), nil
}

// channelName is a channel in a request: its number, or its name with or without
// quotes, and either in a list of one.
type channelName struct {
	id   int64
	name string
}

func readChannel(raw json.RawMessage) (channelName, error) {
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) == nil && list != nil {
		if len(list) != 1 {
			return channelName{}, zulipapi.Fail("Expected exactly one channel")
		}
		raw = list[0]
	}
	var to channelName
	if string(raw) == "null" || json.Unmarshal(raw, &to.id) != nil && json.Unmarshal(raw, &to.name) != nil {
		return channelName{}, zulipapi.Fail("Invalid data type for channel")
	}
	if to.id == 0 {
		to.name = strings.TrimSpace(to.name)
	}
	return to, nil
}

// missing is the answer for a channel that isn't there, and for one that whoever
// asks doesn't know of.
func (to channelName) missing() error {
	if to.name != "" {
		return &zulipapi.Error{Code: "STREAM_DOES_NOT_EXIST", Message: "Channel '" + to.name + "' does not exist", Data: map[string]any{"stream": to.name}}
	}
	return &zulipapi.Error{Code: "STREAM_DOES_NOT_EXIST", Message: fmt.Sprintf("Channel with ID '%d' does not exist", to.id), Data: map[string]any{"stream_id": to.id}}
}

func (s *Service) toChannel(c *zulipapi.Call, tx pgx.Tx, m *message, raw json.RawMessage, wanted *string, content string) (url, link string, err error) {
	to, err := readChannel(raw)
	if err != nil {
		return "", "", err
	}
	if wanted == nil {
		return "", "", zulipapi.Fail("Missing topic")
	}
	topic, err := cleanTopic(*wanted)
	if err != nil {
		return "", "", err
	}
	if m.content, err = cleanContent(content); err != nil {
		return "", "", err
	}
	if to.id == 0 && to.name == "" {
		return "", "", zulipapi.Fail("Channel name can't be empty.")
	}
	ctx := c.Request.Context()
	// Nobody turns off the sender, or the owner of a bot, until this is saved. People come
	// before channels, as when an account is turned off.
	if _, err := tx.Exec(ctx, `SELECT FROM users WHERE user_id = $1 OR user_id = (SELECT bot_owner_id FROM users WHERE user_id = $1)
		ORDER BY user_id FOR SHARE`, m.sender); err != nil {
		return "", "", err
	}
	// Nobody archives the channel or changes who is in it until this is saved.
	var id int64
	var name string
	err = tx.QueryRow(ctx, "SELECT channel_id, name FROM channels WHERE CASE WHEN $2 = '' THEN channel_id = $1 ELSE lower(name) = lower($2) END FOR SHARE",
		to.id, strings.ReplaceAll(to.name, "\x00", "\uFFFF")).Scan(&id, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", to.missing()
	}
	if err != nil {
		return "", "", err
	}
	if m.report != nil {
		if topic, err = m.report.follow(ctx, tx, m.sender, id, topic); err != nil {
			return "", "", err
		}
	}
	if m.thread != nil {
		if topic, err = m.thread.place(ctx, tx, m, id); err != nil {
			return "", "", err
		}
	}
	var why string
	var knows bool
	if err := tx.QueryRow(ctx, "SELECT why_not_send($1, $2, $3), EXISTS (SELECT FROM channels_for($1) WHERE channel_id = $2)", m.sender, id, topic).Scan(&why, &knows); err != nil {
		return "", "", err
	}
	switch why {
	case "":
	case "unknown":
		return "", "", to.missing()
	case "post", "topic", "no empty topic", "only empty topic":
		return "", "", refusal(why)
	default:
		// A bot whose owner is in the channel may not know its name.
		if !knows && to.name == "" {
			name = fmt.Sprint(id)
		}
		return "", "", zulipapi.Fail("Not authorized to send to channel '" + name + "'")
	}
	m.channel, m.topic = &id, &topic
	if err := m.save(ctx, tx); err != nil {
		return "", "", err
	}
	if err := s.claim(c, tx, m); err != nil {
		return "", "", err
	}
	if err := tx.QueryRow(ctx, "SELECT follow_mentions($1)", m.id).Scan(&m.policy); err != nil {
		return "", "", err
	}
	place := fmt.Sprint(id)
	if knows {
		place = markup.ChannelInHash(id, name)
	}
	url = fmt.Sprintf("%s/#narrow/channel/%s/topic/%s/near/%d", s.People.Auth.Origin(c.Request), place, markup.InHash(topic), m.id)
	if !knows {
		return url, url, nil
	}
	shown := topic
	if shown == "" {
		shown = EmptyTopic
	}
	return url, fmt.Sprintf("[#%s > %s @ 💬](%s)", markup.Label(name), markup.Label(shown), url), nil
}

// refusal is the error for what why_not_send says about a channel that someone is in.
func refusal(why string) error {
	about := func(text string) error {
		return &zulipapi.Error{Code: "BAD_REQUEST", Message: text, Data: map[string]any{"empty_topic_display_name": EmptyTopic}}
	}
	switch why {
	case "post":
		return zulipapi.Fail("You do not have permission to post in this channel.")
	case "topic":
		return zulipapi.Fail("You do not have permission to create new topics in this channel.")
	case "no empty topic":
		return about("Sending messages to the " + EmptyTopic + " is not allowed in this channel.")
	}
	return about("Only the " + EmptyTopic + " topic is allowed in this channel.")
}

// readPeople reads the people of a request: numbers or addresses in a list, or
// addresses with commas between them.
func readPeople(raw json.RawMessage) (ids []int64, addresses []string, err error) {
	var text string
	var list []json.RawMessage
	if json.Unmarshal(raw, &text) == nil && string(raw) != "null" {
		if json.Unmarshal([]byte(text), &map[string]any{}) == nil {
			return nil, nil, zulipapi.Fail("Invalid data type for recipients")
		}
		addresses = strings.Split(text, ",")
	} else if json.Unmarshal(raw, &list) != nil || list == nil {
		return nil, nil, zulipapi.Fail("Invalid data type for recipients")
	}
	for i, one := range list {
		var id int64
		var address string
		switch {
		case string(one) != "null" && json.Unmarshal(one, &id) == nil && addresses == nil:
			ids = append(ids, id)
		case string(one) != "null" && json.Unmarshal(one, &address) == nil && ids == nil:
			addresses = append(addresses, address)
		case i == 0:
			return nil, nil, zulipapi.Fail("Invalid data type for recipients")
		default:
			return nil, nil, zulipapi.Fail("Recipient lists may contain emails or user IDs, but not both.")
		}
	}
	for i := range addresses {
		addresses[i] = strings.TrimSpace(addresses[i])
	}
	return ids, slices.DeleteFunc(addresses, func(a string) bool { return a == "" }), nil
}

func (s *Service) toPeople(c *zulipapi.Call, tx pgx.Tx, m *message, raw json.RawMessage, content string) (url string, err error) {
	ids, addresses, err := readPeople(raw)
	if err != nil {
		return "", err
	}
	if len(ids)+len(addresses) == 0 {
		return "", zulipapi.Fail("Message must have recipients")
	}
	if len(ids)+len(addresses) > maxPeople {
		return "", zulipapi.Fail(fmt.Sprintf("A message can go to at most %d people at once.", maxPeople))
	}
	if m.content, err = cleanContent(content); err != nil {
		return "", err
	}
	ctx := c.Request.Context()
	for _, address := range addresses {
		id, err := s.People.ByAddress(ctx, tx, c, address)
		if err != nil {
			return "", err
		}
		if id == 0 {
			return "", zulipapi.Fail("Invalid email '" + address + "'")
		}
		ids = append(ids, id)
	}
	// Nobody turns one of them off until this is saved.
	var bot bool // the sender is one
	others := 0  // people other than the sender who aren't
	rows, err := tx.Query(ctx, "SELECT user_id, active, bot_type IS NOT NULL, email, email_visibility = 1 FROM users WHERE user_id = ANY($1) OR user_id = $2 ORDER BY user_id FOR SHARE", ids, m.sender)
	if err != nil {
		return "", err
	}
	known := map[int64]bool{}
	var id int64
	var active, isBot, everyone bool
	var email string
	var gone error
	_, err = pgx.ForEachRow(rows, []any{&id, &active, &isBot, &email, &everyone}, func() error {
		known[id] = true
		if !active {
			gone = zulipapi.Fail("'" + s.People.PublicEmail(c, id, email, everyone) + "' is no longer using Whisperwell.")
		}
		if id == m.sender {
			bot = isBot
		} else if !isBot {
			others++
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	for _, id := range ids {
		if !known[id] {
			return "", zulipapi.Fail(fmt.Sprintf("Invalid user ID %d", id))
		}
	}
	if gone != nil {
		return "", gone
	}
	ids = append(ids, m.sender)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if !bot && others > 0 {
		if err := mayWrite(ctx, tx, m.sender, ids); err != nil {
			return "", err
		}
	}
	if err := tx.QueryRow(ctx, "SELECT conversation_of($1)", ids).Scan(&m.conversation); err != nil {
		return "", err
	}
	if err := m.save(ctx, tx); err != nil {
		return "", err
	}
	if err := s.claim(c, tx, m); err != nil {
		return "", err
	}
	place := strings.ReplaceAll(strings.Trim(fmt.Sprint(ids), "[]"), " ", ",")
	if len(ids) > 2 {
		place += "-group"
	}
	return fmt.Sprintf("%s/#narrow/dm/%s/near/%d", s.People.Auth.Origin(c.Request), place, m.id), nil
}

// mayWrite checks the two permissions for conversations between people.
func mayWrite(ctx context.Context, tx pgx.Tx, sender int64, all []int64) error {
	var somebody, nobody, starts, started bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM unnest($2::bigint[]) AS id WHERE has_permission(id, 'direct_message_permission_group')),
			(SELECT direct_message_permission_group = system_group('role:nobody') FROM permissions),
			has_permission($1, 'direct_message_initiator_group'),
			EXISTS (SELECT FROM conversations JOIN messages USING (conversation_id) WHERE people = $2)`, sender, all).Scan(&somebody, &nobody, &starts, &started)
	switch {
	case err != nil:
		return err
	case nobody:
		return zulipapi.Fail("Direct messages are disabled in this organization.")
	case !somebody:
		return zulipapi.Fail("This conversation does not include any users who can authorize it.")
	case !starts && !started:
		return zulipapi.Fail("You do not have permission to initiate direct message conversations.")
	}
	return nil
}
