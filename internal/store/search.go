package store

import (
	"context"
	"log"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/whisperwell/internal/markup"
	"github.com/occupysaas/whisperwell/internal/search"
)

// IndexMessage saves what search needs of a message, which has just been saved.
func IndexMessage(ctx context.Context, tx pgx.Tx, id int64, topic *string, page string) error {
	batch := &pgx.Batch{}
	QueueIndex(batch, id, topic, page)
	return tx.SendBatch(ctx, batch).Close()
}

// QueueIndex is IndexMessage for many messages at once.
func QueueIndex(batch *pgx.Batch, id int64, topic *string, page string) {
	d := search.Read(markup.WithoutEmbeds(page))
	subject := ""
	if topic != nil {
		subject = *topic
	}
	tokens := search.Words(subject + " " + d.Text)
	for i, w := range tokens {
		if len(w) > 512 {
			tokens[i] = string([]rune(w)[:128])
		}
	}
	batch.Queue(`INSERT INTO message_search VALUES ($1,search_vector($2::text[] || (SELECT coalesce('#c' || channel_id, '#d' || conversation_id) FROM messages WHERE message_id = $1)),$3,$4,$5,$6)
 ON CONFLICT (message_id) DO UPDATE SET words=excluded.words, body=excluded.body, subject=excluded.subject, link=excluded.link,image=excluded.image`, id, tokens, search.Fold(d.Text), search.Fold(subject), d.Link, d.Image)
}

// FillSearch indexes the messages from before the update, and those that an older
// server saved. The cursor and its batch commit together. Another server takes the next batch.
func FillSearch(ctx context.Context, db *pgxpool.Pool, fallback func(string) string) {
	filled := 0
	for ctx.Err() == nil {
		wait := 50 * time.Millisecond
		var last int64
		done := false
		err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
			if err := tx.QueryRow(ctx, "SELECT last_id FROM search_progress FOR UPDATE").Scan(&last); err != nil {
				return err
			}
			rows, err := tx.Query(ctx, `SELECT message_id,topic,content,CASE WHEN rendered_content_version > 0 AND rendered_content_version <> ALL($2) THEN rendered_content END
 FROM messages m WHERE message_id>$1 AND NOT EXISTS (SELECT FROM message_search x WHERE x.message_id=m.message_id) ORDER BY message_id LIMIT 100 FOR UPDATE`, last, markup.Unsafe)
			if err != nil {
				return err
			}
			type old struct {
				id      int64
				topic   *string
				content string
				page    *string
			}
			batch, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (m old, err error) {
				err = row.Scan(&m.id, &m.topic, &m.content, &m.page)
				return
			})
			if err != nil {
				return err
			}
			if len(batch) == 0 {
				// A message can appear after others with higher numbers. Look for those once more.
				var first *int64
				if err := tx.QueryRow(ctx, "SELECT min(message_id) FROM messages m WHERE NOT EXISTS (SELECT FROM message_search x WHERE x.message_id=m.message_id)").Scan(&first); err != nil {
					return err
				}
				if done = first == nil; !done {
					last = *first - 1
				}
			}
			for _, m := range batch {
				page := ""
				if m.page != nil {
					page = *m.page
				} else {
					page = fallback(m.content)
				}
				if err := IndexMessage(ctx, tx, m.id, m.topic, page); err != nil {
					return err
				}
				last = m.id
			}
			_, err = tx.Exec(ctx, "UPDATE search_progress SET last_id=$1", last)
			return err
		})
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Printf("Indexing older messages for search, trying again in a minute: %v", err)
			wait = time.Minute
		}
		if done {
			if filled > 0 {
				log.Print("All older messages can be searched")
			}
			return
		}
		if err == nil {
			if filled%100_000 == 0 {
				log.Printf("Indexing older messages for search, now at message %d", last)
			}
			filled += 100
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}
