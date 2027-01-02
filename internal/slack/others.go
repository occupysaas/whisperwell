package slack

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/mrkdwn"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

func init() {
	methods["reactions.add"] = func(c *call) (answer, error) { return react(c, "add-reaction") }
	methods["reactions.remove"] = func(c *call) (answer, error) { return react(c, "remove-reaction") }
	methods["reactions.get"] = reactionsOf
	methods["reactions.list"] = reactedTo
	methods["search.messages"] = search
	methods["chat.scheduleMessage"] = schedule
	methods["chat.scheduledMessages.list"] = scheduledList
	methods["chat.deleteScheduledMessage"] = unschedule
}

// item is the message that channel and timestamp name. Files have no reactions here.
func (c *call) item() (place, int64, error) {
	if c.args["channel"] == "" || c.args["timestamp"] == "" {
		return place{}, 0, fail("no_item_specified")
	}
	p, err := c.place("channel")
	if err != nil {
		return p, 0, err
	}
	if _, ok := ReadTS(c.args["timestamp"]); !ok {
		return p, 0, fail("bad_timestamp")
	}
	id, err := c.find(p, c.args["timestamp"], "message_not_found")
	return p, id, err
}

func react(c *call, operation string) (answer, error) {
	_, id, err := c.item()
	if err != nil {
		return nil, err
	}
	name := strings.Trim(c.args["name"], ":")
	values := map[string]string{"emoji_name": name}
	if ours, code, ok := mrkdwn.Emoji(name); ok {
		values = map[string]string{"emoji_name": ours, "emoji_code": code, "reaction_type": "unicode_emoji"}
	} else if operation == "remove-reaction" {
		// Without its kind, ours looks for an emoji that everyone has.
		var own *int64
		if err := c.DB.QueryRow(c.r.Context(), "SELECT max(emoji_id) FROM realm_emoji WHERE name = $1 AND NOT deactivated", name).Scan(&own); err != nil {
			return nil, err
		}
		if own == nil {
			return nil, fail("no_reaction")
		}
		values = map[string]string{"emoji_name": name, "emoji_code": num(*own), "reaction_type": "realm_emoji"}
	}
	err = c.do(operation, map[string]string{"message_id": num(id)}, values, nil)
	var refused *zulipapi.Error
	if errors.As(err, &refused) {
		switch {
		case refused.Code == "REACTION_ALREADY_EXISTS":
			err = fail("already_reacted")
		case refused.Code == "REACTION_DOES_NOT_EXIST":
			err = fail("no_reaction")
		case refused.Message == "Invalid message(s)":
			err = fail("is_archived") // they may read it, as item found it
		default:
			err = failure{"invalid_name", refused.Message}
		}
	}
	return answer{}, err
}

// short leaves out what messages in these lists don't have at Slack.
func short(m answer) answer {
	for _, name := range []string{"thread_ts", "parent_user_id", "reply_count", "reply_users", "reply_users_count", "latest_reply"} {
		delete(m, name)
	}
	return m
}

func reactionsOf(c *call) (answer, error) {
	p, id, err := c.item()
	if err != nil {
		return nil, err
	}
	all, err := c.show1(p, []int64{id})
	if err != nil || len(all) == 0 {
		return nil, errors.Join(err, fail("message_not_found"))
	}
	m := short(all[0])
	for _, name := range []string{"files", "edited", "subtype"} {
		delete(m, name)
	}
	if m["permalink"], err = c.link(p, id); err != nil {
		return nil, err
	}
	return answer{"type": "message", "channel": p.id(), "message": m}, nil
}

// spot is a message and where it is.
type spot struct {
	id                    int64
	channel, conversation *int64
}

// showAll writes messages of several places, in the order that they have.
func (c *call) showAll(spots []spot, each func(p place, id int64, m answer) error) error {
	places := map[string][]int64{}
	shown := map[int64]answer{}
	at := map[int64]place{}
	key := func(s spot) string {
		if s.channel != nil {
			return "c" + num(*s.channel)
		}
		return "d" + num(*s.conversation)
	}
	for _, s := range spots {
		places[key(s)] = append(places[key(s)], s.id)
	}
	for _, s := range spots {
		ids := places[key(s)]
		if ids[0] != s.id {
			continue // with the first one of its place
		}
		var p place
		var err error
		if s.channel != nil {
			p, err = c.placeAt(Channel, *s.channel)
		} else if err = c.DB.QueryRow(c.r.Context(), "SELECT people FROM conversations WHERE conversation_id = $1", *s.conversation).Scan(&p.people); err == nil {
			p.ID = *s.conversation
		}
		if err != nil {
			return err
		}
		all, err := c.byID(p, ids)
		if err != nil {
			return err
		}
		for id, m := range all {
			shown[id], at[id] = m, p
		}
	}
	for _, s := range spots {
		if m := shown[s.id]; m != nil {
			if err := each(at[s.id], s.id, m); err != nil {
				return err
			}
		}
	}
	return nil
}

func reactedTo(c *call) (answer, error) {
	limit, after, err := c.page(100, 1000)
	if err != nil {
		return nil, err
	}
	from, err := numbers(after)
	if err != nil {
		return nil, err
	}
	page, count, err := c.sheet(limit, 1000)
	if err != nil {
		return nil, err
	}
	who := c.user.ID
	if c.args["user"] != "" {
		p, err := c.person(c.args["user"])
		if err != nil {
			return nil, err
		}
		who = p.ID
	}
	// The message with the newest of their reactions comes first.
	const sql = `FROM (SELECT message_id, max(reaction_id) AS newest FROM reactions WHERE user_id = $2 GROUP BY message_id) x
		JOIN messages m USING (message_id) JOIN readable($1) r ON (r.channel_id = m.channel_id AND m.arrival > r.after AND (r.until IS NULL OR m.arrival <= r.until) OR r.conversation_id = m.conversation_id)`
	ctx := c.r.Context()
	var total int
	if err := c.DB.QueryRow(ctx, "SELECT count(*) "+sql, c.user.ID, who).Scan(&total); err != nil {
		return nil, err
	}
	rows, err := c.DB.Query(ctx, "SELECT x.newest, m.message_id, m.channel_id, m.conversation_id "+sql+" WHERE $3::bigint = 0 OR x.newest < $3 ORDER BY x.newest DESC LIMIT $4 OFFSET $5", c.user.ID, who, from, count+1, (page-1)*count)
	if err != nil {
		return nil, err
	}
	var last []int64
	spots, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (s spot, err error) {
		var newest int64
		err = row.Scan(&newest, &s.id, &s.channel, &s.conversation)
		last = append(last, newest)
		return s, err
	})
	if err != nil {
		return nil, err
	}
	next := ""
	if len(spots) > count {
		spots = spots[:count]
		if page == 1 {
			next = num(last[count-1])
		}
	}
	items := []answer{}
	err = c.showAll(spots, func(p place, id int64, m answer) error {
		items = append(items, answer{"type": "message", "channel": p.id(), "message": short(m)})
		return nil
	})
	return answer{"items": items, "paging": paging(page, count, total), "response_metadata": more(next)}, err
}

var (
	aWord     = regexp.MustCompile(`-?[\w]+:(?:"[^"]*"|\S+)|-?"[^"]*"|\S+`)
	aModifier = regexp.MustCompile(`^(-?)([a-z]+):"?([^"]+)"?$`)
)

const mostFound = 1000

// narrow reads a search in Slack's language, as far as ours has the same.
func (c *call) narrow(query string) ([]answer, error) {
	all, words := []answer{}, []string{}
	add := func(not string, operator string, operand any) {
		all = append(all, answer{"operator": operator, "operand": operand, "negated": not == "-"})
	}
	for _, word := range aWord.FindAllString(query, -1) {
		m := aModifier.FindStringSubmatch(word)
		if m == nil {
			words = append(words, word)
			continue
		}
		value := strings.Trim(m[3], "<>")
		name := strings.TrimLeft(value, "@#")
		id, _, _ := strings.Cut(name, "|")
		kind, n, isID := ReadID(id)
		switch m[2] {
		case "from", "to", "with":
			if name == "me" {
				kind, n, isID = Person, c.user.ID, true
			}
			if !isID {
				found, err := c.names(nil, nil, []string{name}, nil)
				if err != nil {
					return nil, err
				}
				n, isID = found.byPerson[strings.ToLower(name)]
				kind = Person
			}
			if !isID || kind != Person {
				if m[1] == "-" {
					continue // nothing is from nobody
				}
				return nil, nil
			}
			add(m[1], map[string]string{"from": "sender", "to": "dm-including", "with": "dm-including"}[m[2]], n)
		case "in":
			if isID && kind == Channel {
				add(m[1], "channel", n)
				continue
			}
			found, err := c.names(nil, nil, []string{name}, []string{name})
			if err != nil {
				return nil, err
			}
			if n, ok := found.byChannel[strings.ToLower(name)]; ok && !strings.HasPrefix(value, "@") {
				add(m[1], "channel", n)
			} else if n, ok := found.byPerson[strings.ToLower(name)]; ok {
				add(m[1], "dm", []int64{n})
			} else if m[1] != "-" {
				return nil, nil
			}
		case "has":
			what := map[string]string{"link": "link", "file": "attachment", "reaction": "reaction"}[name]
			if what == "" {
				return nil, failure{"invalid_arguments", "the search can't look for " + word}
			}
			add(m[1], "has", what)
		case "before", "after", "on", "during", "is", "hasmy":
			return nil, failure{"invalid_arguments", "the search can't look for " + word}
		default: // such as a time, 10:30
			words = append(words, word)
		}
	}
	if len(words) > 0 {
		add("", "search", strings.Join(words, " "))
	}
	return all, nil
}

func search(c *call) (answer, error) {
	page, count, err := c.sheet(20, 100)
	if err != nil {
		return nil, err
	}
	if text := c.args["cursor"]; text != "" && text != "*" {
		after, ok := strings.CutPrefix(text, "next:")
		if page, err = strconv.Atoi(after); err != nil || !ok || page < 1 || page > mostFound {
			return nil, fail("invalid_cursor")
		}
	}
	oldest := c.args["sort_dir"] == "asc"
	if sort := c.args["sort"]; sort == "score" {
		c.warned = append(c.warned, "results are always sorted by time on this server")
	}
	narrow, err := c.narrow(c.args["query"])
	if err != nil {
		return nil, err
	}
	var out struct {
		Messages []struct {
			ID      int64
			Type    string
			Channel *int64 `json:"stream_id"`
			To      any    `json:"display_recipient"`
		}
	}
	if narrow != nil && len(narrow) == 0 {
		return nil, fail("no_query")
	}
	if narrow != nil {
		values := map[string]string{"anchor": "newest", "num_before": num(mostFound), "num_after": "0", "narrow": text(narrow), "apply_markdown": "false"}
		if oldest {
			values["anchor"], values["num_before"], values["num_after"] = "oldest", "0", num(mostFound)
		}
		if err := c.do("get-messages", nil, values, &out); err != nil {
			return nil, instead(err, "invalid_arguments")
		}
	}
	ids := []int64{}
	for _, m := range out.Messages {
		ids = append(ids, m.ID)
	}
	if !oldest {
		slices.Reverse(ids)
	}
	total := len(ids)
	ids = ids[min((page-1)*count, total):min(page*count, total)]
	rows, err := c.DB.Query(c.r.Context(), "SELECT message_id, channel_id, conversation_id FROM messages WHERE message_id = ANY($1) ORDER BY array_position($1, message_id)", ids)
	if err != nil {
		return nil, err
	}
	spots, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (s spot, err error) {
		return s, row.Scan(&s.id, &s.channel, &s.conversation)
	})
	if err != nil {
		return nil, err
	}
	matches := []answer{}
	err = c.showAll(spots, func(p place, id int64, m answer) error {
		link, err := c.link(p, id)
		if err != nil {
			return err
		}
		at := c.showPlace(p)
		channel := answer{}
		for _, name := range []string{"id", "is_channel", "is_group", "is_im", "is_mpim", "is_private", "is_shared", "is_org_shared", "is_ext_shared", "is_archived", "name", "name_normalized", "user"} {
			if at[name] != nil {
				channel[name] = at[name]
			}
		}
		one := answer{"type": "message", "iid": num(id), "team": teamID, "channel": channel, "user": m["user"], "ts": m["ts"], "text": m["text"], "permalink": link}
		if m["files"] != nil {
			one["files"] = m["files"]
		}
		matches = append(matches, one)
		return nil
	})
	if err != nil {
		return nil, err
	}
	pages := paging(page, count, total)
	next := ""
	if page*count < total {
		next = num(int64(page + 1))
	}
	return answer{"query": c.args["query"], "messages": answer{"total": total, "matches": matches, "paging": pages,
		"pagination": answer{"first": (page-1)*count + 1, "last": (page-1)*count + len(matches), "page": page, "page_count": pages["pages"], "per_page": count, "total_count": total}},
		"response_metadata": more(next)}, nil
}

func scheduledID(id int64) string {
	return fmt.Sprintf("Q%09s", strings.ToUpper(strconv.FormatInt(id, 36)))
}

func schedule(c *call) (answer, error) {
	at, err := strconv.ParseInt(c.args["post_at"], 10, 64)
	if err != nil {
		return nil, fail("invalid_time")
	}
	content, err := c.content()
	if err != nil {
		return nil, err
	}
	p, in, err := c.draft(content)
	if err != nil {
		return nil, err
	}
	if len([]rune(content)) > in.Most() {
		return nil, fail("msg_too_long")
	}
	id, err := c.Posts.PostLater(c.r, c.user, in, at)
	var refused *zulipapi.Error
	if errors.As(err, &refused) && strings.HasPrefix(refused.Message, "Scheduled delivery time") {
		name := "time_in_past"
		if strings.Contains(refused.Message, "too far") {
			name = "time_too_far"
		}
		return nil, failure{name, refused.Message}
	}
	if err != nil {
		return nil, unsent(err)
	}
	shown, err := c.slack([]string{content})
	if err != nil {
		return nil, err
	}
	m := answer{"type": "delayed_message", "text": shown[0], "user": ID(Person, c.user.ID), "team": teamID}
	if c.user.BotType != 0 {
		m["bot_id"] = ID(Bot, c.user.ID)
	}
	return answer{"channel": p.id(), "scheduled_message_id": scheduledID(id), "post_at": at, "message": m}, nil
}

func scheduledList(c *call) (answer, error) {
	limit, after, err := c.page(100, 1000)
	if err != nil {
		return nil, err
	}
	from, err := numbers(after)
	if err != nil {
		return nil, err
	}
	var only *place
	if c.args["channel"] != "" {
		p, err := c.place("channel")
		if err != nil {
			return nil, err
		}
		only = &p
	}
	ends := map[string]float64{"oldest": 0, "latest": 1e15}
	for name := range ends {
		if text := c.args[name]; text != "" {
			if ends[name], err = strconv.ParseFloat(text, 64); err != nil {
				return nil, fail("invalid_ts_" + name)
			}
		}
	}
	rows, err := c.DB.Query(c.r.Context(), `SELECT s.scheduled_id, s.send_at, s.content, s.channel_id, o.conversation_id, coalesce(cardinality(o.people), 0) FROM scheduled_messages s
		LEFT JOIN conversations o ON o.people = ARRAY(SELECT DISTINCT id FROM unnest(s.people || s.user_id) AS id ORDER BY id)
		WHERE s.user_id = $1 AND s.failed IS NULL AND s.send_at BETWEEN $2::float8 AND $3::float8 ORDER BY s.send_at, s.scheduled_id`, c.user.ID, ends["oldest"], ends["latest"])
	if err != nil {
		return nil, err
	}
	all, texts := []answer{}, []string{}
	var id, at int64
	var content string
	var channel, conversation *int64
	var people int
	_, err = pgx.ForEachRow(rows, []any{&id, &at, &content, &channel, &conversation, &people}, func() error {
		where := ""
		switch {
		case channel != nil:
			where = ID(Channel, *channel)
		case conversation != nil && people > 2:
			where = ID(Group, *conversation)
		case conversation != nil:
			where = ID(Direct, *conversation)
		}
		if only == nil || only.id() == where {
			all = append(all, answer{"id": scheduledID(id), "channel_id": where, "post_at": at})
			texts = append(texts, content)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	first := min(int(min(from, mostFound*mostFound)), len(all))
	last, next := min(first+limit, len(all)), ""
	if last < len(all) {
		next = num(int64(last))
	}
	all = all[first:last]
	if texts, err = c.slack(texts[first:last]); err != nil {
		return nil, err
	}
	for i := range all {
		all[i]["text"] = texts[i]
	}
	return answer{"scheduled_messages": all, "response_metadata": more(next)}, nil
}

func unschedule(c *call) (answer, error) {
	p, err := c.place("channel")
	if err != nil {
		return nil, err
	}
	text := c.args["scheduled_message_id"]
	id, err := strconv.ParseInt(strings.TrimPrefix(text, "Q"), 36, 64)
	if err != nil || scheduledID(id) != text {
		return nil, fail("invalid_scheduled_message_id")
	}
	var there bool
	if err := c.DB.QueryRow(c.r.Context(), `SELECT EXISTS (SELECT FROM scheduled_messages s WHERE scheduled_id = $1 AND user_id = $2 AND CASE WHEN $4::bigint[] IS NULL
		THEN channel_id = $3 ELSE ARRAY(SELECT DISTINCT id FROM unnest(s.people || s.user_id) AS id ORDER BY id) = $4 END)`, id, c.user.ID, p.ID, p.people).Scan(&there); err != nil {
		return nil, err
	}
	if !there {
		return nil, fail("invalid_scheduled_message_id")
	}
	err = c.do("delete-scheduled-message", map[string]string{"scheduled_message_id": num(id)}, nil, nil)
	var refused *zulipapi.Error
	if errors.As(err, &refused) && refused.Status == http.StatusNotFound {
		err = fail("invalid_scheduled_message_id")
	}
	return answer{}, err
}
