// Adapted from Zulip: zerver/views/message_fetch.py, zerver/lib/narrow.py,
// zerver/lib/message_cache.py, zerver/lib/topic.py and zerver/views/streams.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. What someone may read comes from one rule
// in the database, and nothing here gives more.

package messages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/access"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/markup"
	"github.com/occupysaas/whisperwell/internal/people"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

const (
	maxAtOnce = 5000
	// newest is a number after all messages, which programs know from Zulip.
	newest = 10000000000000000
)

// view runs a question that sees one state of the database, so nobody gets a new text
// of a message that they could only read before.
func (s *Service) view(ctx context.Context, question func(pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, question)
}

// anchor is where a list begins: a message, a time, or the first unread message.
type anchor struct {
	id     int64
	time   *time.Time
	unread bool
}

func readAnchor(sent, date *string, firstUnread bool) (anchor, error) {
	if firstUnread {
		return anchor{unread: true}, nil
	}
	if sent == nil {
		return anchor{}, zulipapi.Fail("Missing 'anchor' argument.")
	}
	switch *sent {
	case "oldest":
		return anchor{}, nil
	case "first_unread":
		return anchor{unread: true}, nil
	case "newest":
		return anchor{id: newest}, nil
	case "date":
		if date == nil {
			return anchor{}, zulipapi.Fail("Missing 'anchor_date' argument.")
		}
		for _, form := range []string{"2006-01-02T15:04:05Z07:00", "2006-01-02T15:04:05", "2006-01-02T15:04Z07:00", "2006-01-02T15:04", "2006-01-02"} {
			for _, text := range []string{*date, strings.Replace(*date, " ", "T", 1)} {
				if at, err := time.Parse(form, text); err == nil {
					return anchor{time: &at}, nil
				}
			}
		}
		return anchor{}, zulipapi.Fail("anchor_date is not an ISO 8601 datetime string")
	}
	id, err := strconv.ParseInt(strings.TrimSpace(*sent), 10, 64)
	if errors.Is(err, strconv.ErrRange) {
		err = nil // the nearest number that there is
	}
	if err != nil {
		return anchor{}, zulipapi.Fail("Invalid anchor")
	}
	return anchor{id: min(max(id, 0), newest)}, nil
}

// text is a value that programs send as text or as a number.
type text string

func (t *text) UnmarshalJSON(data []byte) error {
	var s string
	if json.Unmarshal(data, &s) != nil {
		s = string(data)
	}
	*t = text(s)
	return nil
}

func (s *Service) list(c *zulipapi.Call) (any, error) {
	in := struct {
		Anchor      *text    `json:"anchor"`
		Date        *string  `json:"anchor_date"`
		With        bool     `json:"include_anchor"`
		Before      int64    `json:"num_before"`
		After       int64    `json:"num_after"`
		Narrow      filters  `json:"narrow"`
		Gravatar    bool     `json:"client_gravatar"`
		Markdown    bool     `json:"apply_markdown"`
		FirstUnread bool     `json:"use_first_unread_anchor"`
		IDs         *[]int64 `json:"message_ids"`
		EmptyTopic  bool     `json:"allow_empty_topic_name"`
	}{With: true, Gravatar: true, Markdown: true}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	for name, n := range map[string]int64{"num_after": in.After, "num_before": in.Before} {
		if n < 0 {
			return nil, zulipapi.Fail(name + " is too small")
		}
	}
	wanted := min(in.Before, maxAtOnce+1) + min(in.After, maxAtOnce+1)
	var from anchor
	if in.IDs != nil {
		if in.Before > 0 || in.After > 0 || in.Anchor != nil || in.FirstUnread {
			const all = "num_before, num_after, anchor, message_ids, include_anchor, use_first_unread_anchor"
			return nil, &zulipapi.Error{Code: "BAD_REQUEST", Message: "Unsupported parameter combination: " + all, Data: map[string]any{"parameters": all}}
		}
		wanted = int64(len(*in.IDs))
	} else {
		var err error
		if from, err = readAnchor((*string)(in.Anchor), in.Date, in.FirstUnread); err != nil {
			return nil, err
		}
	}
	if wanted > maxAtOnce {
		return nil, zulipapi.Fail(fmt.Sprintf("Too many messages requested (maximum %d).", maxAtOnce))
	}
	if in.Before > 0 && in.After > 0 && !in.With {
		return nil, zulipapi.Fail("The anchor can only be excluded at an end of the range")
	}

	ctx, cancel := s.searchContext(c.Request.Context(), in.Narrow)
	defer cancel()
	answer := map[string]any{"history_limited": false}
	err := s.view(ctx, func(tx pgx.Tx) error {
		n, err := s.narrow(ctx, tx, c, in.Narrow)
		if err != nil {
			return err
		}
		var found page
		switch {
		case n.nothing && in.IDs != nil:
		case n.nothing:
			found = page{anchor: newest, oldest: true, newest: true}
		case in.IDs != nil:
			found.ids, err = n.among(ctx, tx, *in.IDs)
		default:
			found, err = n.page(ctx, tx, from, int(in.Before), int(in.After), in.With)
		}
		if err != nil {
			return err
		}
		if in.IDs == nil {
			answer["anchor"] = found.anchor
		}
		answer["found_anchor"], answer["found_oldest"], answer["found_newest"] = found.hasAnchor, found.oldest, found.newest
		list, err := s.read(ctx, tx, c, found.ids, format{Markdown: in.Markdown, Gravatar: in.Gravatar, EmptyTopic: in.EmptyTopic})
		answer["messages"] = list
		if err == nil && len(n.search) > 0 {
			err = n.highlight(ctx, tx, list)
		}
		return err
	})
	return answer, searchError(ctx, in.Narrow, err)
}

// page is a part of a list.
type page struct {
	ids                       []int64
	anchor                    int64
	hasAnchor, oldest, newest bool
}

func (n *narrow) page(ctx context.Context, tx pgx.Tx, from anchor, before, after int, with bool) (page, error) {
	p := page{anchor: from.id}
	if from.time != nil {
		var first *int64
		if err := tx.QueryRow(ctx, "SELECT message_id FROM messages WHERE sent_at >= $1 ORDER BY sent_at, message_id LIMIT 1", from.time).Scan(&first); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return p, err
		}
		var found []int64
		var err error
		if first != nil {
			found, err = n.find(ctx, tx, false, *first, 1)
		}
		if err == nil && len(found) == 0 {
			found, err = n.find(ctx, tx, true, newest, 1)
		}
		if err != nil {
			return p, err
		}
		if len(found) == 0 {
			p.anchor = newest
			return p, nil
		}
		p.anchor = found[0]
	}
	if from.unread {
		first := n.loud() // nobody wants to begin at a muted one
		first.unread = true
		found, err := first.find(ctx, tx, false, 0, 1)
		if err != nil {
			return p, err
		}
		if p.anchor = newest; len(found) > 0 {
			p.anchor = found[0]
		}
	}
	first, last := p.anchor == 0, p.anchor >= newest
	if last {
		after = 0
	}
	if first {
		p.oldest = true
	}
	if last {
		p.newest = true
	}
	older, newer := !first && before > 0, !last && after > 0
	var down, up []int64
	var err error
	var cutOlder bool
	n.cut = false
	if older {
		start, limit := p.anchor-1, before
		if !newer && with && !last {
			start, limit = p.anchor, before+1
		}
		if down, err = n.find(ctx, tx, true, start, limit); err != nil {
			return p, err
		}
		slices.Reverse(down)
		cutOlder, n.cut = n.cut, false
	}
	if newer {
		start, limit := p.anchor, after+1
		if !with {
			start, limit = p.anchor+1, after
		}
		if up, err = n.find(ctx, tx, false, start, limit); err != nil {
			return p, err
		}
	}
	if !older && !newer { // only the anchor itself
		if up, err = n.among(ctx, tx, []int64{p.anchor}); err != nil {
			return p, err
		}
	}
	// Without the anchor, one more message than asked for may have come.
	var less, more []int64
	for _, id := range append(down, up...) {
		switch {
		case id < p.anchor:
			less = append(less, id)
		case id > p.anchor:
			more = append(more, id)
		default:
			p.hasAnchor = true
		}
	}
	if before > 0 {
		less = less[max(0, len(less)-before):]
	}
	if after > 0 {
		more = more[:min(after, len(more))]
	}
	p.oldest = p.oldest || !cutOlder && len(less) < before
	p.newest = p.newest || !n.cut && len(more) < after
	p.ids = less
	if p.hasAnchor {
		p.ids = append(p.ids, p.anchor)
	}
	p.ids = append(p.ids, more...)
	return p, nil
}

// format is how a program wants its messages.
type format = events.Format

// shown is a message in Zulip's format.
type shown struct {
	*matches
	page        string
	History     *[]revision        `json:"edit_history,omitempty"`
	LastEdit    *int64             `json:"last_edit_timestamp,omitempty"`
	LastMove    *int64             `json:"last_moved_timestamp,omitempty"`
	ID          int64              `json:"id"`
	SenderID    int64              `json:"sender_id"`
	SenderName  string             `json:"sender_full_name"`
	SenderEmail string             `json:"sender_email"`
	SenderRealm string             `json:"sender_realm_str"`
	Avatar      *string            `json:"avatar_url"`
	Type        string             `json:"type"`
	ChannelID   *int64             `json:"stream_id,omitempty"`
	To          any                `json:"display_recipient"`
	RecipientID int64              `json:"recipient_id"`
	Topic       string             `json:"subject"`
	Content     string             `json:"content"`
	ContentType string             `json:"content_type"`
	IsMe        bool               `json:"is_me_message"`
	Timestamp   int64              `json:"timestamp"`
	Client      string             `json:"client"`
	Flags       []string           `json:"flags,omitzero"` // an event has them beside the message
	Reactions   votes              `json:"reactions"`
	Submessages []submessage       `json:"submessages"` // of a poll
	TopicLinks  []markup.TopicLink `json:"topic_links"`
	Parts       []Part             `json:"whisperwell_parts,omitempty"`

	raw string
}

// recipient is one of the people in a conversation.
type recipient struct {
	ID       int64  `json:"id"`
	Email    string `json:"email"`
	Name     string `json:"full_name"`
	Imported bool   `json:"is_mirror_dummy"`
}

// someone is a person whose address may be hidden.
type someone struct {
	id          int64
	name, email string
	everyone    bool // sees the address
}

// post is a message as it is in the database. It's the same for everyone.
type post struct {
	links                 []markup.TopicLink
	history               *[]revision
	lastEdit, lastMove    *int64
	id                    int64
	sender                someone
	server                bool    // the sender is the server's own bot
	picture               *string // the name of the one that the sender chose
	channel, conversation *int64
	channelName           *string
	people                []someone // of the conversation
	topic, content        string
	html                  *string // none if it couldn't be made, or isn't safe
	sent                  int64
	client                string
	read                  bool // by its sender, when it was sent
	mutedBy               []int64
	reactions             votes
	submessages           []submessage
	parts                 []Part
}

func (p *post) htmlSize() int {
	if p.html == nil {
		return 0
	}
	return len(*p.html)
}

// fetch returns these messages in the order of their numbers. The caller has made sure
// that whoever gets them may read them.
func fetch(ctx context.Context, tx pgx.Tx, ids []int64) ([]post, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `SELECT m.message_id, m.sender_id, u.display_name, u.email, u.email_visibility = 1, u.server_bot IS NOT NULL, `+people.PictureSQL+`,
			m.channel_id, c.name, m.conversation_id, coalesce(m.topic, ''), m.content, CASE WHEN m.rendered_content_version > 0 AND m.rendered_content_version <> ALL ($2) THEN m.rendered_content END, floor(extract(epoch FROM m.sent_at))::bigint, m.client, m.read_by_sender, m.muted_by, times.edited, times.moved,
			CASE WHEN m.last_edit_timestamp IS NOT NULL THEN
				CASE WHEN s.message_edit_history_visibility_policy <> 'none' THEN
 coalesce((SELECT jsonb_agg(jsonb_build_object(
 'user_id',editor,'timestamp',edited,
 'prev_stream',CASE WHEN new_channel IS NOT NULL THEN channel_id END,'stream',new_channel,
 'prev_topic',CASE WHEN new_topic IS NOT NULL THEN topic END,'topic',new_topic,
 'prev_content',CASE WHEN changed_content AND s.message_edit_history_visibility_policy='all' THEN content END,
 'prev_rendered_content',CASE WHEN changed_content AND s.message_edit_history_visibility_policy='all' AND rendered_content_version>0 AND rendered_content_version<>ALL($2) THEN rendered_content END)
 ORDER BY revision DESC) FROM message_history h WHERE h.message_id=m.message_id AND
 (s.message_edit_history_visibility_policy='all' OR new_topic IS NOT NULL OR new_channel IS NOT NULL)), '[]'::jsonb)
 END END
 FROM messages m CROSS JOIN message_settings s
 -- Resolving a topic is neither an edit nor a move.
 CROSS JOIN LATERAL (SELECT max(edited) FILTER (WHERE changed_content) AS edited,
 max(edited) FILTER (WHERE new_channel IS NOT NULL OR new_topic IS NOT NULL AND NOT CASE
 WHEN starts_with(topic,'✔ ') THEN topic='✔ '||new_topic AND NOT starts_with(new_topic,'✔ ')
 WHEN length(topic)<=58 THEN new_topic='✔ '||topic
 ELSE new_topic='✔ '||left(topic,55)||'...' END) AS moved
 FROM message_history h WHERE m.last_edit_timestamp IS NOT NULL AND h.message_id=m.message_id) times
 JOIN users u ON u.user_id = m.sender_id LEFT JOIN channels c ON c.channel_id = m.channel_id
		WHERE m.message_id = ANY($1) ORDER BY m.message_id`, ids, markup.Unsafe)
	if err != nil {
		return nil, err
	}
	conversations := map[int64][]someone{}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (p post, err error) {
		err = row.Scan(&p.id, &p.sender.id, &p.sender.name, &p.sender.email, &p.sender.everyone, &p.server, &p.picture, &p.channel, &p.channelName, &p.conversation, &p.topic, &p.content, &p.html, &p.sent, &p.client, &p.read, &p.mutedBy, &p.lastEdit, &p.lastMove, &p.history)
		if p.history != nil {
			for i, h := range *p.history {
				if h.Content != "" && h.HTML == "" {
					(*p.history)[i].HTML = AsHTML(h.Content)
				}
			}
		}
		if p.conversation != nil {
			conversations[*p.conversation] = nil
		}
		return p, err
	})
	if err == nil {
		err = loadReactions(ctx, tx, ids, all)
	}
	if err == nil {
		err = loadPolls(ctx, tx, ids, all)
	}
	if err == nil {
		var parts map[int64][]Part
		parts, err = loadParts(ctx, tx, ids)
		for i := range all {
			all[i].parts = parts[all[i].id]
		}
	}
	if err == nil {
		err = topicLinks(ctx, tx, all)
	}
	if err != nil || len(conversations) == 0 {
		return all, err
	}
	rows, err = tx.Query(ctx, `SELECT p.conversation_id, u.user_id, u.display_name, u.email, u.email_visibility = 1
		FROM conversation_people p JOIN users u USING (user_id) WHERE p.conversation_id = ANY($1) ORDER BY u.user_id`, slices.Collect(maps.Keys(conversations)))
	if err != nil {
		return nil, err
	}
	var conversation int64
	var one someone
	_, err = pgx.ForEachRow(rows, []any{&conversation, &one.id, &one.name, &one.email, &one.everyone}, func() error {
		conversations[conversation] = append(conversations[conversation], one)
		return nil
	})
	for i, p := range all {
		if p.conversation != nil {
			all[i].people = conversations[*p.conversation]
		}
	}
	return all, err
}

// show gives a message the form that a program wants, without flags.
func (p *post) show(f format) shown {
	m := shown{
		History: p.history, LastEdit: p.lastEdit, LastMove: p.lastMove,
		ID: p.id, SenderID: p.sender.id, SenderName: p.sender.name, SenderEmail: people.Address(f.Domain, p.sender.id, p.sender.email, p.sender.everyone),
		Type: "private", ChannelID: p.channel, Topic: p.topic, Content: p.content, ContentType: "text/x-markdown", IsMe: strings.HasPrefix(p.content, "/me "),
		Timestamp: p.sent, Client: p.client, Reactions: p.reactions, Submessages: p.submessages, TopicLinks: p.links, Parts: p.parts, raw: p.content,
	}
	// Also for programs that would ask Gravatar themselves.
	picture := people.Picture(p.sender.id, p.picture, false)
	m.Avatar = &picture
	if p.channel != nil {
		m.Type, m.To, m.RecipientID = "stream", *p.channelName, *p.channel*2
		if m.Topic == "" && !f.EmptyTopic {
			m.Topic = EmptyTopic
		}
	} else {
		m.RecipientID = *p.conversation*2 + 1
		to := make([]recipient, len(p.people))
		for i, one := range p.people {
			to[i] = recipient{ID: one.id, Name: one.name, Email: people.Address(f.Domain, one.id, one.email, one.everyone)}
		}
		m.To = to
	}
	if p.html != nil {
		m.page = *p.html
	} else {
		m.page = AsHTML(p.content)
	}
	if f.Markdown {
		m.ContentType = "text/html"
		m.Content = m.page
	}
	return m
}

// read returns these messages for the person who asks, who may read them.
func (s *Service) read(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, ids []int64, f format) ([]shown, error) {
	posts, err := fetch(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	mine, err := flags(ctx, tx, c.User.ID, ids)
	if err != nil {
		return nil, err
	}
	f.Domain = s.People.Domain(c)
	all := make([]shown, len(posts))
	for i := range posts {
		all[i] = posts[i].show(f)
		all[i].Flags = mine[posts[i].id]
	}
	return all, nil
}

var gaps = regexp.MustCompile(`\n[ \t]*\n\s*`)

// AsHTML escapes messages saved before formatting.
func AsHTML(text string) string {
	parts := gaps.Split(strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n")), -1)
	for i, part := range parts {
		parts[i] = "<p>" + strings.ReplaceAll(html.EscapeString(part), "\n", "<br>\n") + "</p>"
	}
	return strings.Join(parts, "\n")
}

func (s *Service) get(c *zulipapi.Call) (any, error) {
	in := struct {
		Markdown   bool `json:"apply_markdown"`
		EmptyTopic bool `json:"allow_empty_topic_name"`
	}{Markdown: true}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	ctx := c.Request.Context()
	var found []shown
	err := s.view(ctx, func(tx pgx.Tx) error {
		ids, err := access.Readable(ctx, tx, c.User.ID, []int64{c.ID("message_id")})
		if err != nil {
			return err
		}
		if found, err = s.read(ctx, tx, c, ids, format{Markdown: in.Markdown, EmptyTopic: in.EmptyTopic}); err == nil && len(found) == 0 {
			err = zulipapi.Fail("Invalid message(s)")
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"message": found[0], "raw_content": found[0].raw}, nil
}

func (s *Service) topics(c *zulipapi.Call) (any, error) {
	var in struct {
		EmptyTopic bool `json:"allow_empty_topic_name"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	type topic struct {
		Name  string `json:"name"`
		MaxID int64  `json:"max_id"`
	}
	var all []topic
	ctx := c.Request.Context()
	err := s.view(ctx, func(tx pgx.Tx) error {
		var open bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM channels_for($1) WHERE channel_id = $2 AND can_open)", c.User.ID, c.ID("stream_id")).Scan(&open); err != nil {
			return err
		}
		if !open {
			return zulipapi.Fail("Invalid channel ID")
		}
		// From one topic to the next in the index, and for each to its newest message in
		// each range, with the spelling of that message.
		const one = " AND lower(m.topic) = t.topic AND m.arrival <= coalesce(r.until, " + noEnd + ") ORDER BY m.message_id DESC LIMIT 1)"
		rows, err := tx.Query(ctx, `WITH RECURSIVE mine AS MATERIALIZED (SELECT after, until FROM readable($1) WHERE channel_id = $2),
			topics(topic) AS (
				(SELECT lower(topic) FROM messages WHERE channel_id = $2 ORDER BY lower(topic) LIMIT 1)
				UNION ALL
				SELECT (SELECT lower(m.topic) FROM messages m WHERE m.channel_id = $2 AND lower(m.topic) > t.topic ORDER BY lower(m.topic) LIMIT 1)
				FROM topics t WHERE t.topic IS NOT NULL
			)
			SELECT f.topic, f.message_id FROM topics t CROSS JOIN LATERAL (
				SELECT m.* FROM mine r CROSS JOIN LATERAL (
					(SELECT m.topic, m.message_id FROM messages m WHERE m.channel_id = $2 AND m.message_id > r.after AND m.message_id <= coalesce(r.until, `+noEnd+")"+one+`
					UNION ALL
					(SELECT m.topic, m.message_id FROM messages m WHERE m.channel_id = $2 AND m.arrival > m.message_id AND m.message_id <= r.after AND m.arrival > r.after`+one+`
				) m ORDER BY m.message_id DESC LIMIT 1
			) f WHERE t.topic IS NOT NULL ORDER BY f.message_id DESC`, c.User.ID, c.ID("stream_id"))
		if err != nil {
			return err
		}
		all, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (t topic, err error) {
			err = row.Scan(&t.Name, &t.MaxID)
			if t.Name == "" && !in.EmptyTopic {
				t.Name = EmptyTopic
			}
			return t, err
		})
		return err
	})
	return map[string]any{"topics": all}, err
}

func topicLinks(ctx context.Context, tx pgx.Tx, posts []post) error {
	byTopic := map[string][]markup.TopicLink{"": {}}
	var rules markup.Rules
	for i, p := range posts {
		links, ok := byTopic[p.topic]
		if !ok {
			if rules == nil {
				list, err := access.Linkifiers(ctx, tx)
				if err != nil {
					return err
				}
				rules, err = markup.CompileRules(list)
				if err != nil {
					return err
				}
			}
			var err error
			links, err = rules.TopicLinks(ctx, p.topic)
			if err != nil {
				return err
			}
			byTopic[p.topic] = links
		}
		posts[i].links = links
	}
	return nil
}
