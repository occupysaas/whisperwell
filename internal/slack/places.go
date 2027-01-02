package slack

import (
	"context"
	"errors"
	"github.com/occupysaas/whisperwell/internal/channels"
	"github.com/occupysaas/whisperwell/internal/messages"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

func init() {
	methods["conversations.list"] = func(c *call) (answer, error) { return placeList(c, c.user.ID, false) }
	methods["users.conversations"] = func(c *call) (answer, error) {
		who := c.user.ID
		if c.args["user"] != "" {
			p, err := c.person(c.args["user"])
			if err != nil {
				return nil, err
			}
			who = p.ID
		}
		return placeList(c, who, true)
	}
	methods["conversations.info"] = placeInfo
	methods["conversations.members"] = placeMembers
	methods["conversations.open"] = openDirect
	methods["conversations.close"] = func(c *call) (answer, error) {
		p, err := c.place("channel")
		if err == nil && p.people == nil {
			err = fail("method_not_supported_for_channel_type")
		}
		c.warned = append(c.warned, "conversations stay open on this server")
		return answer{"no_op": true}, err
	}
	methods["conversations.create"] = createChannel
	methods["conversations.join"] = joinChannel
	methods["conversations.leave"] = leaveChannel
	methods["conversations.invite"] = invite
	methods["conversations.kick"] = kick
	methods["conversations.archive"] = func(c *call) (answer, error) {
		p, err := c.channel()
		switch {
		case err != nil:
			return nil, err
		case p.Archived:
			return nil, fail("already_archived")
		}
		return answer{}, c.do("archive-stream", map[string]string{"stream_id": num(p.ID)}, nil, nil)
	}
	methods["conversations.unarchive"] = func(c *call) (answer, error) {
		p, err := c.channel()
		switch {
		case err != nil:
			return nil, err
		case !p.Archived:
			return nil, fail("not_archived")
		}
		return answer{}, c.change(p, "is_archived", "false")
	}
	methods["conversations.rename"] = func(c *call) (answer, error) {
		p, err := c.channel()
		if err != nil {
			return nil, err
		}
		if err := c.change(p, "new_name", strings.TrimPrefix(c.args["name"], "#")); err != nil {
			return nil, instead(err, "invalid_name")
		}
		return c.shown(p.ID)
	}
	// A channel has one description here, and it's both.
	methods["conversations.setTopic"] = func(c *call) (answer, error) {
		if err := c.describe("topic"); err != nil {
			return nil, err
		}
		return c.shownAgain()
	}
	methods["conversations.setPurpose"] = func(c *call) (answer, error) {
		return answer{}, c.describe("purpose")
	}
}

// place is a channel, or a conversation: then it has people.
type place struct {
	ID       int64
	Name     string
	About    string
	Created  int64
	Creator  *int64
	Archived bool
	Private  bool
	General  bool
	Inside   bool // the user of the key
	Members  int
	policy   string
	people   []int64
}

const placeSQL = `SELECT c.channel_id, c.name, c.description, extract(epoch FROM c.created_at)::bigint, c.creator_id, c.archived, c.private, c.is_default, f.subscribed,
	(SELECT count(*) FROM subscriptions p JOIN users u USING (user_id) WHERE p.channel_id = c.channel_id AND p.active AND u.active), c.topics_policy
	FROM channels c JOIN channels_for($1) f USING (channel_id)`

func scanPlace(row pgx.CollectableRow) (p place, err error) {
	return p, row.Scan(&p.ID, &p.Name, &p.About, &p.Created, &p.Creator, &p.Archived, &p.Private, &p.General, &p.Inside, &p.Members, &p.policy)
}

// place finds what an argument names, if the user may know of it.
func (c *call) place(arg string) (place, error) {
	kind, n, ok := ReadID(c.args[arg])
	if !ok {
		return place{}, fail("channel_not_found")
	}
	return c.placeAt(kind, n)
}

func (c *call) placeAt(kind Kind, n int64) (place, error) {
	var all []place
	rows, err := c.DB.Query(c.r.Context(), placeSQL+" WHERE c.channel_id = $2", c.user.ID, n)
	collect := scanPlace
	if kind == Direct || kind == Group {
		rows.Close()
		rows, err = c.DB.Query(c.r.Context(), "SELECT conversation_id, people FROM conversations WHERE conversation_id = $2 AND $1 = ANY(people) AND (cardinality(people) > 2) = $3", c.user.ID, n, kind == Group)
		collect = scanDirect
	} else if kind != Channel {
		rows.Close()
		return place{}, fail("channel_not_found")
	}
	if err == nil {
		all, err = pgx.CollectRows(rows, collect)
	}
	if err == nil && len(all) == 0 {
		err = fail("channel_not_found")
	}
	if err != nil {
		return place{}, err
	}
	return all[0], nil
}

func scanDirect(row pgx.CollectableRow) (p place, err error) {
	p.Inside = true
	return p, row.Scan(&p.ID, &p.people)
}

// channel is place for what only channels have.
func (c *call) channel() (place, error) {
	p, err := c.place("channel")
	if err == nil && p.people != nil {
		err = fail("method_not_supported_for_channel_type")
	}
	return p, err
}

func (p place) id() string {
	switch {
	case p.people == nil:
		return ID(Channel, p.ID)
	case len(p.people) > 2:
		return ID(Group, p.ID)
	}
	return ID(Direct, p.ID)
}

// other is whom a conversation of two is with.
func (p place) other(me int64) int64 {
	for _, id := range p.people {
		if id != me {
			return id
		}
	}
	return me
}

func (c *call) showPlace(p place) answer {
	out := answer{"id": p.id(), "created": p.Created, "is_archived": p.Archived, "is_channel": false, "is_group": false, "is_im": false, "is_mpim": false,
		"is_private": true, "is_shared": false, "is_org_shared": false, "is_ext_shared": false, "context_team_id": teamID, "updated": p.Created * 1000}
	value := func(text string) answer { return answer{"value": text, "creator": "", "last_set": 0} }
	switch {
	case p.people == nil:
		out["name"], out["name_normalized"] = p.Name, p.Name
		out["is_channel"], out["is_group"], out["is_private"] = !p.Private, p.Private, p.Private
		out["is_member"], out["is_general"] = p.Inside, p.General
		out["creator"] = ""
		if p.Creator != nil {
			out["creator"] = ID(Person, *p.Creator)
		}
		out["topic"], out["purpose"] = value(p.About), value(p.About)
	case len(p.people) > 2:
		name := "mpdm"
		for _, id := range p.people {
			name += "-" + strings.ToLower(ID(Person, id))
		}
		out["is_mpim"], out["is_member"], out["name"] = true, true, name
		out["topic"], out["purpose"] = value(""), value("")
	default:
		out["is_im"], out["user"], out["is_open"] = true, ID(Person, p.other(c.user.ID)), true
	}
	return out
}

func (c *call) shown(id int64) (answer, error) {
	p, err := c.placeAt(Channel, id)
	if err != nil {
		return nil, err
	}
	return answer{"channel": c.showPlace(p)}, nil
}

func (c *call) shownAgain() (answer, error) {
	p, err := c.channel()
	if err != nil {
		return nil, err
	}
	return answer{"channel": c.showPlace(p)}, nil
}

// placeList lists channels and then conversations, each by number.
func placeList(c *call, who int64, inside bool) (answer, error) {
	limit, after, err := c.page(100, 1000)
	if err != nil {
		return nil, err
	}
	types := c.list("types")
	if len(types) == 0 {
		types = []string{"public_channel"}
	}
	for _, t := range types {
		if !slices.Contains([]string{"public_channel", "private_channel", "im", "mpim"}, t) {
			return nil, fail("invalid_types")
		}
	}
	has := func(t string) bool { return slices.Contains(types, t) }
	second, at := strings.CutPrefix(after, "d")
	from, err := numbers(second)
	if err != nil {
		return nil, err
	}
	var all []place
	if !at && (has("public_channel") || has("private_channel")) {
		rows, err := c.DB.Query(c.r.Context(), placeSQL+` WHERE c.channel_id > $2 AND CASE WHEN c.private THEN $3::boolean ELSE $4::boolean END AND NOT (c.archived AND $5)
			AND (NOT $6 OR EXISTS (SELECT FROM subscriptions s WHERE s.channel_id = c.channel_id AND s.user_id = $7 AND s.active))
			ORDER BY c.channel_id LIMIT $8`, c.user.ID, from, has("private_channel"), has("public_channel"), c.on("exclude_archived"), inside, who, limit+1)
		if err != nil {
			return nil, err
		}
		if all, err = pgx.CollectRows(rows, scanPlace); err != nil {
			return nil, err
		}
		from = 0
	}
	if len(all) <= limit && (has("im") || has("mpim")) {
		if !at {
			from = 0
		}
		rows, err := c.DB.Query(c.r.Context(), `SELECT conversation_id, people FROM conversations JOIN conversation_people p USING (conversation_id)
			WHERE p.user_id = $1 AND $2 = ANY(people) AND conversation_id > $3 AND CASE WHEN cardinality(people) > 2 THEN $4::boolean ELSE $5::boolean END
			ORDER BY conversation_id LIMIT $6`, c.user.ID, who, from, has("mpim"), has("im"), limit+1-len(all))
		if err != nil {
			return nil, err
		}
		directs, err := pgx.CollectRows(rows, scanDirect)
		if err != nil {
			return nil, err
		}
		all = append(all, directs...)
	}
	next := ""
	if len(all) > limit {
		all = all[:limit]
		if next = num(all[limit-1].ID); all[limit-1].people != nil {
			next = "d" + next
		}
	}
	list := []answer{}
	for _, p := range all {
		one := c.showPlace(p)
		if inside { // as in Slack, where all of them are the person's
			delete(one, "is_member")
		}
		list = append(list, one)
	}
	return answer{"channels": list, "response_metadata": more(next)}, nil
}

func placeInfo(c *call) (answer, error) {
	p, err := c.place("channel")
	if err != nil {
		return nil, err
	}
	out := c.showPlace(p)
	if c.on("include_num_members") {
		out["num_members"] = max(p.Members, len(p.people))
	}
	return answer{"channel": out}, nil
}

func placeMembers(c *call) (answer, error) {
	limit, after, err := c.page(100, 1000)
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
	ids := p.people
	if ids == nil {
		var out struct{ Subscribers []int64 }
		if err := c.do("get-subscribers", map[string]string{"stream_id": num(p.ID)}, nil, &out); err != nil {
			return nil, err
		}
		ids = out.Subscribers
	}
	members, next := []string{}, ""
	for _, id := range ids {
		if id <= from {
			continue
		}
		if len(members) == limit {
			next = num(from)
			break
		}
		members, from = append(members, ID(Person, id)), id
	}
	return answer{"members": members, "response_metadata": more(next)}, nil
}

// people reads an argument that names people.
func (c *call) people(arg string) (ids []int64, err error) {
	for _, one := range c.list(arg) {
		kind, n, ok := ReadID(one)
		if !ok || kind != Person {
			return nil, fail("user_not_found")
		}
		if !slices.Contains(ids, n) {
			ids = append(ids, n)
		}
	}
	return ids, nil
}

// direct finds the conversation with these people, and makes it if there is none yet.
func (c *call) direct(ids []int64) (p place, fresh bool, err error) {
	ids = append(slices.Clone(ids), c.user.ID)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	err = c.Auth.Begin(c.r.Context(), func(tx pgx.Tx) error {
		ctx := context.WithoutCancel(c.r.Context())
		var known, active int
		if err := tx.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE active)
			FROM (SELECT active FROM users WHERE user_id = ANY($1) AND server_bot IS NULL ORDER BY user_id FOR SHARE) u`, ids).Scan(&known, &active); err != nil {
			return err
		}
		if known < len(ids) {
			return fail("user_not_found")
		}
		err := tx.QueryRow(ctx, "SELECT conversation_id FROM conversations WHERE people = $1", ids).Scan(&p.ID)
		if fresh = errors.Is(err, pgx.ErrNoRows); fresh {
			if c.on("prevent_creation") {
				return fail("channel_not_found")
			}
			if active < len(ids) {
				return fail("user_disabled")
			}
			if err := messages.MayStart(ctx, tx, c.user, ids); err != nil {
				var refused *zulipapi.Error
				if errors.As(err, &refused) {
					err = failure{"restricted_action", refused.Message}
				}
				return err
			}
			err = tx.QueryRow(ctx, "SELECT conversation_of($1)", ids).Scan(&p.ID)
		}
		p.people, p.Inside = ids, true
		return err
	})
	return p, fresh, err
}

func openDirect(c *call) (answer, error) {
	var p place
	var fresh bool
	var err error
	if c.args["channel"] != "" {
		p, err = c.place("channel")
		if err == nil && p.people == nil {
			err = fail("method_not_supported_for_channel_type")
		}
	} else {
		var ids []int64
		if ids, err = c.people("users"); err != nil {
			return nil, err
		}
		switch {
		case len(ids) == 0:
			return nil, fail("users_list_not_supplied")
		case len(ids) > 99:
			return nil, fail("too_many_users")
		}
		p, fresh, err = c.direct(ids)
	}
	if err != nil {
		return nil, err
	}
	out := answer{"id": p.id()}
	if c.on("return_im") {
		out = answer{"id": p.id(), "created": 0, "is_im": len(p.people) <= 2, "is_open": true}
		if len(p.people) <= 2 {
			out["user"] = ID(Person, p.other(c.user.ID))
		}
	}
	return answer{"channel": out, "no_op": !fresh, "already_open": !fresh}, nil
}

func (c *call) change(p place, name, value string) error {
	return c.do("update-stream", map[string]string{"stream_id": num(p.ID)}, map[string]string{name: value}, nil)
}

func (c *call) describe(arg string) error {
	p, err := c.channel()
	if err != nil {
		return err
	}
	text := strings.TrimSpace(c.ours(c.args[arg]))
	if len([]rune(text)) > 1024 {
		return fail("too_long")
	}
	return c.change(p, "description", text)
}

func createChannel(c *call) (answer, error) {
	var out struct{ ID int64 }
	err := c.do("create-channel", nil, map[string]string{"name": strings.TrimPrefix(c.args["name"], "#"), "invite_only": text(c.on("is_private")), "subscribers": text([]int64{c.user.ID})}, &out)
	if err != nil {
		return nil, err
	}
	return c.shown(out.ID)
}

// named is c for operations that take the name of a channel. They refuse if it isn't p's any more.
func (c *call) named(p place) *call {
	one := *c
	one.r = c.r.WithContext(channels.Only(c.r.Context(), p.ID))
	return &one
}

// join takes people into a channel.
func (c *call) join(p place, ids []int64) error {
	values := map[string]string{"subscriptions": text([]answer{{"name": p.Name}})}
	if ids != nil {
		values["principals"] = text(ids)
	}
	return c.named(p).do("subscribe", nil, values, nil)
}

func joinChannel(c *call) (answer, error) {
	p, err := c.channel()
	switch {
	case err != nil:
		return nil, err
	case p.Archived:
		return nil, fail("is_archived")
	}
	if p.Inside {
		c.warned = append(c.warned, "already_in_channel")
	} else if err := c.join(p, nil); err != nil {
		return nil, err
	}
	out, err := c.shown(p.ID)
	if p.Inside && err == nil {
		out["warning"] = "already_in_channel"
	}
	return out, err
}

func leaveChannel(c *call) (answer, error) {
	p, err := c.channel()
	if err != nil {
		return nil, err
	}
	if !p.Inside {
		return answer{}, nil
	}
	return answer{}, c.named(p).do("unsubscribe", nil, map[string]string{"subscriptions": text([]string{p.Name})}, nil)
}

func invite(c *call) (answer, error) {
	p, err := c.channel()
	if err != nil {
		return nil, err
	}
	ids, err := c.people("users")
	switch {
	case err != nil:
		return nil, err
	case len(ids) == 0:
		return nil, fail("no_user")
	case p.Archived:
		return nil, fail("is_archived")
	}
	var already int
	if err := c.DB.QueryRow(c.r.Context(), "SELECT count(*) FROM subscriptions WHERE channel_id = $1 AND user_id = ANY($2) AND active", p.ID, ids).Scan(&already); err != nil {
		return nil, err
	}
	if already == len(ids) {
		return nil, fail("already_in_channel")
	}
	if err := c.join(p, ids); err != nil {
		return nil, err
	}
	return c.shown(p.ID)
}

func kick(c *call) (answer, error) {
	p, err := c.channel()
	if err != nil {
		return nil, err
	}
	ids, err := c.people("user")
	if err != nil || len(ids) != 1 {
		return nil, fail("user_not_found")
	}
	if ids[0] == c.user.ID {
		return nil, fail("cant_kick_self")
	}
	var out struct {
		Removed []string
	}
	if err := c.named(p).do("unsubscribe", nil, map[string]string{"subscriptions": text([]string{p.Name}), "principals": text(ids)}, &out); err != nil {
		return nil, err
	}
	if len(out.Removed) == 0 {
		return nil, fail("not_in_channel")
	}
	return answer{}, nil
}
