// Adapted from Zulip: zerver/lib/narrow.py and zerver/lib/validator.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. A filter for channels or people chooses
// ranges of messages, and one for messages goes into each range.

package messages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/access"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

// term is one filter: channel, topic, sender and so on.
type term struct {
	operator string
	operand  json.RawMessage
	negated  bool
}

var (
	channelOperators = []string{"channel", "stream"}
	peopleOperators  = []string{"dm", "pm-with", "pm_with"}
)

// filters are the terms of a request.
type filters []term

func (f *filters) UnmarshalJSON(data []byte) error {
	var list []json.RawMessage
	if err := json.Unmarshal(data, &list); err != nil {
		return err
	}
	*f = make(filters, len(list))
	for i, one := range list {
		if err := (*f)[i].read(fmt.Sprintf("narrow[%d]", i), one); err != nil {
			return err
		}
	}
	return nil
}

// read takes one of the list. name is its place in an error.
func (t *term) read(name string, data []byte) error {
	wrongTerm := func(what string) error { return zulipapi.Fail("Invalid " + name + ": Value error, " + what) }
	var pair []json.RawMessage
	if json.Unmarshal(data, &pair) == nil {
		if len(pair) != 2 || json.Unmarshal(pair[0], &t.operator) != nil || !isText(pair[1]) {
			return wrongTerm("element is not a string pair")
		}
		t.operand = pair[1]
		return nil
	}
	var object struct {
		Operator *json.RawMessage `json:"operator"`
		Operand  *json.RawMessage `json:"operand"`
		Negated  json.RawMessage  `json:"negated"`
	}
	if json.Unmarshal(data, &object) != nil {
		return wrongTerm("dict or list required")
	}
	if object.Operand == nil {
		return wrongTerm("operand is missing")
	}
	if object.Operator == nil {
		return wrongTerm("operator is missing")
	}
	if json.Unmarshal(*object.Operator, &t.operator) != nil {
		return zulipapi.Fail("operator is not a string")
	}
	if object.Negated != nil && (string(object.Negated) == "null" || json.Unmarshal(object.Negated, &t.negated) != nil) {
		return zulipapi.Fail(name + `["negated"] is not a boolean`)
	}
	t.operand = *object.Operand
	number := json.Unmarshal(t.operand, new(int64)) == nil
	switch {
	case slices.Contains([]string{"channel", "stream", "id", "sender", "group-pm-with", "dm-including", "mentions", "with"}, t.operator):
		if !isText(t.operand) && !number {
			return zulipapi.Fail("operand is not a string or integer")
		}
	case slices.Contains([]string{"dm", "pm-with"}, t.operator):
		if !isText(t.operand) && json.Unmarshal(t.operand, new([]int64)) != nil {
			return zulipapi.Fail("operand is not a string or an integer list")
		}
	case !isText(t.operand):
		return zulipapi.Fail("operand is not a string")
	}
	return nil
}

func isText(raw json.RawMessage) bool {
	return string(raw) != "null" && json.Unmarshal(raw, new(string)) == nil
}

func (t term) text() (text string) {
	_ = json.Unmarshal(t.operand, &text)
	return strings.ReplaceAll(text, "\x00", "\uFFFF") // no name has it
}

func (t term) number() (id int64, ok bool) {
	ok = json.Unmarshal(t.operand, &id) == nil
	return id, ok
}

// shown is the operand in an error.
func (t term) shown() string {
	if isText(t.operand) {
		return t.text()
	}
	return string(t.operand)
}

func badNarrow(what string) error {
	return &zulipapi.Error{Code: "BAD_NARROW", Message: "Invalid narrow operator: " + what, Data: map[string]any{"desc": what}}
}

// narrow is a list of filters as SQL.
type narrow struct {
	search   []string
	positive []string
	count    int
	args     []any // the first is the person
	// history is whether it looks at all that they may read, and not only at what
	// they received.
	history bool
	// unread is whether it looks only at what is between the ranges of what they read.
	unread bool
	// cut is whether a search ended early, so that there may be more than it found.
	cut bool
	// followed is whether it looks only at the topics that they follow.
	followed bool
	// inChannel is whether a filter names a channel, muted or not.
	inChannel bool
	// flags lets the query start at the sparse index for stars or mentions.
	flags string
	// ranges are conditions for a range r, and messages for a message m.
	ranges, messages []string
	// nothing is set if they may not read the channel that they ask for.
	nothing bool
}

func (n *narrow) arg(value any) string {
	n.args = append(n.args, value)
	return "$" + strconv.Itoa(len(n.args))
}

func (n *narrow) from() string {
	from := "received($1)"
	if n.history {
		from = "readable($1)"
	}
	if n.unread {
		gaps := "SELECT r.*, g.after AS low, g.before AS high FROM " + from + " r JOIN unread_gaps($1) g ON "
		from = "(" + gaps + "g.channel_id = r.channel_id UNION ALL " + gaps + "g.conversation_id = r.conversation_id)"
	}
	if n.byTopic() {
		from = "(SELECT r.*, t.topic AS followed FROM " + from + " r JOIN user_topics t ON t.user_id = $1 AND t.policy = 3 AND t.channel_id = r.channel_id)"
	}
	return from
}

// byTopic says whether it goes through the topics that they follow. With the gaps of what
// they read, each of those would come with each topic.
func (n *narrow) byTopic() bool { return n.followed && !n.unread }

// conditions are those for a message m.
func (n *narrow) conditions() []string {
	if n.followed && n.unread {
		return append(slices.Clone(n.messages), inFollowedTopic)
	}
	return n.messages
}

// inRange is the condition for a message m in a range r.
func (n *narrow) inRange() (is string) {
	if n.unread {
		is = " AND m.message_id > r.low AND m.message_id < r.high"
	}
	if n.byTopic() {
		is += " AND lower(m.topic) = lower(r.followed)"
	}
	return is
}

// loud leaves out muted topics, and muted channels unless one is named.
func (n *narrow) loud() *narrow {
	other := *n
	other.messages = append(slices.Clone(n.messages), "NOT "+inMutedTopic)
	if !n.inChannel {
		other.messages = append(other.messages, "NOT "+inMutedChannel)
		other.ranges = append(slices.Clone(n.ranges), "NOT coalesce("+silentRange+", false)")
	}
	return &other
}

// unless turns a condition around. One that is null counts as false.
func unless(negated bool, condition string) string {
	if negated {
		return "NOT coalesce(" + condition + ", false)"
	}
	return condition
}

func (s *Service) narrow(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, terms []term) (*narrow, error) {
	n := &narrow{args: []any{c.User.ID}}
	terms, err := followWith(ctx, tx, c.User.ID, terms)
	if err != nil {
		return nil, err
	}
	person := func(t term) (id int64, err error) {
		id, ok := t.number()
		if !ok {
			id, err = s.People.ByAddress(ctx, tx, c, t.text())
		} else if err = tx.QueryRow(ctx, "SELECT user_id FROM users WHERE user_id = $1", id).Scan(&id); errors.Is(err, pgx.ErrNoRows) {
			id, err = 0, nil
		}
		if err == nil && id == 0 {
			err = badNarrow("unknown user " + t.shown())
		}
		return id, err
	}
	places, channels, direct, onlyReceived, marked := 0, false, false, false, false
	for _, t := range terms {
		rangeIs := func(condition string) { n.ranges = append(n.ranges, unless(t.negated, condition)) }
		messageIs := func(condition string) { n.messages = append(n.messages, unless(t.negated, condition)) }
		// silent chooses messages that are muted, or all others.
		silent := func(wanted bool) {
			if wanted {
				n.ranges = append(n.ranges, "NOT "+loudRange)
				n.messages = append(n.messages, "("+inMutedTopic+" OR "+inMutedChannel+")")
			} else {
				n.ranges = append(n.ranges, "NOT coalesce("+silentRange+", false)")
				n.messages = append(n.messages, "NOT "+inMutedTopic, "NOT "+inMutedChannel)
			}
		}
		// No message is in a channel and between people.
		if !t.negated {
			switch t.operator {
			case "channel", "stream", "channels", "streams", "topic":
				channels = true
			case "dm", "pm-with", "pm_with", "dm-including", "group-pm-with", "group_pm_with":
				direct = true
			}
		}
		switch t.operator {
		case "channel", "stream":
			n.inChannel = true
			id, _ := t.number()
			var open bool
			err := tx.QueryRow(ctx, `SELECT c.channel_id, f.can_open FROM channels c JOIN channels_for($1) f USING (channel_id)
				WHERE CASE WHEN $4 THEN lower(c.name) = lower($3) ELSE c.channel_id = $2 END`, c.User.ID, id, strings.TrimSpace(t.text()), isText(t.operand)).Scan(&id, &open)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, badNarrow("unknown channel " + t.shown())
			}
			if err != nil {
				return nil, err
			}
			rangeIs("r.channel_id = " + n.arg(id))
			if !t.negated {
				places++
				n.history = true
				n.nothing = n.nothing || !open || places > 1
			}
		case "channels", "streams":
			switch t.text() {
			case "public":
				rangeIs("r.channel_id IN (SELECT channel_id FROM channels WHERE NOT private)")
				if !t.negated && c.User.Role != auth.Guest {
					n.history = true
				}
			case "web-public":
				rangeIs("false") // there are none
			case "archived":
				rangeIs("r.channel_id IN (SELECT channel_id FROM channels WHERE archived)")
			default:
				return nil, badNarrow("unknown channels operand " + t.text())
			}
		case "topic":
			topic := t.text()
			if topic == EmptyTopic {
				topic = ""
			}
			if !t.negated {
				n.ranges = append(n.ranges, "r.channel_id IS NOT NULL")
			}
			messageIs("lower(m.topic) = lower(" + n.arg(topic) + ")")
		case "is":
			switch t.text() {
			case "resolved":
				messageIs("starts_with(m.topic, '✔ ')")
			case "dm", "private":
				onlyReceived = true
				channels, direct = channels || t.negated, direct || !t.negated
				rangeIs("r.conversation_id IS NOT NULL")
			case "unread":
				if t.negated {
					n.messages = append(n.messages, `(coalesce(m.channel_id * 2, m.conversation_id * 2 + 1) NOT IN (SELECT place FROM places_of($1))
						OR in_a_range($1, coalesce(m.channel_id * 2, m.conversation_id * 2 + 1), m.message_id))`)
				} else {
					n.unread = true
					marked = true // it can be from before they came
				}
			case "starred", "mentioned", "alerted":
				condition := "'starred' = ANY(f.flags)"
				if t.text() == "mentioned" {
					condition = hasMention
				}
				if t.text() == "alerted" {
					condition = hasAlert
				}
				if !t.negated && n.flags == "" {
					marked = true
					n.flags = condition
				} else {
					messageIs("EXISTS (SELECT FROM message_flags f WHERE f.user_id = $1 AND f.message_id = m.message_id AND " + condition + ")")
				}
			case "followed":
				if t.negated {
					n.messages = append(n.messages, "NOT "+inFollowedTopic)
				} else {
					n.followed = true
				}
			case "muted":
				silent(!t.negated)
			default:
				return nil, badNarrow("unknown 'is' operand " + t.text())
			}
		case "sender":
			id, err := person(t)
			if err != nil {
				return nil, err
			}
			messageIs("m.sender_id = " + n.arg(id))
		case "near":
		case "id":
			id, err := strconv.ParseInt(t.shown(), 10, 64)
			if err != nil || id < 0 {
				return nil, badNarrow("Invalid message ID")
			}
			messageIs("m.message_id = " + n.arg(id))
		case "dm", "pm-with", "pm_with":
			ids, addresses, err := readPeople(t.operand)
			unknown := badNarrow("unknown user in " + t.shown())
			if err != nil {
				return nil, unknown
			}
			for _, address := range addresses {
				id, err := s.People.ByAddress(ctx, tx, c, address)
				if err != nil {
					return nil, err
				}
				ids = append(ids, id)
			}
			var all bool
			if err := tx.QueryRow(ctx, "SELECT NOT EXISTS (SELECT FROM unnest($1::bigint[]) AS id WHERE NOT EXISTS (SELECT FROM users WHERE user_id = id))", ids).Scan(&all); err != nil {
				return nil, err
			}
			if !all {
				return nil, unknown
			}
			if len(ids) == 0 {
				rangeIs("false")
				continue
			}
			ids = append(ids, c.User.ID)
			slices.Sort(ids)
			rangeIs("r.conversation_id = (SELECT conversation_id FROM conversations WHERE people = " + n.arg(slices.Compact(ids)) + ")")
		case "dm-including", "group-pm-with", "group_pm_with":
			id, err := person(t)
			if err != nil {
				return nil, err
			}
			several := ""
			if t.operator != "dm-including" {
				several = " AND cardinality(people) > 2"
			}
			rangeIs("r.conversation_id IN (SELECT conversation_id FROM conversation_people JOIN conversations USING (conversation_id) WHERE user_id = " + n.arg(id) + several + ")")
		case "in":
			switch t.text() {
			case "home":
				silent(t.negated)
			case "all":
			default:
				return nil, badNarrow("unknown 'in' operand " + t.text())
			}
		case "has":
			switch t.text() {
			case "link", "image":
				messageIs("EXISTS (SELECT FROM message_search x WHERE x.message_id=m.message_id AND x." + t.text() + ")")
			case "reaction":
				messageIs("EXISTS (SELECT 1 FROM reactions r WHERE r.message_id = m.message_id)")
			case "attachment":
				messageIs("EXISTS (SELECT 1 FROM message_files mf WHERE mf.message_id = m.message_id)")
			default:
				return nil, notYet("has:" + t.text())
			}
		case "mentions":
			id, err := person(t)
			if err != nil {
				return nil, err
			}
			messageIs("EXISTS (SELECT FROM message_flags f WHERE f.message_id=m.message_id AND f.user_id=" + n.arg(id) + " AND 'mentioned'=ANY(f.flags))" +
				// The flag also stands for groups. This filter is only for people's own names.
				" AND strpos(m.rendered_content, " + n.arg(fmt.Sprintf(`class="user-mention" data-user-id="%d"`, id)) + ") > 0")
		case "search":
			if err := n.addSearch(ctx, tx, t); err != nil {
				return nil, err
			}
		default:
			return nil, badNarrow("unknown operator " + t.operator)
		}
		if channels && direct {
			return nil, badNarrow("No message can be both a channel message and direct message")
		}
	}
	n.history = (n.history || marked) && !onlyReceived
	return n, nil
}

// notYet refuses a filter instead of giving a wrong list. M3, M7 and W4 bring
// the ones that are left.
func notYet(what string) error {
	return badNarrow("Whisperwell doesn't support " + what + " yet")
}

// followWith puts the place of a message instead of the one in the filters, so that a
// link still works after its messages have moved. A message that someone may not read
// is like one that isn't there.
func followWith(ctx context.Context, tx pgx.Tx, person int64, terms []term) ([]term, error) {
	at := slices.IndexFunc(terms, func(t term) bool { return t.operator == "with" })
	if at < 0 {
		return terms, nil
	}
	with := terms[at]
	terms = slices.Delete(slices.Clone(terms), at, at+1)
	if slices.ContainsFunc(terms, func(t term) bool { return t.operator == "with" }) {
		return nil, &zulipapi.Error{Code: "BAD_NARROW", Message: "Invalid narrow operator combination: Duplicate 'with' operators.", Data: map[string]any{"desc": "Duplicate 'with' operators."}}
	}
	wrong := badNarrow("Invalid 'with' operator")
	id, err := strconv.ParseInt(strings.TrimSpace(with.shown()), 10, 64)
	if err != nil {
		return nil, wrong
	}
	found, err := access.Readable(ctx, tx, person, []int64{id})
	if err != nil {
		return nil, err
	}
	is := func(names ...string) func(term) bool {
		return func(t term) bool { return slices.Contains(names, t.operator) }
	}
	if len(found) == 0 {
		if slices.ContainsFunc(terms, is(peopleOperators...)) || slices.ContainsFunc(terms, is(channelOperators...)) && slices.ContainsFunc(terms, is("topic")) {
			return terms, nil
		}
		return nil, wrong
	}
	var channel *int64
	var topic *string
	var all []int64
	err = tx.QueryRow(ctx, "SELECT m.channel_id, m.topic, v.people FROM messages m LEFT JOIN conversations v USING (conversation_id) WHERE m.message_id = $1", id).Scan(&channel, &topic, &all)
	if err != nil {
		return nil, err
	}
	place := func(operator string, operand any) term {
		raw, _ := json.Marshal(operand)
		return term{operator: operator, operand: raw}
	}
	terms = slices.DeleteFunc(terms, is(append([]string{"topic"}, append(channelOperators, peopleOperators...)...)...))
	if channel != nil {
		return append([]term{place("channel", *channel), place("topic", *topic)}, terms...), nil
	}
	return append([]term{place("dm", all)}, terms...), nil
}

// noEnd is a number that no message reaches.
const noEnd = "9223372036854775807"

// find returns the numbers of up to limit messages from a number on, without going
// through the others: the newest of those up to it, or the oldest of those after.
func (n *narrow) find(ctx context.Context, tx pgx.Tx, down bool, from int64, limit int) ([]int64, error) {
	args := slices.Clone(n.args)
	args = append(args, from, limit)
	bound, order := "m.message_id >= $"+strconv.Itoa(len(args)-1), "ORDER BY m.message_id"
	if down {
		bound, order = "m.message_id <= $"+strconv.Itoa(len(args)-1), "ORDER BY m.message_id DESC"
	}
	most := "$" + strconv.Itoa(len(args))
	if len(n.search) > 0 {
		return n.searchIDs(ctx, tx, args, bound, order, most, from, limit)
	}
	where := bound + n.inRange()
	for _, condition := range n.conditions() {
		where += " AND " + condition
	}
	// A range of a channel has two parts: what was sent in it, and what was moved into
	// it later and is older.
	pick := func(limit string) string {
		part := func(condition string) string {
			return "(SELECT m.message_id FROM messages m WHERE " + condition + " AND " + where + " " + order + " LIMIT " + limit + ")"
		}
		return part("m.channel_id = r.channel_id AND m.message_id > r.after AND m.message_id <= coalesce(r.until, "+noEnd+") AND m.arrival <= coalesce(r.until, "+noEnd+")") +
			" UNION ALL " + part("m.channel_id = r.channel_id AND m.arrival > m.message_id AND m.message_id <= r.after AND m.arrival > r.after AND m.arrival <= coalesce(r.until, "+noEnd+")") +
			" UNION ALL " + part("m.conversation_id = r.conversation_id") +
			" " + strings.ReplaceAll(order, "m.message_id", "message_id") + " LIMIT " + limit
	}
	if n.flags != "" {
		sql, args := only("WITH mine AS MATERIALIZED (SELECT * FROM "+n.from()+" r"+n.chosen()+") SELECT m.message_id FROM messages m JOIN message_flags f USING (message_id) WHERE f.user_id = $1 AND "+n.flags+" AND "+
			strings.Join(append([]string{bound}, n.conditions()...), " AND ")+n.reached()+" "+order+" LIMIT "+most, args)
		rows, err := tx.Query(ctx, sql, args...)
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, pgx.RowTo[int64])
	}
	// The first of each range, then as many ranges as could be needed, then from those.
	sql := "WITH mine AS MATERIALIZED (SELECT * FROM " + n.from() + " r" + n.chosen() + `), nearest AS MATERIALIZED (
			SELECT r.*, m.message_id FROM mine r CROSS JOIN LATERAL (` + pick("1") + ") m " + order + " LIMIT " + most + `
		) SELECT m.message_id FROM nearest r CROSS JOIN LATERAL (` + pick(most) + ") m " + order + " LIMIT " + most
	sql, args = only(sql, args)
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// reached is the condition that a message m is in one of the ranges.
func (n *narrow) reached() string {
	return ` AND (EXISTS (SELECT FROM mine r WHERE r.channel_id = m.channel_id AND m.arrival > r.after AND m.arrival <= coalesce(r.until, ` + noEnd + `)` + n.inRange() + `)
		OR EXISTS (SELECT FROM mine r WHERE r.conversation_id = m.conversation_id` + n.inRange() + `))`
}

func (n *narrow) chosen() string {
	if len(n.ranges) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(n.ranges, " AND ")
}

// among returns those of the messages that the filters find, in their order.
func (n *narrow) among(ctx context.Context, tx pgx.Tx, ids []int64) ([]int64, error) {
	args := append(slices.Clone(n.args), ids)
	where := fmt.Sprintf("m.message_id = ANY($%d)", len(args))
	if len(n.search) > 0 {
		if err := searchTimeout(ctx, tx, 0); err != nil {
			return nil, err
		}
		where += " AND EXISTS (SELECT FROM message_search x WHERE x.message_id=m.message_id AND " + strings.Join(n.search, " AND ") + ")"
	}
	for _, condition := range n.conditions() {
		where += " AND " + condition
	}
	if n.flags != "" {
		where += " AND EXISTS (SELECT FROM message_flags f WHERE f.user_id = $1 AND f.message_id = m.message_id AND " + n.flags + ")"
	}
	rows, err := tx.Query(ctx, "WITH mine AS MATERIALIZED (SELECT * FROM "+n.from()+" r"+n.chosen()+") SELECT m.message_id FROM messages m WHERE "+where+n.reached()+" ORDER BY m.message_id", args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}
