package access

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/markup"
)

// Render looks up only the names in this message, with the same directory and
// channel visibility as the reader. A number never bypasses the directory.
func Render(ctx context.Context, tx pgx.Tx, reader int64, text string) (markup.Result, error) {
	q, err := markup.RequestsFor(ctx, text)
	if err != nil {
		return markup.Result{}, err
	}
	o := markup.Options{ByName: map[string]markup.User{}, ByID: map[int]markup.User{}, Groups: map[string]int{}, Channels: map[string]markup.ChannelInfo{}, Emoji: map[string]string{}, Pictures: map[string]markup.Picture{}}
	var channels []string
	for _, c := range q.Channels {
		channels = append(channels, c.Name)
	}
	rows, err := tx.Query(ctx, `SELECT 'user', user_id, display_name, NOT active FROM users
        WHERE server_bot IS NULL AND (user_id = ANY($3::bigint[]) OR lower(display_name) IN (SELECT lower(n) FROM unnest($2::text[]) n))
        UNION ALL SELECT 'group', group_id, name, false FROM groups
        WHERE NOT deactivated AND lower(name) IN (SELECT lower(n) FROM unnest($4::text[]) n)
        UNION ALL SELECT 'channel', channel_id, name, topics_policy = 'empty_topic_only' FROM channels JOIN channels_for($1) USING (channel_id)
        WHERE can_open AND NOT archived AND lower(name) IN (SELECT lower(n) FROM unnest($5::text[]) n)
        UNION ALL SELECT 'settings', user_id, '', coalesce((settings->>'translate_emoticons')::boolean, false) FROM users WHERE user_id = $1
        UNION ALL SELECT 'emoji ' || name, 0, path, false FROM realm_emoji WHERE NOT deactivated AND name = ANY($6)`,
		reader, q.People, q.IDs, q.Groups, channels, q.Emoji)
	if err != nil {
		return markup.Result{}, err
	}
	var kind, name string
	var id int
	var flag bool
	_, err = pgx.ForEachRow(rows, []any{&kind, &id, &name, &flag}, func() error {
		if own, ok := strings.CutPrefix(kind, "emoji "); ok {
			o.Emoji[own] = markup.EmojiPrefix + name
			return nil
		}
		key := strings.ToLower(name)
		switch kind {
		case "user":
			u := markup.User{ID: id, Name: name, Inactive: flag}
			o.ByID[id] = u
			if _, exists := o.ByName[key]; exists {
				u = markup.User{}
			}
			o.ByName[key] = u
		case "group":
			// Two names that differ only in capitals mean neither group.
			if _, exists := o.Groups[key]; exists {
				id = 0
			}
			o.Groups[key] = id
		case "channel":
			o.Channels[key] = markup.ChannelInfo{ID: id, OnlyUnnamed: flag}
		case "settings":
			o.Emoticons = flag
		}
		return nil
	})
	if err != nil {
		return markup.Result{}, err
	}
	if err := newest(ctx, tx, reader, q.Channels, o.Channels); err != nil {
		return markup.Result{}, err
	}
	// The parser looks up each spelling as written.
	for _, n := range q.People {
		o.ByName[n] = o.ByName[strings.ToLower(n)]
	}
	for _, n := range q.Groups {
		o.Groups[n] = o.Groups[strings.ToLower(n)]
	}
	for _, n := range channels {
		o.Channels[n] = o.Channels[strings.ToLower(n)]
	}
	if o.Pictures, err = pictures(ctx, tx, reader, q.Files); err != nil {
		return markup.Result{}, err
	}
	o.Linkifiers, err = Linkifiers(ctx, tx)
	if err != nil {
		return markup.Result{}, err
	}
	return markup.Render(ctx, text, o)
}

// pictures finds those with a preview that reader may open, by the paths as they were written.
func pictures(ctx context.Context, tx pgx.Tx, reader int64, files []string) (map[string]markup.Picture, error) {
	found := map[string]markup.Picture{}
	if len(files) == 0 {
		return found, nil
	}
	written := map[string][]string{}
	var paths []string
	for _, f := range files {
		if path, err := url.PathUnescape(f); err == nil && utf8.ValidString(path) && !strings.ContainsRune(path, 0) && !slices.Contains(written[path], f) {
			written[path] = append(written[path], f)
			paths = append(paths, path)
		}
	}
	rows, err := tx.Query(ctx, `SELECT f.path, p.width, p.height, f.mime_type FROM files f JOIN file_previews p ON p.file_id = f.id
        WHERE f.path = ANY($2) AND f.created_at IS NOT NULL AND may_open($1, f.id)`, reader, paths)
	if err != nil {
		return nil, err
	}
	var path string
	var one markup.Picture
	_, err = pgx.ForEachRow(rows, []any{&path, &one.Width, &one.Height, &one.Type}, func() error {
		for _, f := range written[path] {
			found[f] = one
		}
		return nil
	})
	return found, err
}

// newest finds the last message that reader may read in each topic, so that a link
// still finds the topic after it moved.
func newest(ctx context.Context, tx pgx.Tx, reader int64, links []markup.ChannelLink, channels map[string]markup.ChannelInfo) error {
	var ids []int
	var names, topics []string
	for _, l := range links {
		name := strings.ToLower(l.Name)
		if c := channels[name]; c.ID > 0 && l.Topic != "" {
			ids, names, topics = append(ids, c.ID), append(names, name), append(topics, l.Topic)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, `WITH mine AS MATERIALIZED (SELECT * FROM readable($1) WHERE channel_id = ANY($2::bigint[]))
        SELECT l.name, l.topic, m.message_id FROM unnest($2::bigint[], $3::text[], $4::text[]) l (id, name, topic)
        JOIN mine r ON r.channel_id = l.id CROSS JOIN LATERAL (
            SELECT message_id FROM messages WHERE channel_id = l.id AND lower(topic) = lower(l.topic)
                AND arrival > r.after AND (r.until IS NULL OR arrival <= r.until)
            ORDER BY message_id DESC LIMIT 1) m`, reader, ids, names, topics)
	if err != nil {
		return err
	}
	var name, topic string
	var id int
	_, err = pgx.ForEachRow(rows, []any{&name, &topic, &id}, func() error {
		c := channels[name]
		if c.With == nil {
			c.With = map[string]int{}
			channels[name] = c
		}
		c.With[topic] = max(c.With[topic], id)
		return nil
	})
	return err
}

// Linkifiers reads the rules once for a render or a page of topics.
func Linkifiers(ctx context.Context, tx pgx.Tx) ([]markup.Linkifier, error) {
	rows, err := tx.Query(ctx, "SELECT pattern,url_template FROM linkifiers ORDER BY position")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[markup.Linkifier])
}
