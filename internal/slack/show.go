package slack

import (
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/mrkdwn"
)

// reactionName is what Slack calls an emoji.
func reactionName(name, code, kind string) string {
	if kind != "unicode_emoji" {
		return name
	}
	return mrkdwn.EmojiName(name, code)
}

// root is the message that a topic answers, and what is known of the answers.
type root struct {
	id      int64
	sent    time.Time
	sender  int64
	count   int // for those that are shown; for others only whether there are any
	last    int64
	lastAt  time.Time
	writers []int64
}

// show1 writes messages of a place in Slack's form, in the order of ids. It leaves out what
// the user may not read there, or not any more, besides their own.
func (c *call) show1(p place, ids []int64) ([]answer, error) {
	all, err := c.byID(p, ids, true)
	out := []answer{}
	for _, id := range ids {
		if m := all[id]; m != nil { // or it was just deleted or moved
			out = append(out, m)
		}
	}
	return out, err
}

func (c *call) byID(p place, ids []int64, counted bool) (map[int64]answer, error) {
	ctx, out := c.r.Context(), map[int64]answer{}
	if len(ids) == 0 {
		return out, nil
	}
	// All of it is from one moment, so that nobody reads what just moved elsewhere.
	tx, err := c.DB.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	rows, err := tx.Query(ctx, `SELECT m.message_id, m.sender_id, u.bot_type IS NOT NULL, u.display_name, m.sent_at, m.content, coalesce(m.topic, ''),
			(SELECT t.topic FROM slack_threads t WHERE t.message_id = m.message_id), CASE WHEN h.editor = m.sender_id OR s.message_edit_history_visibility_policy = 'all' THEN h.editor END, h.edited
		FROM messages m JOIN users u ON u.user_id = m.sender_id CROSS JOIN message_settings s
		LEFT JOIN LATERAL (SELECT editor, edited FROM message_history h WHERE h.message_id = m.message_id AND h.changed_content ORDER BY revision DESC LIMIT 1) h ON true
		WHERE m.message_id = ANY($1) AND CASE WHEN $4 THEN m.channel_id ELSE m.conversation_id END = $3
			AND (m.sender_id = $2 OR m.message_id IN (SELECT may_read($2, $1)))`, ids, c.user.ID, p.ID, p.people == nil)
	if err != nil {
		return nil, err
	}
	type line struct {
		id, sender     int64
		bot            bool
		name           string
		sent           time.Time
		content, topic string
		answers        *string
		editor, edited *int64
	}
	lines, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (l line, err error) {
		return l, row.Scan(&l.id, &l.sender, &l.bot, &l.name, &l.sent, &l.content, &l.topic, &l.answers, &l.editor, &l.edited)
	})
	if err != nil {
		return nil, err
	}
	var topics, texts []string
	ids = nil
	for _, l := range lines {
		ids = append(ids, l.id)
		if l.topic != "" {
			topics = append(topics, strings.ToLower(l.topic))
		} else if l.answers != nil {
			topics = append(topics, strings.ToLower(*l.answers))
		}
		texts = append(texts, strings.TrimPrefix(l.content, "/me "))
	}
	var counts []int64
	if counted { // the answers to each, which takes longer the more there are
		counts = ids
	}
	roots, err := c.roots(tx, p, topics, counts)
	if err != nil {
		return nil, err
	}
	reactions, err := c.reactions(tx, ids)
	if err != nil {
		return nil, err
	}
	attached, err := c.attached(tx, ids)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil { // the names need a connection too
		return nil, err
	}
	if texts, err = c.slack(texts); err != nil {
		return nil, err
	}
	for i, l := range lines {
		one := answer{"type": "message", "user": ID(Person, l.sender), "text": texts[i], "ts": TS(l.sent, l.id), "team": teamID}
		if l.bot {
			one["bot_id"], one["app_id"] = ID(Bot, l.sender), ID(App, l.sender)
		}
		if strings.HasPrefix(l.content, "/me ") {
			one["subtype"] = "me_message"
		}
		if l.edited != nil {
			edited := answer{"ts": TS(time.Unix(*l.edited, 0), 0)}
			if l.editor != nil {
				edited["user"] = ID(Person, *l.editor)
			}
			one["edited"] = edited
		}
		if all := attached[l.id]; all != nil {
			one["files"] = all
		}
		if all := reactions[l.id]; all != nil {
			one["reactions"] = all
		}
		key := strings.ToLower(l.topic)
		if l.answers != nil {
			key = strings.ToLower(*l.answers)
		}
		if r := roots[key]; r != nil && key != "" && r.count > 0 {
			one["thread_ts"] = TS(r.sent, r.id)
			if r.id == l.id {
				users := []string{}
				for _, id := range r.writers {
					users = append(users, ID(Person, id))
				}
				one["reply_count"], one["latest_reply"] = r.count, TS(r.lastAt, r.last)
				one["reply_users"], one["reply_users_count"] = users[:min(len(users), 5)], len(users)
			} else {
				one["parent_user_id"] = ID(Person, r.sender)
			}
		}
		out[l.id] = one
	}
	return out, nil
}

// roots finds the message that each topic answers, as far as the user may read. It counts the
// answers only to those that are shown, as a topic can have a million.
func (c *call) roots(tx pgx.Tx, p place, topics []string, shown []int64) (map[string]*root, error) {
	all := map[string]*root{}
	if p.people != nil || len(topics) == 0 {
		return all, nil
	}
	const may = `EXISTS (SELECT FROM mine r WHERE m.arrival > r.after AND (r.until IS NULL OR m.arrival <= r.until))`
	rows, err := tx.Query(c.r.Context(), `WITH mine AS MATERIALIZED (SELECT * FROM readable($1) WHERE channel_id = $2)
		SELECT w.topic, f.message_id, f.sent_at, f.sender_id, coalesce(s.n, x.answered::int), coalesce(s.last, 0), coalesce(l.sent_at, f.sent_at), coalesce(s.writers, '{}')
		FROM (SELECT DISTINCT unnest($3::text[]) AS topic) w
		LEFT JOIN LATERAL (SELECT m.message_id FROM slack_threads t JOIN messages m USING (message_id) WHERE t.channel_id = $2 AND lower(t.topic) = w.topic AND `+may+`) t ON true
		CROSS JOIN LATERAL (SELECT (`+firstAfter+`) AS id FROM (SELECT w.topic AS name, 0::bigint AS past) t) a
		JOIN messages f ON f.message_id = coalesce(t.message_id, a.id)
		CROSS JOIN LATERAL (SELECT (`+firstAfter+`) IS NOT NULL AS answered FROM (SELECT w.topic AS name, CASE WHEN t.message_id IS NULL THEN a.id ELSE 0 END AS past) t) x
		CROSS JOIN LATERAL (SELECT sum(g.n)::bigint AS n, max(g.last) AS last, array_agg(g.sender_id ORDER BY g.first) AS writers
			FROM (SELECT m.sender_id, count(*) AS n, min(m.message_id) AS first, max(m.message_id) AS last FROM messages m
				WHERE f.message_id = ANY($4) AND m.channel_id = $2 AND lower(m.topic) = w.topic AND m.message_id <> f.message_id AND `+may+` GROUP BY m.sender_id) g) s
		LEFT JOIN messages l ON l.message_id = s.last`, c.user.ID, p.ID, topics, shown)
	if err != nil {
		return nil, err
	}
	var topic string
	var r root
	_, err = pgx.ForEachRow(rows, []any{&topic, &r.id, &r.sent, &r.sender, &r.count, &r.last, &r.lastAt, &r.writers}, func() error {
		one := r
		r.writers = nil
		all[topic] = &one
		return nil
	})
	return all, err
}

func (c *call) reactions(tx pgx.Tx, ids []int64) (map[int64][]answer, error) {
	rows, err := tx.Query(c.r.Context(), `SELECT message_id, (array_agg(emoji_name ORDER BY reaction_id))[1], emoji_code, reaction_type, array_agg(user_id ORDER BY reaction_id)
		FROM reactions WHERE message_id = ANY($1) GROUP BY message_id, emoji_code, reaction_type ORDER BY min(reaction_id)`, ids)
	if err != nil {
		return nil, err
	}
	all := map[int64][]answer{}
	var id int64
	var name, code, kind string
	var people []int64
	_, err = pgx.ForEachRow(rows, []any{&id, &name, &code, &kind, &people}, func() error {
		users := []string{}
		for _, one := range people {
			users = append(users, ID(Person, one))
		}
		all[id] = append(all[id], answer{"name": reactionName(name, code, kind), "count": len(people), "users": users})
		return nil
	})
	return all, err
}
