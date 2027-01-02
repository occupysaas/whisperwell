package slack

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/markup"
	"github.com/occupysaas/whisperwell/internal/messages"
	"github.com/occupysaas/whisperwell/internal/mrkdwn"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

func init() {
	methods["chat.postMessage"] = postMessage
	methods["chat.meMessage"] = meMessage
	methods["chat.update"] = updateMessage
	methods["chat.delete"] = deleteMessage
	methods["chat.getPermalink"] = permalink
	methods["conversations.history"] = history
	methods["conversations.replies"] = replies
	methods["conversations.mark"] = markRead
}

// looks are arguments that only change how a message looks.
var looks = []string{"as_user", "icon_emoji", "icon_url", "username", "metadata", "unfurl_links", "unfurl_media", "unfurl_app_links", "reply_broadcast", "link_names", "file_ids", "unfurled_attachments"}

const mostText = 40_000 // as in Slack

// names looks up who and what texts mention. reading goes through the texts twice: first to
// learn the names, and then with them.
type names struct {
	people    map[int64]string
	channels  map[int64]string
	byPerson  map[string]int64
	byChannel map[string]int64
}

func (c *call) names(people, channels []int64, personNames, channelNames []string) (names, error) {
	n := names{map[int64]string{}, map[int64]string{}, map[string]int64{}, map[string]int64{}}
	var id int64
	var name string
	if len(people)+len(personNames) > 0 {
		rows, err := c.DB.Query(c.r.Context(), "SELECT user_id, display_name FROM users WHERE server_bot IS NULL AND (user_id = ANY($1) OR lower(display_name) = ANY(SELECT lower(x) FROM unnest($2::text[]) x)) ORDER BY active, user_id DESC", people, personNames)
		if err != nil {
			return n, err
		}
		if _, err = pgx.ForEachRow(rows, []any{&id, &name}, func() error {
			n.people[id], n.byPerson[strings.ToLower(name)] = name, id
			return nil
		}); err != nil {
			return n, err
		}
	}
	if len(channels)+len(channelNames) > 0 {
		rows, err := c.DB.Query(c.r.Context(), "SELECT channel_id, name FROM channels JOIN channels_for($1) USING (channel_id) WHERE channel_id = ANY($2) OR lower(name) = ANY(SELECT lower(x) FROM unnest($3::text[]) x)", c.user.ID, channels, channelNames)
		if err != nil {
			return n, err
		}
		if _, err = pgx.ForEachRow(rows, []any{&id, &name}, func() error {
			n.channels[id], n.byChannel[strings.ToLower(name)] = name, id
			return nil
		}); err != nil {
			return n, err
		}
	}
	return n, nil
}

// markdown writes a text in Slack's format as ours.
func (c *call) markdown(slack string) (string, error) {
	var people, channels []int64
	note := func(into *[]int64, kind Kind) func(string) (int64, string, bool) {
		return func(id string) (int64, string, bool) {
			if k, n, ok := ReadID(id); ok && k == kind {
				*into = append(*into, n)
			}
			return 0, "", false
		}
	}
	first := mrkdwn.Names{Person: note(&people, Person), Channel: note(&channels, Channel)}
	text, _, _ := first.Markdown(slack)
	if len(people)+len(channels) == 0 {
		return text, nil
	}
	n, err := c.names(people, channels, nil, nil)
	if err != nil {
		return "", err
	}
	find := func(in map[int64]string) func(string) (int64, string, bool) {
		return func(id string) (int64, string, bool) {
			_, number, _ := ReadID(id)
			name, ok := in[number]
			return number, name, ok
		}
	}
	text, _, _ = mrkdwn.Names{Person: find(n.people), Channel: find(n.channels)}.Markdown(slack)
	return text, nil
}

// slack writes texts of ours in Slack's format.
func (c *call) slack(texts []string) ([]string, error) {
	var people []int64
	var personNames, channelNames []string
	first := mrkdwn.Ours{Person: func(n int64, name string) (string, bool) {
		if n != 0 {
			people = append(people, n)
		} else {
			personNames = append(personNames, name)
		}
		return "", false
	}, Channel: func(_ int64, name string) (string, bool) {
		channelNames = append(channelNames, name)
		return "", false
	}}
	for _, text := range texts {
		first.Slack(text)
	}
	n, err := c.names(people, nil, personNames, channelNames)
	if err != nil {
		return nil, err
	}
	o := mrkdwn.Ours{Site: c.site(), Person: func(id int64, name string) (string, bool) {
		if id == 0 {
			id = n.byPerson[strings.ToLower(name)]
		}
		_, ok := n.people[id]
		return ID(Person, id), ok
	}, Channel: func(_ int64, name string) (string, bool) {
		id, ok := n.byChannel[strings.ToLower(name)]
		return ID(Channel, id), ok
	}}
	out := make([]string, len(texts))
	for i, text := range texts {
		out[i] = o.Slack(text)
	}
	return out, nil
}

// content is what a program wants to say, as ours. It can be empty.
func (c *call) content() (string, error) {
	var m mrkdwn.Message
	m.Text = c.args["text"]
	for _, arg := range []struct {
		name string
		into any
	}{{"blocks", &m.Blocks}, {"attachments", &m.Attachments}} {
		if text := c.args[arg.name]; text != "" && json.Unmarshal([]byte(text), arg.into) != nil {
			return "", fail("invalid_" + arg.name)
		}
	}
	parts, blocks, lost, err := readParts(c.args["blocks"], false)
	if err != nil {
		return "", err
	}
	for _, kind := range lost {
		c.warned = append(c.warned, "elements of the type "+markup.Cut(kind, 60, "…")+" aren't shown on this server")
	}
	if len(m.Attachments) > 100 {
		return "", fail("too_many_attachments")
	}
	// readParts has looked at what can be clicked in the blocks.
	left := m.Lost()
	if len(m.Attachments) == 0 {
		left = slices.DeleteFunc(left, func(s string) bool { return s == mrkdwn.LostActions || s == mrkdwn.LostBeside })
	}
	for _, lost := range left {
		c.warned = append(c.warned, markup.Cut(lost, 60, "…")+" aren't shown on this server")
	}
	c.without(looks...)
	if ours := c.args["markdown_text"]; ours != "" {
		if m.Text != "" || len(m.Blocks) > 0 {
			return "", fail("markdown_text_conflict")
		}
		if len([]rune(ours)) > mostText {
			return "", fail("msg_too_long")
		}
		return strings.TrimSpace(ours), nil
	}
	if c.args["mrkdwn"] != "" && c.off("mrkdwn") || c.args["parse"] == "none" && len(m.Blocks) == 0 {
		c.warned = append(c.warned, "text is always formatted on this server")
	}
	text := m.Whole()
	if strings.TrimSpace(text) == "" {
		text = labels(parts, false)
	} else if open := labels(parts, true); open != "" {
		text += "\n\n" + open
	}
	if len([]rune(text)) > mostText {
		return "", fail("msg_too_long")
	}
	ours, err := c.markdown(text)
	if err != nil {
		return "", err
	}
	c.parts.Blocks = blocks
	c.parts.All, err = c.ourParts(parts, &m)
	return strings.TrimSpace(ours), err
}

// labels are the texts of controls, in Slack's format: those that open a page, as links, for apps
// that don't show controls. The others are only for a message that has nothing else to read.
func labels(parts []messages.Part, links bool) string {
	var all []string
	add := func(text, address string) {
		switch {
		case address != "":
			all = append(all, "<"+mrkdwn.Escape(strings.ReplaceAll(address, "|", "%7C"))+"|"+mrkdwn.Escape(text)+">")
		case text != "" && !links:
			all = append(all, mrkdwn.Escape(text))
		}
	}
	for _, p := range parts {
		for _, c := range p.Controls {
			add(mrkdwn.OrElse(c.Text, c.Label), c.URL)
			for _, o := range c.Options {
				if o.URL != "" {
					add(o.Text, o.URL)
				}
			}
		}
	}
	return strings.Join(all, ", ")
}

// ourParts writes the texts of parts as ours. Attachments stand below the blocks.
func (c *call) ourParts(parts []messages.Part, m *mrkdwn.Message) ([]messages.Part, error) {
	if parts == nil {
		return nil, nil
	}
	shown := slices.DeleteFunc(slices.Clone(m.Attachments), func(a mrkdwn.Attachment) bool { return a.Preview(m.Text) })
	if below := (&mrkdwn.Message{Attachments: shown}).Whole(); below != "" {
		parts = append(parts, messages.Part{Text: below})
	}
	for i := range parts {
		if parts[i].Text != "" {
			text, err := c.markdown(parts[i].Text)
			if err != nil {
				return nil, err
			}
			parts[i].Text = strings.TrimSpace(text)
		}
	}
	return parts, nil
}

// withoutParts drops them where only a text can go.
func (c *call) withoutParts() {
	if c.parts.All != nil {
		c.parts = messages.Parts{}
		c.warned = append(c.warned, "buttons and lists aren't shown with files or in scheduled messages on this server")
	}
}

// ours is markdown for a short text. A problem with the database shows up right after it.
func (c *call) ours(slack string) string {
	text, err := c.markdown(slack)
	if err != nil {
		return slack
	}
	return text
}

var aName = regexp.MustCompile(`^#?[^#]`)

// target is where a message goes: a channel or conversation, someone, or a channel by its name.
func (c *call) target() (place, error) {
	to := c.args["channel"]
	kind, n, ok := ReadID(to)
	switch {
	case ok && kind == Person:
		p, _, err := c.direct([]int64{n})
		if errors.Is(err, fail("user_not_found")) {
			err = fail("channel_not_found")
		}
		return p, err
	case ok:
		return c.sendable(kind, n)
	case !aName.MatchString(to):
		return place{}, fail("channel_not_found")
	}
	found, err := c.names(nil, nil, nil, []string{strings.TrimPrefix(to, "#")})
	if err != nil {
		return place{}, err
	}
	for id := range found.channels {
		return c.sendable(Channel, id)
	}
	return place{}, fail("channel_not_found")
}

func (c *call) sendable(kind Kind, n int64) (place, error) {
	p, err := c.placeAt(kind, n)
	if err == nil && p.Archived {
		err = fail("is_archived")
	}
	return p, err
}

// find is the message of a place with this ts, if the user may read it. If two have it, it's
// neither.
func (c *call) find(p place, ts, missing string) (int64, error) {
	at, ok := ReadTS(ts)
	if !ok {
		return 0, fail(missing)
	}
	where := "channel_id"
	if p.people != nil {
		where = "conversation_id"
	}
	rows, err := c.DB.Query(c.r.Context(), `SELECT may_read($1, ARRAY(SELECT message_id FROM messages WHERE `+where+` = $2
		AND sent_at >= $3 AND sent_at < $3 + interval '1 second' AND message_id % 1000000 = $4))`, c.user.ID, p.ID, at.Second, at.End)
	if err != nil {
		return 0, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err == nil && len(ids) != 1 {
		err = fail(missing)
	}
	if err != nil {
		return 0, err
	}
	return ids[0], nil
}

func postMessage(c *call) (answer, error) {
	content, err := c.content()
	if err != nil {
		return nil, err
	}
	return c.post(content)
}

func meMessage(c *call) (answer, error) {
	text, err := c.markdown(c.args["text"])
	if err != nil {
		return nil, err
	}
	if text != "" {
		text = "/me " + text
	}
	out, err := c.post(text)
	delete(out, "message")
	return out, err
}

// draft is a message with its place, before it's sent.
func (c *call) draft(content string) (place, messages.Post, error) {
	in := messages.Post{Client: "Slack API", Text: content}
	if content == "" {
		return place{}, in, fail("no_text")
	}
	p, err := c.target()
	if err != nil {
		return p, in, err
	}
	if in.People = p.people; p.people == nil {
		in.Channel = p.ID
	}
	if ts := c.args["thread_ts"]; ts != "" {
		in.Answers, err = c.find(p, ts, "thread_not_found")
	}
	return p, in, err
}

func unsent(err error) error {
	var refused *zulipapi.Error
	if errors.As(err, &refused) && strings.HasPrefix(refused.Message, "Not authorized to send") {
		return failure{"not_in_channel", refused.Message}
	}
	return err
}

func (c *call) post(content string) (answer, error) {
	p, in, err := c.draft(content)
	if err != nil {
		return nil, err
	}
	if in.Parts = c.parts; in.Parts.All != nil && len([]rune(content)) > in.Most() {
		return nil, fail("msg_too_long") // the parts can't be divided
	}
	id, err := c.Posts.Post(c.r, c.user, in)
	if err != nil {
		return nil, unsent(err)
	}
	m, err := c.message(p, id)
	if err != nil {
		return nil, err
	}
	return answer{"channel": p.id(), "ts": m["ts"], "message": m}, nil
}

// message shows one that the user may read, or just sent.
func (c *call) message(p place, id int64) (answer, error) {
	all, err := c.show1(p, []int64{id})
	if err != nil {
		return nil, err
	}
	if len(all) == 0 {
		return nil, fail("message_not_found")
	}
	delete(all[0], "reactions")
	return all[0], nil
}

func updateMessage(c *call) (answer, error) {
	p, err := c.place("channel")
	if err != nil {
		return nil, err
	}
	id, err := c.find(p, c.args["ts"], "message_not_found")
	if err != nil {
		return nil, err
	}
	content, err := c.content()
	switch {
	case err != nil:
		return nil, err
	case content == "":
		return nil, fail("no_text")
	}
	// The link to what it answers stays.
	var before string
	if err := c.DB.QueryRow(c.r.Context(), "SELECT content FROM messages WHERE message_id = $1", id).Scan(&before); err != nil {
		return nil, err
	}
	r := c.r.WithContext(messages.WithParts(c.r.Context(), messages.Parts{Text: content, All: c.parts.All, Blocks: c.parts.Blocks}))
	content = mrkdwn.Answering(before) + content
	if len([]rune(content)) > markup.MaxContent {
		return nil, fail("msg_too_long")
	}
	if _, err := c.API.Run(c.w, r, c.user, "update-message", map[string]string{"message_id": num(id)}, map[string]string{"content": content}); err != nil {
		var refused *zulipapi.Error
		if errors.As(err, &refused) && strings.HasPrefix(refused.Message, "The time limit") {
			return nil, failure{"edit_window_closed", refused.Message}
		}
		return nil, instead(err, "cant_update_message")
	}
	m, err := c.message(p, id)
	if err != nil {
		return nil, err
	}
	out := answer{"channel": p.id(), "ts": m["ts"], "text": m["text"]}
	for _, name := range []string{"ts", "thread_ts", "parent_user_id", "reply_count", "reply_users", "reply_users_count", "latest_reply"} {
		delete(m, name)
	}
	out["message"] = m
	return out, nil
}

func deleteMessage(c *call) (answer, error) {
	p, err := c.place("channel")
	if err != nil {
		return nil, err
	}
	id, err := c.find(p, c.args["ts"], "message_not_found")
	if err != nil {
		return nil, err
	}
	if err := c.do("delete-message", map[string]string{"message_id": num(id)}, nil, nil); err != nil {
		return nil, instead(err, "cant_delete_message")
	}
	return answer{"channel": p.id(), "ts": c.args["ts"]}, nil
}

func permalink(c *call) (answer, error) {
	p, err := c.place("channel")
	if err != nil {
		return nil, err
	}
	id, err := c.find(p, c.args["message_ts"], "message_not_found")
	if err != nil {
		return nil, err
	}
	link, err := c.link(p, id)
	return answer{"channel": p.id(), "permalink": link}, err
}

// link is the address of a message in the web app.
func (c *call) link(p place, id int64) (string, error) {
	var topic *string
	if err := c.DB.QueryRow(c.r.Context(), "SELECT topic FROM messages WHERE message_id = $1", id).Scan(&topic); err != nil {
		return "", err
	}
	where := ""
	if topic != nil {
		where = "channel/" + markup.ChannelInHash(p.ID, p.Name) + "/topic/" + markup.InHash(*topic)
	} else {
		where = "dm/" + strings.ReplaceAll(strings.Trim(fmt.Sprint(p.people), "[]"), " ", ",") + map[bool]string{true: "-group", false: "-dm"}[len(p.people) > 2]
	}
	return fmt.Sprintf("%s/#narrow/%s/near/%d", c.site(), where, id), nil
}

// readable joins the messages m that $1 may read in the channel $2.
const readable = `messages m JOIN readable($1) r ON r.channel_id = m.channel_id AND m.arrival > r.after AND (r.until IS NULL OR m.arrival <= r.until)`

// span reads oldest and latest, as a condition on m. Its values start at $3.
func (c *call) span() (sql string, values []any, err error) {
	sign := map[bool]string{true: "=", false: ""}[c.on("inclusive")]
	for _, end := range []struct{ name, than string }{{"oldest", ">"}, {"latest", "<"}} {
		text := c.args[end.name]
		if text == "" || end.name == "oldest" && strings.Trim(text, "0.") == "" {
			continue
		}
		at, ok := ReadTS(text)
		if !ok {
			// Programs also send a time of their own here.
			second, part, _ := strings.Cut(text, ".")
			if at, ok = ReadTS(second + "." + (part + "000000")[:6]); !ok {
				return "", nil, fail("invalid_ts_" + end.name)
			}
		}
		n := len(values) + 3
		sql += fmt.Sprintf(" AND m.sent_at %s $%d AND (date_trunc('second', m.sent_at), m.message_id %% 1000000) %s%s ($%d, $%d)",
			map[string]string{">": ">=", "<": "<"}[end.than], n, end.than, sign, n+1, n+2)
		if end.than == "<" {
			values = append(values, at.Second.Add(time.Second), at.Second, at.End)
		} else {
			values = append(values, at.Second, at.Second, at.End)
		}
	}
	return sql, values, nil
}

func history(c *call) (answer, error) {
	limit, after, err := c.page(100, 999)
	if err != nil {
		return nil, err
	}
	from, err := numbers(after)
	if err != nil {
		return nil, err
	}
	p, err := c.place("channel")
	if err != nil {
		return nil, err
	}
	span, values, err := c.span()
	if err != nil {
		return nil, err
	}
	if from > 0 {
		values = append(values, from)
		span += fmt.Sprintf(" AND m.message_id < $%d", len(values)+2)
	}
	sql := "SELECT m.message_id FROM messages m WHERE $1::bigint IS NOT NULL AND m.conversation_id = $2" + span + " ORDER BY m.message_id DESC"
	if p.people == nil {
		sql = fmt.Sprintf(channelSQL, span, limit+1)
	}
	out, next, err := c.list1(p, sql, limit, values)
	if err != nil {
		return nil, err
	}
	return answer{"messages": out, "has_more": next != "", "response_metadata": more(next)}, nil
}

// firstAfter finds the first message of the topic t.name after t.past that someone may read. A
// message that wasn't moved arrived with its own number, so most of what they may not read
// is skipped in the index.
const firstAfter = `SELECT min(x.message_id) FROM mine r CROSS JOIN LATERAL (
		(SELECT m.message_id FROM messages m WHERE m.channel_id = $2 AND lower(m.topic) = t.name AND m.message_id > greatest(r.after, t.past) AND m.message_id <= coalesce(r.until, 9223372036854775807)
			AND (r.until IS NULL OR m.arrival <= r.until) ORDER BY m.message_id LIMIT 1)
		UNION ALL
		(SELECT m.message_id FROM messages m WHERE m.channel_id = $2 AND lower(m.topic) = t.name AND m.arrival > m.message_id AND m.message_id > t.past AND m.message_id <= r.after
			AND m.arrival > r.after AND (r.until IS NULL OR m.arrival <= r.until) ORDER BY m.message_id LIMIT 1)) x`

// channelSQL finds what stands in a channel: general chat, and the beginning of each topic that
// isn't for a message there that they may read. It goes from one topic to the next in the index, as a topic can have
// a million messages.
const channelSQL = `WITH RECURSIVE mine AS MATERIALIZED (SELECT * FROM readable($1) WHERE channel_id = $2), topics(name, past) AS (
		SELECT '', 0::bigint
		UNION ALL SELECT (SELECT lower(m.topic) FROM messages m WHERE m.channel_id = $2 AND lower(m.topic) > t.name ORDER BY lower(m.topic) LIMIT 1), 0 FROM topics t WHERE t.name IS NOT NULL
	)
	SELECT m.message_id FROM (
		(SELECT m.message_id, m.sent_at FROM messages m JOIN mine r ON m.arrival > r.after AND (r.until IS NULL OR m.arrival <= r.until)
			WHERE m.channel_id = $2 AND lower(m.topic) = ''%[1]s ORDER BY m.message_id DESC LIMIT %[2]d)
		UNION ALL
		SELECT f.message_id, f.sent_at FROM topics t JOIN messages f ON f.message_id = (` + firstAfter + `)
		WHERE t.name <> '' AND NOT EXISTS (SELECT FROM slack_threads s JOIN messages m USING (message_id) JOIN mine r ON m.arrival > r.after AND (r.until IS NULL OR m.arrival <= r.until)
			WHERE s.channel_id = $2 AND lower(s.topic) = t.name)
	) m WHERE true%[1]s ORDER BY m.message_id DESC`

// list1 shows the messages that a question finds, and says where the next page begins.
func (c *call) list1(p place, sql string, limit int, values []any) ([]answer, string, error) {
	rows, err := c.DB.Query(c.r.Context(), fmt.Sprintf("%s LIMIT %d", sql, limit+1), append([]any{c.user.ID, p.ID}, values...)...)
	if err != nil {
		return nil, "", err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, "", err
	}
	next := ""
	if len(ids) > limit {
		ids = ids[:limit]
		next = num(ids[limit-1])
	}
	out, err := c.show1(p, ids)
	return out, next, err
}

func replies(c *call) (answer, error) {
	limit, after, err := c.page(100, 999)
	if err != nil {
		return nil, err
	}
	from, err := numbers(after)
	if err != nil {
		return nil, err
	}
	p, err := c.place("channel")
	if err != nil {
		return nil, err
	}
	id, err := c.find(p, c.args["ts"], "thread_not_found")
	if err != nil {
		return nil, err
	}
	span, values, err := c.span()
	if err != nil {
		return nil, err
	}
	// Its topic, and the message before that topic.
	about, topic := []int64{id}, ""
	if p.people == nil {
		if err := c.DB.QueryRow(c.r.Context(), `SELECT lower(CASE WHEN a.topic = '' THEN coalesce(t.topic, '') ELSE a.topic END),
				ARRAY(SELECT t.message_id FROM slack_threads t WHERE t.channel_id = a.channel_id AND lower(t.topic) = lower(a.topic) UNION SELECT a.message_id)
			FROM messages a LEFT JOIN slack_threads t USING (message_id) WHERE a.message_id = $1`, id).Scan(&topic, &about); err != nil {
			return nil, err
		}
	}
	if from > 0 {
		values = append(values, from)
		span += fmt.Sprintf(" AND m.message_id > $%d", len(values)+2)
	}
	values = append(values, about, topic)
	sql := "SELECT m.message_id FROM messages m WHERE $1::bigint IS NOT NULL AND m.conversation_id = $2 AND m.message_id = ANY($%[1]d) AND $%[2]d = ''"
	if p.people == nil {
		sql = `SELECT m.message_id FROM ((SELECT m.message_id FROM ` + readable + ` WHERE m.channel_id = $2 AND m.message_id = ANY($%[1]d)%[3]s)
			UNION (SELECT m.message_id FROM ` + readable + ` WHERE m.channel_id = $2 AND $%[2]d <> '' AND lower(m.topic) = $%[2]d%[3]s ORDER BY m.message_id LIMIT %[4]d)) m`
	} else {
		sql += "%[3]s AND %[4]d > 0"
	}
	sql = fmt.Sprintf(sql, len(values)+1, len(values)+2, span, limit+1)
	out, next, err := c.list1(p, sql+" ORDER BY m.message_id", limit, values)
	if err != nil {
		return nil, err
	}
	return answer{"messages": out, "has_more": next != "", "response_metadata": more(next)}, nil
}

func markRead(c *call) (answer, error) {
	p, err := c.place("channel")
	if err != nil {
		return nil, err
	}
	id, err := c.find(p, c.args["ts"], "message_not_found")
	if err != nil {
		return nil, err
	}
	// As in Slack, reading the channel doesn't read the threads.
	narrow := []answer{{"operator": "dm", "operand": p.people}}
	if p.people == nil {
		narrow = []answer{{"operator": "channel", "operand": p.ID}, {"operator": "topic", "operand": ""}}
	}
	for first := num(id); ; {
		var out struct {
			First  *int64 `json:"first_processed_id"`
			Oldest bool   `json:"found_oldest"`
		}
		if err := c.do("update-message-flags-for-narrow", nil, map[string]string{"anchor": first, "num_before": "5000", "num_after": "0", "narrow": text(narrow), "op": "add", "flag": "read"}, &out); err != nil {
			return nil, err
		}
		if out.Oldest || out.First == nil || num(*out.First) == first {
			return answer{}, nil
		}
		first = num(*out.First)
	}
}
