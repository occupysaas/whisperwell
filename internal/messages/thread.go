package messages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/markup"
	"github.com/occupysaas/whisperwell/internal/mrkdwn"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

// Post is what a program for Slack sends. Messages there have no topic: they stand in the
// channel, or answer one that does.
type Post struct {
	Client  string
	Channel int64
	People  []int64 // instead of a channel
	// Answers is the message that it answers, or 0. The caller checks that the sender may read it.
	Answers int64
	Text    string // one that is too long becomes several, unless it has parts
	Parts   Parts
}

// ErrNoThread means that the message to answer isn't in that place (any more).
var ErrNoThread = errors.New("messages: nothing to answer there")

// linkRoom is for the link to the message that is answered, with the numbers of a hundred people.
const linkRoom = 1500

// Most is how many characters one message of it can have.
func (in Post) Most() int {
	if in.Answers != 0 {
		return markup.MaxContent - linkRoom
	}
	return markup.MaxContent
}

// Post sends one, and returns the number of its first message.
func (s *Service) Post(r *http.Request, user auth.User, in Post) (first int64, err error) {
	c := &zulipapi.Call{Request: r, User: user}
	texts := mrkdwn.PiecesOf(in.Text, in.Most())
	err = s.People.Auth.Begin(r.Context(), func(tx pgx.Tx) error {
		first = 0 // it may run again
		t := &thread{about: in.Answers}
		for i, text := range texts {
			m := message{sender: user.ID, client: in.Client, read: readBySender(in.Client)}
			if i == 0 {
				m.parts = Parts{Text: text, All: in.Parts.All, Blocks: in.Parts.Blocks}
			}
			if in.Channel != 0 {
				if i == 0 {
					t.text = text
				}
				to, topic := json.RawMessage(fmt.Sprint(in.Channel)), ""
				m.thread = t
				_, _, err = s.toChannel(c, tx, &m, to, &topic, text)
			} else {
				if i == 0 {
					if text, err = in.direct(r.Context(), tx, text); err != nil {
						return err
					}
				}
				to, _ := json.Marshal(in.People)
				_, err = s.toPeople(c, tx, &m, to, text)
			}
			if err != nil {
				return err
			}
			if first == 0 {
				first = m.id
			}
		}
		return nil
	})
	return first, err
}

// direct is the text of an answer in a conversation.
func (in Post) direct(ctx context.Context, tx pgx.Tx, text string) (string, error) {
	if in.Answers == 0 {
		return text, nil
	}
	var to []int64
	err := tx.QueryRow(ctx, `SELECT people FROM messages JOIN conversations USING (conversation_id) WHERE message_id = $1`, in.Answers).Scan(&to)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNoThread
	}
	return mrkdwn.AnswerTo("dm/"+strings.ReplaceAll(strings.Trim(fmt.Sprint(to), "[]"), " ", ","), in.Answers) + text, err
}

// MayStart checks whether user may begin a conversation with these people, as a first message
// does. Once there is one, guests in it see more of each other.
func MayStart(ctx context.Context, tx pgx.Tx, user auth.User, all []int64) error {
	var others bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM users WHERE user_id = ANY($1) AND user_id <> $2 AND bot_type IS NULL)", all, user.ID).Scan(&others); err != nil {
		return err
	}
	if user.BotType != 0 || !others {
		return nil
	}
	return mayWrite(ctx, tx, user.ID, all)
}

// PostLater sends one at a time in seconds, and returns the number of the scheduled message.
func (s *Service) PostLater(r *http.Request, user auth.User, in Post, at int64) (id int64, err error) {
	if err := ahead(at); err != nil {
		return 0, err
	}
	c, ctx := &zulipapi.Call{Request: r, User: user}, r.Context()
	err = s.People.Auth.Begin(ctx, func(tx pgx.Tx) error {
		m := scheduled{Person: user.ID, Content: in.Text, Client: in.Client, Read: readBySender(in.Client), At: at, People: in.People}
		if in.Channel != 0 {
			m.Channel, m.slack = &in.Channel, true
			if in.Answers != 0 {
				// The message that began the thread, as only that keeps its topic.
				if err := tx.QueryRow(ctx, `SELECT coalesce((SELECT t.message_id FROM messages m JOIN slack_threads t ON t.channel_id = m.channel_id AND lower(t.topic) = lower(m.topic)
					WHERE m.message_id = $1), $1)`, in.Answers).Scan(&m.Answers); err != nil {
					return err
				}
			}
		} else {
			to, err := json.Marshal(in.People)
			if err != nil {
				return err
			}
			if err := m.to(false, to); err != nil {
				return err
			}
			if m.Content, err = in.direct(ctx, tx, in.Text); err != nil {
				return err
			}
		}
		if err := s.check(c, tx, &m); err != nil {
			return err
		}
		err := m.save(ctx, tx)
		id = m.ID
		return err
	})
	return id, err
}

// thread is where messages of one Post go.
type thread struct {
	about int64
	text  string // the first part
	topic *string
	link  string // to what it answers, if that is in the message
	// instead is the topic if the message to answer is gone. Without it, that is an error.
	instead *string
}

// place finds the topic for m, and begins it if there is none. The channel is locked.
func (t *thread) place(ctx context.Context, tx pgx.Tx, m *message, channel int64) (string, error) {
	if t.topic != nil {
		return *t.topic, nil // the next part
	}
	topic, link, err := t.find(ctx, tx, channel)
	if errors.Is(err, ErrNoThread) && t.instead != nil {
		// Another thread may have that name by now, and none takes it until this is saved.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('new topics of ' || $1::bigint, 0))", channel); err != nil {
			return "", err
		}
		var taken bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM slack_threads WHERE channel_id = $1 AND lower(topic) = lower($2))", channel, *t.instead).Scan(&taken); err != nil {
			return "", err
		}
		if topic, link, err = *t.instead, false, nil; taken {
			topic, _, err = t.named(ctx, tx, channel, topic)
		}
	}
	if err != nil {
		return "", err
	}
	if link {
		t.link = mrkdwn.AnswerTo(fmt.Sprintf("channel/%d/topic/", channel), t.about)
		if m.content, err = cleanContent(t.link + m.content); err != nil {
			return "", err
		}
	}
	t.topic = &topic
	return topic, nil
}

func (t *thread) find(ctx context.Context, tx pgx.Tx, channel int64) (topic string, link bool, err error) {
	var policy string
	if err := tx.QueryRow(ctx, "SELECT topics_policy FROM channels WHERE channel_id = $1", channel).Scan(&policy); err != nil {
		return "", false, err
	}
	if t.about == 0 {
		if policy != "disable_empty_topic" {
			return "", false, nil
		}
		return t.named(ctx, tx, channel, mrkdwn.Topic(t.text))
	}
	// Two first answers wait for each other.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('answers to ' || $1::bigint, 0))", t.about); err != nil {
		return "", false, err
	}
	var text string
	var sent time.Time
	var begun *string
	err = tx.QueryRow(ctx, `SELECT m.topic, m.content, m.sent_at, t.topic FROM messages m LEFT JOIN slack_threads t USING (message_id)
		WHERE m.message_id = $1 AND m.channel_id = $2`, t.about, channel).Scan(&topic, &text, &sent, &begun)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return "", false, ErrNoThread
	case err != nil || topic != "":
		return topic, false, err
	case policy == "empty_topic_only":
		return "", true, nil
	case begun != nil:
		return *begun, false, nil
	}
	topic, _, err = t.named(ctx, tx, channel, mrkdwn.Topic(sent.UTC().Format(time.DateOnly)+" "+text))
	if err != nil {
		return "", false, err
	}
	_, err = tx.Exec(ctx, "INSERT INTO slack_threads (message_id, channel_id, topic) VALUES ($1, $2, $3)", t.about, channel, topic)
	return topic, true, err
}

// named is a topic with this name that isn't there yet.
func (t *thread) named(ctx context.Context, tx pgx.Tx, channel int64, base string) (string, bool, error) {
	// Nobody else takes the name until this is saved.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('new topics of ' || $1::bigint, 0))", channel); err != nil {
		return "", false, err
	}
	topic, err := cleanTopic(base)
	if err != nil {
		return "", false, err
	}
	if topic == "" {
		topic = "-"
	}
	base = topic
	for n := 2; ; n++ {
		var taken bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM messages WHERE channel_id = $1 AND lower(topic) = lower($2))
			OR EXISTS (SELECT FROM slack_threads WHERE channel_id = $1 AND lower(topic) = lower($2))`, channel, topic).Scan(&taken); err != nil || !taken {
			return topic, false, err
		}
		count := fmt.Sprintf(" (%d)", n)
		topic = markup.Cut(base, MaxTopic-len(count), "…") + count
	}
}

// threads keeps what is known about answers right when messages move.
func (x *move) threads(ctx context.Context, tx pgx.Tx) error {
	// A message that leaves general chat is in a topic of its own from then on.
	if _, err := tx.Exec(ctx, "DELETE FROM slack_threads t USING messages m WHERE t.message_id = ANY($1) AND m.message_id = t.message_id AND (m.topic <> '' OR m.channel_id <> t.channel_id)", x.ids); err != nil {
		return err
	}
	same := x.from == x.to && strings.EqualFold(x.oldTopic, x.topic)
	if !x.emptied && !same {
		return nil
	}
	if !same {
		// One whose answers were all deleted may still have the new name.
		if _, err := tx.Exec(ctx, "DELETE FROM slack_threads WHERE channel_id = $1 AND lower(topic) = lower($2)", x.to, x.topic); err != nil {
			return err
		}
	}
	sql := "UPDATE slack_threads SET topic = $3 WHERE channel_id = $1 AND lower(topic) = lower($2)"
	if x.filled && !same || x.from != x.to || x.topic == "" {
		// Merged with another topic, or no longer in the channel of the message.
		sql = "DELETE FROM slack_threads WHERE channel_id = $1 AND lower(topic) = lower($2) AND $3::text IS NOT NULL"
	}
	_, err := tx.Exec(ctx, sql, x.from, x.oldTopic, x.topic)
	return err
}
