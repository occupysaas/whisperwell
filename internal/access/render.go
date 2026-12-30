package access

import (
	"context"
	"strings"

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
	o := markup.Options{ByName: map[string]markup.User{}, ByID: map[int]markup.User{}, Groups: map[string]int{}, Channels: map[string]markup.ChannelInfo{}}
	var channels []string
	for _, c := range q.Channels {
		channels = append(channels, c.Name)
	}
	rows, err := tx.Query(ctx, `SELECT 'user', user_id, display_name, NOT active FROM users
        WHERE server_bot IS NULL AND (user_id = ANY($3::bigint[]) OR lower(display_name) IN (SELECT lower(n) FROM unnest($2::text[]) n))
        UNION ALL SELECT 'group', group_id, name, false FROM groups
        WHERE NOT deactivated AND lower(name) IN (SELECT lower(n) FROM unnest($4::text[]) n)
        UNION ALL SELECT 'channel', channel_id, name, topics_policy = 'empty_topic_only' FROM channels JOIN channels_for($1) USING (channel_id)
        WHERE NOT archived AND lower(name) IN (SELECT lower(n) FROM unnest($5::text[]) n)
        UNION ALL SELECT 'settings', user_id, '', coalesce((settings->>'translate_emoticons')::boolean, false) FROM users WHERE user_id = $1`,
		reader, q.People, q.IDs, q.Groups, channels)
	if err != nil {
		return markup.Result{}, err
	}
	var kind, name string
	var id int
	var flag bool
	_, err = pgx.ForEachRow(rows, []any{&kind, &id, &name, &flag}, func() error {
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
	return markup.Render(ctx, text, o)
}
