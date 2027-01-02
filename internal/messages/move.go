// Adapted from Zulip: zerver/actions/message_edit.py, zerver/actions/message_delete.py,
// zerver/lib/streams.py, zerver/views/message_edit.py and zerver/lib/message.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go with history in PostgreSQL.

package messages

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/access"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/markup"
	"github.com/occupysaas/whisperwell/internal/store"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

type move struct {
	editRequest
	actor, id, from, to    int64
	oldTopic, topic, state string
	ids, followers         []int64
	readers                []int64 // of the two channels, who may read the messages now
	whole, existing        bool    // as far as the actor can see, for the notices
	saw                    []int64 // who set something for the old topic and could read some of ids, if its channel protects its history
	emptied, filled        bool    // whether the old topic has nothing left, and the new one had something
}

func (s *Service) move(ctx context.Context, tx pgx.Tx, in editRequest, user int64, m message, rev int64) error {
	x := move{editRequest: in, actor: user, id: m.id, from: *m.channel, to: *m.channel, oldTopic: *m.topic, topic: *m.topic}
	if in.Channel != nil {
		x.to = *in.Channel
	}
	if in.Topic != nil {
		x.topic, _ = cleanTopic(*in.Topic)
		switch {
		case !strings.HasPrefix(x.oldTopic, "✔ ") && strings.TrimSpace(*in.Topic) == "✔ "+x.oldTopic:
			x.state = "resolved"
		case strings.HasPrefix(x.oldTopic, "✔ ") && strings.TrimLeft(x.oldTopic, "✔ ") == x.topic:
			x.state = "unresolved"
		}
	}
	if err := x.selectMessages(ctx, tx); err != nil {
		return err
	}
	// Before they move, because that gives them a new arrival.
	if err := tx.QueryRow(ctx, `SELECT ARRAY(SELECT t.user_id FROM user_topics t JOIN channels c USING(channel_id)
 WHERE t.channel_id=$1 AND lower(t.topic)=lower($2) AND c.private AND NOT c.shared_history
 AND EXISTS(SELECT FROM messages o JOIN channel_times r ON r.channel_id=o.channel_id AND r.user_id=t.user_id
 WHERE o.message_id=ANY($3) AND o.arrival>r.after AND (r.until IS NULL OR o.arrival<=r.until)))`, x.from, x.oldTopic, x.ids).Scan(&x.saw); err != nil {
		return err
	}
	if err := x.save(ctx, tx, rev); err != nil {
		return err
	}
	if err := x.threads(ctx, tx); err != nil {
		return err
	}
	if x.from == x.to && strings.EqualFold(x.oldTopic, x.topic) {
		return nil
	}
	if x.state != "" && x.emptied {
		if err := tx.QueryRow(ctx, `SELECT ARRAY(SELECT user_id FROM user_topics WHERE channel_id=$1 AND lower(topic)=lower($2) AND policy=3)`, x.from, x.oldTopic).Scan(&x.followers); err != nil {
			return err
		}
	}
	if err := x.preferences(ctx, tx); err != nil {
		return err
	}
	return x.notes(ctx, tx, s)
}

func (x *move) preferences(ctx context.Context, tx pgx.Tx) error {
	// Following wins over unmuting. Muting survives only if both topics were muted.
	_, err := tx.Exec(ctx, `WITH chosen AS MATERIALIZED (
 SELECT user_id,coalesce(max(policy) FILTER(WHERE channel_id=$1 AND lower(topic)=lower($2)),0) a,
 coalesce(max(policy) FILTER(WHERE channel_id=$3 AND lower(topic)=lower($4)),0) b
 FROM user_topics WHERE channel_id=$1 AND lower(topic)=lower($2) OR channel_id=$3 AND lower(topic)=lower($4)
 GROUP BY user_id), prefs AS (
 -- Nobody must learn from their own settings of messages that they never could read. Only
 -- private channels with protected history have some.
 SELECT *, CASE WHEN user_id=$8 THEN $9::boolean
 WHEN $6::boolean AND (SELECT private AND NOT shared_history FROM channels WHERE channel_id=$3) THEN EXISTS(SELECT FROM messages o JOIN channel_times r ON r.channel_id=o.channel_id AND r.user_id=chosen.user_id
 WHERE o.channel_id=$3 AND lower(o.topic)=lower($4) AND o.message_id<>ALL($5) AND o.arrival>r.after AND (r.until IS NULL OR o.arrival<=r.until))
 ELSE $6::boolean END AS filled,
 CASE WHEN user_id=$8 THEN $10::boolean
 WHEN (SELECT private AND NOT shared_history FROM channels WHERE channel_id=$1) THEN user_id=ANY($11) AND NOT EXISTS(SELECT FROM messages o JOIN channel_times r ON r.channel_id=o.channel_id AND r.user_id=chosen.user_id
 WHERE o.channel_id=$1 AND lower(o.topic)=lower($2) AND o.arrival>r.after AND (r.until IS NULL OR o.arrival<=r.until))
 ELSE $7::boolean END AS emptied FROM chosen)
 SELECT CASE WHEN emptied THEN set_topic(user_id,$1,$2,0::smallint) END,
 CASE WHEN EXISTS(SELECT FROM may_read(user_id,ARRAY(SELECT message_id FROM messages WHERE message_id=ANY($5) ORDER BY arrival DESC LIMIT 1))) THEN
 set_topic(user_id,$3,$4,(CASE WHEN NOT filled THEN a WHEN greatest(a,b)>=2 THEN greatest(a,b) ELSE least(a,b) END)::smallint) END
 FROM prefs WHERE emptied OR user_id IN (
 SELECT sender_id FROM messages WHERE message_id=ANY($5)
 UNION SELECT user_id FROM reactions WHERE message_id=ANY($5)
 UNION SELECT sender_id FROM submessages WHERE message_id=ANY($5)
 UNION SELECT user_id FROM message_flags WHERE message_id=ANY($5) AND 'mentioned'=ANY(flags))
 ORDER BY user_id`, x.from, x.oldTopic, x.to, x.topic, x.ids, x.filled, x.emptied, x.actor, x.existing, x.whole, x.saw)
	if err != nil || x.emptied {
		return err
	}
	// A split can make the sender the first writer in a topic. For someone who never could
	// read what stays it isn't one, or they would learn that there is more.
	_, err = tx.Exec(ctx, `WITH author AS (
 SELECT u.user_id,CASE WHEN coalesce(settings->>'automatically_follow_topics_policy','3')='3' THEN 3
 WHEN s.muted AND settings->>'automatically_unmute_topics_in_muted_streams_policy'='3' THEN 2 END AS wanted
 FROM messages m JOIN users u ON u.user_id=m.sender_id
 LEFT JOIN subscriptions s ON s.channel_id=m.channel_id AND s.user_id=u.user_id AND s.active
 WHERE m.message_id=$1 AND u.bot_type IS NULL AND NOT ($4 AND u.user_id=$5)
 AND (NOT EXISTS(SELECT FROM channels WHERE channel_id=$6 AND private AND NOT shared_history) OR EXISTS(SELECT FROM messages o JOIN channel_times r ON r.channel_id=o.channel_id AND r.user_id=u.user_id
 WHERE o.channel_id=$6 AND lower(o.topic)=lower($7) AND o.arrival>r.after AND (r.until IS NULL OR o.arrival<=r.until)))
 AND EXISTS(SELECT FROM may_read(u.user_id,ARRAY[m.message_id]))
 AND NOT EXISTS(SELECT FROM messages o JOIN readable(u.user_id) r USING(channel_id)
 WHERE o.channel_id=$2 AND lower(o.topic)=lower($3) AND o.message_id<$1 AND o.arrival>r.after AND (r.until IS NULL OR o.arrival<=r.until)))
 SELECT set_topic(user_id,$2,$3,wanted::smallint) FROM author
 WHERE wanted>coalesce((SELECT policy FROM user_topics t WHERE t.user_id=author.user_id AND channel_id=$2 AND lower(topic)=lower($3)),0)`, x.id, x.to, x.topic, x.whole, x.actor, x.from, x.oldTopic)
	return err
}

func (x *move) selectMessages(ctx context.Context, tx pgx.Tx) error {
	var why, policy string
	var moveOut, rename, resolve, mod bool
	var within, between *int64
	err := tx.QueryRow(ctx, `SELECT why_not_send($1,$3,$4),b.topics_policy,
 runs_a OR has_permission($1,'can_move_messages_between_channels_group') OR is_in_group($1,a.can_move_messages_out_of_channel_group),
 runs_a OR runs_b OR has_permission($1,'can_move_messages_between_topics_group') OR is_in_group($1,a.can_move_messages_within_channel_group) OR is_in_group($1,b.can_move_messages_within_channel_group),
 has_permission($1,'can_resolve_topics_group') OR is_in_group($1,a.can_resolve_topics_group) OR is_in_group($1,b.can_resolve_topics_group),
 u.role<=300,move_messages_within_stream_limit_seconds,move_messages_between_streams_limit_seconds
 FROM channels a CROSS JOIN channels b CROSS JOIN message_settings CROSS JOIN users u
 CROSS JOIN LATERAL (SELECT u.role<=200 OR u.role<>600 AND is_in_group($1,a.can_administer_channel_group) AS runs_a,
 u.role<=200 OR u.role<>600 AND is_in_group($1,b.can_administer_channel_group) AS runs_b) q
 WHERE a.channel_id=$2 AND b.channel_id=$3 AND u.user_id=$1 AND NOT b.archived`, x.actor, x.from, x.to, x.topic).Scan(&why, &policy, &moveOut, &rename, &resolve, &mod, &within, &between)
	if err == pgx.ErrNoRows || why == "unknown" || why == "channel" {
		return zulipapi.Fail("Invalid channel ID")
	}
	if err != nil {
		return err
	}
	if x.Channel != nil && !moveOut {
		return zulipapi.Fail("You don't have permission to move this message")
	}
	if x.state != "" && !resolve {
		return zulipapi.Fail("You don't have permission to resolve topics in this channel.")
	}
	if x.state == "" && x.Topic != nil && !rename {
		return zulipapi.Fail("You don't have permission to edit this message")
	}
	if why == "post" && x.Channel != nil {
		return zulipapi.Fail("You do not have permission to post in this channel.")
	}
	if why == "topic" && x.state == "" {
		return zulipapi.Fail("You do not have permission to create new topics in this channel.")
	}
	if policy == "disable_empty_topic" && x.topic == "" || policy == "empty_topic_only" && x.topic != "" {
		msg := "Only the " + EmptyTopic + " topic is allowed in this channel."
		if x.topic == "" {
			msg = "Sending messages to the " + EmptyTopic + " is not allowed in this channel."
		}
		return &zulipapi.Error{Code: "BAD_REQUEST", Message: msg, Data: map[string]any{"empty_topic_display_name": EmptyTopic}}
	}
	var limit *int64
	if x.Channel != nil {
		limit = between
	}
	if x.Topic != nil && x.state == "" && within != nil && (limit == nil || *within <= *limit) {
		limit = within
	}
	if mod || x.state != "" && x.Mode == "change_all" {
		limit = nil
	}
	var allowed []int64
	var total int
	err = tx.QueryRow(ctx, `WITH visible AS MATERIALIZED (SELECT m.message_id,m.sent_at FROM messages m JOIN readable($1) r USING(channel_id)
 WHERE m.channel_id=$2 AND lower(m.topic)=lower($3) AND m.arrival>r.after AND (r.until IS NULL OR m.arrival<=r.until)),
 selected AS (SELECT *, $6::bigint IS NULL OR extract(epoch FROM now()-sent_at)<=$6::bigint+20 AS recent FROM visible
 WHERE message_id=$4 OR $5='change_all' OR ($5='change_later' AND message_id>$4))
 SELECT array_agg(message_id ORDER BY message_id),array_agg(message_id ORDER BY message_id) FILTER(WHERE recent),(SELECT count(*) FROM visible),
 EXISTS(SELECT FROM messages m JOIN readable($1) r USING(channel_id) WHERE m.channel_id=$7 AND lower(m.topic)=lower($8)
 AND m.arrival>r.after AND (r.until IS NULL OR m.arrival<=r.until)),
 NOT EXISTS(SELECT FROM messages m WHERE m.channel_id=$2 AND lower(m.topic)=lower($3) AND NOT EXISTS(SELECT FROM selected o WHERE o.message_id=m.message_id)),
 EXISTS(SELECT FROM messages m WHERE m.channel_id=$7 AND lower(m.topic)=lower($8)) FROM selected`, x.actor, x.from, x.oldTopic, x.id, x.Mode, limit, x.to, x.topic).Scan(&x.ids, &allowed, &total, &x.existing, &x.emptied, &x.filled)
	if err != nil {
		return err
	}
	x.whole = len(x.ids) == total
	if len(allowed) == len(x.ids) {
		return nil
	}
	if x.Mode == "change_all" {
		if len(allowed) == 0 {
			return zulipapi.Fail("The time limit for moving this topic has passed.")
		}
		return &zulipapi.Error{Code: "MOVE_MESSAGES_TIME_LIMIT_EXCEEDED", Message: fmt.Sprintf("You only have permission to move the %d/%d most recent messages in this topic.", len(allowed), total), Data: map[string]any{"first_message_id_allowed_to_move": allowed[0], "total_messages_in_topic": total, "total_messages_allowed_to_move": len(allowed)}}
	}
	if limit == between {
		return zulipapi.Fail("The time limit for editing this message's channel has passed")
	}
	return zulipapi.Fail("The time limit for editing this message's topic has passed.")
}

func (x *move) save(ctx context.Context, tx pgx.Tx, rev int64) error {
	var topic *string
	if x.Topic != nil {
		topic = &x.topic
	}
	if _, err := tx.Exec(ctx, "SELECT message_id FROM messages WHERE message_id=ANY($1) ORDER BY message_id FOR UPDATE", x.ids); err != nil {
		return err
	}
	if x.Channel != nil {
		if err := x.before(ctx, tx); err != nil {
			return err
		}
	}
	var stamp int64
	err := tx.QueryRow(ctx, `SELECT coalesce((SELECT edited FROM message_history WHERE revision=$1),floor(extract(epoch FROM clock_timestamp()))::bigint)`, rev).Scan(&stamp)
	if err != nil {
		return err
	}
	batch := &pgx.Batch{}
	batch.Queue(`UPDATE message_history SET move_id=txid_current(),new_channel=$2,new_topic=$3 WHERE revision=$1`, rev, x.Channel, topic)
	batch.Queue(`INSERT INTO message_history(message_id,editor,edited,channel_id,topic,content,rendered_content,rendered_content_version,new_channel,new_topic,changed_content,move_id)
 SELECT message_id,$2,$3,channel_id,topic,content,coalesce(rendered_content,''),coalesce(rendered_content_version,0),$4,$5,false,txid_current() FROM messages
 WHERE message_id=ANY($1) AND ($6::bigint=0 OR message_id<>$7)`, x.ids, x.actor, stamp, x.Channel, topic, rev, x.id)
	batch.Queue(`UPDATE messages SET channel_id=$2,topic=coalesce($3,topic),last_edit_timestamp=$4 WHERE message_id=ANY($1)`, x.ids, x.to, topic, stamp)
	if err = tx.SendBatch(ctx, batch).Close(); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT message_id,topic,content,CASE WHEN rendered_content_version>0 AND rendered_content_version<>ALL($2) THEN rendered_content END FROM messages WHERE message_id=ANY($1)`, x.ids, markup.Unsafe)
	if err != nil {
		return err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct {
		ID          int64
		Topic, Text string
		Page        *string
	}])
	if err != nil {
		return err
	}
	batch = &pgx.Batch{}
	for _, p := range items {
		if p.Page == nil {
			html := AsHTML(p.Text)
			p.Page = &html
		}
		store.QueueIndex(batch, p.ID, &p.Topic, *p.Page)
	}
	if err = tx.SendBatch(ctx, batch).Close(); err != nil {
		return err
	}
	// Whoever is in the channel and may read any of them may read the one that arrived last.
	err = tx.QueryRow(ctx, `SELECT ARRAY(SELECT user_id FROM windows($1,ARRAY(SELECT DISTINCT user_id FROM subscriptions WHERE active AND channel_id IN ($1,$2)))
 WHERE (SELECT max(arrival) FROM messages WHERE message_id=ANY($3))<@arrivals ORDER BY user_id)`, x.to, x.from, x.ids).Scan(&x.readers)
	if err != nil {
		return err
	}
	if x.Channel != nil {
		if err = x.after(ctx, tx); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO events(kind,object_id,property,about,people)
 VALUES('update_message',$1,$2,ARRAY[txid_current()]||$3::bigint[],$4)`, x.id, x.Mode, x.ids, x.readers)
	return err
}

func readMove(ctx context.Context, tx pgx.Tx, to *events.Reader, c events.Change) ([]map[string]any, error) {
	ids, err := access.Readable(ctx, tx, to.ID, c.About[1:])
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	slices.Sort(ids)
	if !slices.Contains(ids, c.Object) {
		c.Object = ids[0]
	}
	var editor, stamp, from, dest, revision int64
	var old, topic, name string
	var changed bool
	err = tx.QueryRow(ctx, `SELECT h.editor,h.edited,h.channel_id,m.channel_id,h.topic,m.topic,CASE WHEN EXISTS(SELECT FROM channels_for($3) f WHERE f.channel_id=h.channel_id AND f.can_open) THEN c.name ELSE '' END,h.changed_content,h.revision FROM message_history h JOIN messages m USING(message_id) JOIN channels c ON c.channel_id=h.channel_id WHERE h.message_id=$1 AND h.move_id=$2`, c.Object, c.About[0], to.ID).Scan(&editor, &stamp, &from, &dest, &old, &topic, &name, &changed, &revision)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	mine, err := flags(ctx, tx, to.ID, []int64{c.Object})
	if err != nil {
		return nil, err
	}
	body := map[string]any{}
	if changed {
		c.About = []int64{revision}
		list, err := readEdit(ctx, tx, to, c)
		if err != nil {
			return nil, err
		}
		body = list[0]
	}
	if !to.EmptyTopic {
		if old == "" {
			old = EmptyTopic
		}
		if topic == "" {
			topic = EmptyTopic
		}
	}
	body["user_id"], body["edit_timestamp"], body["message_id"], body["message_ids"] = editor, stamp, c.Object, ids
	body["stream_id"], body["stream_name"], body["orig_subject"], body["propagate_mode"] = from, name, old, c.Property
	body["flags"], body["rendering_only"] = mine[c.Object], false
	if dest != from {
		body["new_stream_id"] = dest
	}
	if topic != old {
		posts := []post{{topic: topic}}
		if err := topicLinks(ctx, tx, posts); err != nil {
			return nil, err
		}
		body["subject"], body["topic_links"] = topic, posts[0].links
	}
	return []map[string]any{body}, nil
}

// before remembers who could read the messages, and who hadn't read them, for all the
// people in the same situation at once. Without that, a topic of thousands of messages
// among thousands of people would block its channels for minutes.
func (x *move) before(ctx context.Context, tx pgx.Tx) error {
	batch := &pgx.Batch{}
	batch.Queue(`SELECT FROM readers WHERE user_id IN (SELECT user_id FROM subscriptions WHERE active AND channel_id IN ($1,$2)) ORDER BY user_id FOR UPDATE`, x.from, x.to)
	batch.Queue(`CREATE TEMP TABLE moving ON COMMIT DROP AS WITH everyone AS MATERIALIZED (
 SELECT user_id,bool_or(channel_id=$1) AS joined FROM subscriptions s JOIN users u USING(user_id) WHERE s.active AND u.active AND channel_id IN ($1,$2) GROUP BY user_id
 ), alike AS (
 SELECT array_agg(e.user_id) AS people,e.joined,w.arrivals,r.ranges FROM everyone e
 LEFT JOIN windows($1,ARRAY(SELECT user_id FROM everyone)) w USING(user_id)
 LEFT JOIN LATERAL (SELECT range_agg(int8range(first,last,'[]'))*int8multirange(int8range($4,$5,'[]')) AS ranges FROM read_ranges r
 WHERE e.joined AND r.user_id=e.user_id AND r.place=$1*2 AND r.last>=$4 AND r.first<=$5) r ON true
 GROUP BY e.joined,w.arrivals,r.ranges)
 SELECT people,seen,CASE WHEN joined THEN ARRAY(SELECT id FROM unnest(seen) id WHERE (id<@ranges) IS NOT TRUE) ELSE '{}' END AS unread
 FROM alike CROSS JOIN LATERAL (SELECT ARRAY(SELECT message_id FROM messages WHERE message_id=ANY($3) AND arrival<@arrivals ORDER BY message_id) AS seen) s`,
		x.from, x.to, x.ids, x.ids[0], x.ids[len(x.ids)-1])
	return tx.SendBatch(ctx, batch).Close()
}

// after gives everyone the read state that they had, in the new channel. All the messages
// arrived there just now, so whoever may read one of them may read them all.
func (x *move) after(ctx context.Context, tx pgx.Tx) error {
	batch := &pgx.Batch{}
	batch.Queue(`INSERT INTO events(kind,object_id,about,note,people)
 SELECT 'delete_message',id,ARRAY[$1::bigint],$2,lost
 FROM moving CROSS JOIN LATERAL (SELECT array_agg(p) AS lost FROM unnest(people) p WHERE p<>ALL($3)) l CROSS JOIN LATERAL unnest(seen) id
 WHERE lost IS NOT NULL ORDER BY id`, x.from, x.oldTopic, x.readers)
	// Ranges cover all numbers up to the messages beside them, so that they stay few.
	batch.Queue(`CREATE TEMP TABLE moved_ranges ON COMMIT DROP AS WITH cells AS MATERIALIZED (
 SELECT id,int8range(coalesce((SELECT max(message_id) FROM messages WHERE channel_id=$1 AND message_id<id)+1,id),
 coalesce((SELECT min(message_id) FROM messages WHERE channel_id=$1 AND message_id>id),id+1)) AS cell FROM unnest($2::bigint[]) id
 ), alike AS MATERIALIZED (
 SELECT people,coalesce(range_agg(cell) FILTER (WHERE u.id IS NULL),'{}') AS known,coalesce(range_agg(cell) FILTER (WHERE u.id IS NOT NULL),'{}') AS new
 FROM moving CROSS JOIN cells c LEFT JOIN LATERAL unnest(unread) u(id) ON u.id=c.id GROUP BY moving.ctid,people
 ), ends AS MATERIALIZED (SELECT min(lower(cell)) AS first,max(upper(cell)) AS last FROM cells)
 SELECT s.user_id,o.firsts,coalesce(o.ranges,'{}')+a.known-a.new AS ranges
 FROM alike a CROSS JOIN ends CROSS JOIN LATERAL unnest(a.people) p JOIN subscriptions s ON s.user_id=p AND s.channel_id=$1 AND s.active
 CROSS JOIN LATERAL (SELECT array_agg(r.first) AS firsts,range_agg(int8range(r.first,r.last,'[]')) AS ranges FROM read_ranges r
 WHERE r.user_id=p AND r.place=$1*2 AND r.last>=ends.first-1 AND r.first<=ends.last) o`, x.to, x.ids)
	// A batch is checked before it runs, so the table has to be there for the next one.
	if err := tx.SendBatch(ctx, batch).Close(); err != nil {
		return err
	}
	batch = &pgx.Batch{}
	batch.Queue(`DELETE FROM read_ranges r USING moved_ranges m WHERE r.user_id=m.user_id AND r.place=$1*2 AND r.first=ANY(m.firsts)`, x.to)
	batch.Queue(`INSERT INTO read_ranges SELECT user_id,$1*2,lower(r),upper(r)-1 FROM moved_ranges CROSS JOIN LATERAL unnest(ranges) r`, x.to)
	batch.Queue(`DELETE FROM message_flags WHERE message_id=ANY($1) AND user_id IN (
 SELECT user_id FROM (SELECT DISTINCT user_id FROM message_flags WHERE message_id=ANY($1)) f WHERE NOT EXISTS(SELECT FROM may_read(user_id,$1[1:1])))`, x.ids)
	return tx.SendBatch(ctx, batch).Close()
}

func (x *move) notes(ctx context.Context, tx pgx.Tx, s *Service) error {
	var bot int64
	if err := tx.QueryRow(ctx, "SELECT user_id FROM users WHERE server_bot='notices'").Scan(&bot); err != nil {
		return err
	}
	send := func(ch int64, topic, text string, resolution bool) error {
		note := message{sender: bot, channel: &ch, topic: &topic, content: text, client: "Whisperwell", resolution: resolution}
		err := tx.QueryRow(ctx, `SELECT ARRAY(SELECT u.user_id FROM users u JOIN subscriptions s USING(user_id) LEFT JOIN user_topics t ON t.channel_id=s.channel_id AND t.user_id=u.user_id AND lower(t.topic)=lower($3)
 WHERE s.active AND u.active AND s.channel_id=$2 AND (u.user_id=$1 OR $4 AND CASE coalesce(settings->>'resolved_topic_notice_auto_read_policy','except_followed')
 WHEN 'always' THEN true WHEN 'never' THEN false ELSE CASE WHEN $5::bigint[] IS NULL THEN t.policy IS DISTINCT FROM 3 ELSE NOT u.user_id=ANY($5) END END))`, x.actor, ch, topic, resolution, x.followers).Scan(&note.readers)
		if err != nil {
			return err
		}
		return note.save(ctx, tx)
	}
	actor := fmt.Sprintf("@_**|%d**", x.actor)
	if x.state != "" && x.Channel == nil && x.Content == nil {
		// Undoing a resolution within a minute removes the last notice.
		var last message
		err := tx.QueryRow(ctx, `SELECT message_id FROM (SELECT message_id,resolution_notice,sent_at FROM messages
 WHERE channel_id=$1 AND lower(topic)=lower($2) ORDER BY message_id DESC LIMIT 1) m
 WHERE resolution_notice AND sent_at>=now()-interval '60 seconds' AND EXISTS(SELECT FROM may_read($3,ARRAY[message_id]))`, x.to, x.topic, x.actor).Scan(&last.id)
		if err == nil {
			last.channel = &x.to
			if err = s.remove(ctx, tx, x.actor, last); err != nil {
				return err
			}
		} else if err != pgx.ErrNoRows {
			return err
		} else if err := send(x.to, x.topic, actor+" has marked this topic as "+x.state+".", true); err != nil {
			return err
		}
	}
	location := func(id int64, topic string) string {
		if topic == "" {
			topic = EmptyTopic
		}
		return fmt.Sprintf("[channel %d, topic](#narrow/channel/%d/topic/%s)", id, id, markup.InHash(topic))
	}
	count := fmt.Sprintf("%d messages were", len(x.ids))
	if len(x.ids) == 1 {
		count = "A message was"
	}
	if x.New && (x.Channel != nil || x.state == "") {
		what := count
		if x.whole && !x.existing {
			what = "This topic was"
		}
		if err := send(x.to, x.topic, what+" moved here from "+location(x.from, x.oldTopic)+" by "+actor+".", false); err != nil {
			return err
		}
	}
	if x.Old {
		what := count + " moved from this topic"
		if x.whole {
			what = "This topic was moved"
		}
		return send(x.from, x.oldTopic, what+" to "+location(x.to, x.topic)+" by "+actor+".", false)
	}
	return nil
}
