package imports

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/occupysaas/whisperwell/internal/auth"
	places "github.com/occupysaas/whisperwell/internal/channels"
	"github.com/occupysaas/whisperwell/internal/files"
	"github.com/occupysaas/whisperwell/internal/markup"
	"github.com/occupysaas/whisperwell/internal/people"
	"github.com/occupysaas/whisperwell/internal/webhooks"
)

// person is what the steps need of someone in the export.
type person struct {
	id        int64
	email     string
	active    bool
	emoticons bool
	member    bool // by role
	waiting   bool // to become a full member
	// away is the last message that Zulip kept notes about, for someone who was away for
	// weeks. Without a value they weren't.
	away *int64
}

type place struct {
	channel bool
	id      int64
}

// base is read at each start, as more than one step needs it.
type base struct {
	people map[int64]*person
	owner  *person
	// bots of Zulip's server itself, by their number, which no table of people has.
	bots     map[int64]string
	places   map[int64]place   // by Zulip's number of a recipient
	inside   map[int64][]int64 // who is in a place now, by the number of the recipient
	programs map[int64]string
}

const noticesBot = "notification-bot"

// paused says whether it's a bot that Zulip sends messages to, or that runs inside of it. The
// first need a new token in their service, and we don't have the others, so they are turned off.
func paused(kind *int64) bool { return kind != nil && *kind > auth.WebhookBot }

func (i *Import) learn() error {
	b := base{people: map[int64]*person{}, bots: map[int64]string{}, places: map[int64]place{}, inside: map[int64][]int64{}, programs: map[int64]string{}}
	joined, days := map[int64]time.Time{}, int64(0)
	one := func(r row) error {
		p := &person{id: r.id("id"), email: strings.ToLower(r.text("delivery_email")), active: r.yes("is_active") && !paused(maybe[int64](r, "bot_type")), emoticons: r.yes("translate_emoticons")}
		if r.yes("long_term_idle") {
			p.away = maybe[int64](r, "last_active_message_id")
			if p.away == nil {
				r.fail("last_active_message_id", "is empty")
			}
		}
		if r.id("role") == 400 {
			p.member, joined[p.id] = true, r.time("date_joined")
		}
		b.people[p.id] = p
		if p.active && r.null("bot_type") && r.id("role") == 100 &&
			(i.step > 0 && p.id == i.state.Owner || i.step == 0 && (i.Owner == "" && (b.owner == nil || p.id < b.owner.id) || i.Owner != "" && strings.EqualFold(i.Owner, p.email))) {
			b.owner = p
		}
		return nil
	}
	err := i.x.each("realm", map[string]func(row) error{
		"zerver_realm":                   func(r row) error { days = r.id("waiting_period_threshold"); return nil },
		"zerver_userprofile":             one,
		"zerver_userprofile_mirrordummy": one,
		"zerver_userprofile_crossrealm": func(r row) error {
			name, _, _ := strings.Cut(r.text("email"), "@")
			b.bots[r.id("id")] = name
			return nil
		},
		"zerver_recipient": func(r row) error {
			kind := r.id("type")
			if kind != 2 && kind != 3 {
				return fmt.Errorf("%s: number %d is of the kind %d, which Zulip 13 doesn't have", r.table, r.id("id"), kind)
			}
			b.places[r.id("id")] = place{kind == 2, r.id("type_id")}
			return nil
		},
		"zerver_subscription": func(r row) error {
			if r.yes("active") {
				b.inside[r.id("recipient")] = append(b.inside[r.id("recipient")], r.id("user_profile"))
			}
			return nil
		},
		"zerver_client": func(r row) error {
			b.programs[r.id("id")] = markup.Cut(r.text("name"), 30, "…")
			return nil
		},
	})
	if err != nil {
		return err
	}
	for id, since := range joined {
		b.people[id].waiting = time.Since(since) < time.Duration(days)*24*time.Hour
	}
	if b.owner == nil {
		if i.Owner != "" {
			return errors.New("the export has no active owner with that address")
		}
		return errors.New("the export has no active owner. If it has only the data of people who agreed, one of the owners has to be among them. If it's a public one, at least administrators have to see that owner's address")
	}
	i.base = b
	return nil
}

// private leaves the values out of an error of the database, as they are people's data.
func private(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		return fmt.Errorf("%s (%s) %s", pg.Message, pg.Code, pg.ConstraintName)
	}
	return err
}

func named(number int64, names ...string) (string, bool) {
	if number < 1 || number > int64(len(names)) {
		return "", false
	}
	return names[number-1], true
}

// organization saves everything that has few rows.
func (i *Import) organization(ctx context.Context, tx pgx.Tx, password string) error {
	i.state = state{Groups: map[int64]int64{}, Saved: map[string]int64{}, Left: map[string]int64{}, Owner: i.owner.id}
	// A new server has a channel already. Nobody is in it, and Zulip's have their own numbers.
	if _, err := tx.Exec(ctx, "DELETE FROM channels"); err != nil {
		return err
	}
	// Whatever has a trigger here.
	return quietly(ctx, tx, []string{"users", "groups", "group_members", "group_groups", "channels", "channel_folders", "subscriptions",
		"conversations", "conversation_people", "permissions", "message_settings"}, func() error {
		for _, part := range []func(context.Context, pgx.Tx) error{i.serverBot, func(ctx context.Context, tx pgx.Tx) error { return i.savePeople(ctx, tx, password) },
			i.groups, i.channels, i.conversations, i.settings, i.choices, i.pictures} {
			if err := part(ctx, tx); err != nil {
				return private(err)
			}
		}
		return nil
	})
}

// serverBot gives our own bot the number of Zulip's, so that the conversations with it go
// on, and nobody else has its number.
func (i *Import) serverBot(ctx context.Context, tx pgx.Tx) error {
	id := int64(0)
	for number, name := range i.bots {
		if name == noticesBot {
			id = number
		}
	}
	if id == 0 {
		for number := range i.people {
			id = max(id, number)
		}
		for number := range i.bots {
			id = max(id, number)
		}
		id++
	}
	if i.people[id] != nil {
		return errors.New("realm.json: a person has the number of the notification bot")
	}
	_, err := tx.Exec(ctx, `WITH old AS (DELETE FROM users WHERE server_bot = 'notices' RETURNING *)
		INSERT INTO users (user_id, email, display_name, password_hash, role, bot_type, email_visibility, server_bot, created_at)
		OVERRIDING SYSTEM VALUE SELECT $1, email || '.', display_name, '', role, bot_type, email_visibility, NULL, created_at FROM old`, id)
	if err != nil {
		return err
	}
	// In two steps, because the old row is there until the first ends.
	_, err = tx.Exec(ctx, "UPDATE users SET email = rtrim(email, '.'), server_bot = 'notices' WHERE user_id = $1", id)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "INSERT INTO readers VALUES ($1)", id)
	return err
}

// otherBot adds one of Zulip's own bots that we don't have, turned off, once something is from it.
func (i *Import) otherBot(ctx context.Context, tx pgx.Tx, id int64) error {
	name, ok := i.bots[id]
	if !ok {
		return errors.New("something is from a person who isn't in the export")
	}
	if name == noticesBot {
		return nil
	}
	shown := map[string]string{"welcome-bot": "Welcome Bot", "emailgateway": "Email Gateway"}[name]
	if shown == "" {
		shown = "Bot " + strconv.FormatInt(id, 10)
	}
	done, err := tx.Exec(ctx, `INSERT INTO users (user_id, email, display_name, password_hash, active, bot_type, email_visibility)
		OVERRIDING SYSTEM VALUE VALUES ($1, $2, $3, '', false, 1, 1) ON CONFLICT (user_id) DO NOTHING`, id, fmt.Sprintf("bot-%d@whisperwell.invalid", id), shown)
	if err != nil || done.RowsAffected() == 0 {
		return err
	}
	_, err = tx.Exec(ctx, "INSERT INTO readers VALUES ($1)", id)
	return err
}

func (i *Import) savePeople(ctx context.Context, tx pgx.Tx, password string) error {
	users := into("users", `user_id email display_name password_hash active created_at role email_visibility language time_zone
		settings edited_settings bot_type bot_owner_id sends_to listens_to listens_to_all picture_version`)
	readers := into("readers", "user_id")
	roles := map[int64]int64{}
	bots := map[int64]int64{} // our last row for them, by their owner
	unknown := 0
	chosen, err := i.x.chosen()
	if err != nil {
		return err
	}
	one := func(r row) error {
		id := r.id("id")
		in := people.Settings(func(name string) (any, bool) {
			raw, ok := r.fields[name]
			var value any
			_ = json.Unmarshal(raw, &value)
			return value, ok
		})
		unknown += len(in.Unknown)
		edited := []string{}
		if chosen != nil {
			edited = append(edited, chosen[strconv.FormatInt(id, 10)]...)
		} else {
			for name := range in.Values {
				edited = append(edited, name)
			}
			if in.Language != nil {
				edited = append(edited, "default_language")
			}
		}
		// Zulip's export doesn't say whether someone chose this or an administrator did, so
		// they are asked again.
		if !slices.Contains(edited, "allow_private_data_export") || chosen == nil {
			delete(in.Values, "allow_private_data_export")
			edited = slices.DeleteFunc(edited, func(name string) bool { return name == "allow_private_data_export" })
		}
		slices.Sort(edited)
		hash := ""
		if id == i.owner.id {
			hash = password
		}
		active := r.yes("is_active")
		kind := maybe[int64](r, "bot_type")
		if kind != nil {
			if *kind < 1 || *kind > 4 {
				r.fail("bot_type", "is unknown")
			}
			if paused(kind) && active {
				active = false
				if *kind == auth.OutgoingBot {
					i.state.leave("bots that answer from another server. They are turned off until they are turned on and their service has a new token", 1)
				} else {
					i.state.leave("bots of a kind that isn't built yet. They are turned off", 1)
				}
			}
		}
		roles[id] = r.id("role")
		if owner := maybe[int64](r, "bot_owner"); owner != nil && kind != nil {
			bots[id] = *owner
		}
		var owner *int64
		if kind != nil {
			owner = maybe[int64](r, "bot_owner")
		}
		users.add(id, strings.ToLower(r.text("delivery_email")), r.text("full_name"), hash, active, r.time("date_joined"), r.id("role"),
			in.Visibility, in.Language, in.TimeZone, in.Values, edited, kind, owner, nil, nil,
			kind != nil && r.yes("default_all_public_streams"), max(1, r.id("avatar_version")))
		readers.add(id)
		return nil
	}
	if err := i.x.each("realm", map[string]func(row) error{"zerver_userprofile": one, "zerver_userprofile_mirrordummy": one}); err != nil {
		return err
	}
	services := into("bot_services", "user_id address format token secret")
	if err := i.x.each("realm", map[string]func(row) error{"zerver_service": func(r row) error {
		format := r.id("interface")
		if format != 2 {
			format = 1
		}
		token, secret := webhooks.NewSecrets()
		services.add(r.id("user_profile"), r.text("base_url"), format, token, secret)
		return nil
	}}); err != nil {
		return err
	}
	i.state.leave("settings of people with a value that doesn't exist here", unknown)
	i.state.Saved["people and bots"] = int64(len(users.rows))
	if err := saveAll(ctx, tx, users, readers, services); err != nil {
		return err
	}
	// A bot never has a higher role than its owner here.
	_, err = tx.Exec(ctx, `UPDATE users b SET role = o.role FROM users o WHERE o.user_id = b.bot_owner_id AND b.role < o.role`)
	return err
}

// groupColumns are the columns of a table that say who may do something.
func groupColumns(ctx context.Context, tx pgx.Tx, table string) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT attname::text FROM pg_attribute WHERE attrelid = $1::regclass AND attnum > 0 AND NOT attisdropped
		AND attname LIKE '%\_group' ORDER BY attnum`, table)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (i *Import) group(r row, name string) int64 {
	id, ok := i.state.Groups[r.id(name)]
	if !ok {
		r.fail(name, "is a group that isn't in the export")
	}
	return id
}

func (i *Import) groups(ctx context.Context, tx pgx.Tx) error {
	rows, err := tx.Query(ctx, "SELECT name, group_id FROM groups WHERE system")
	if err != nil {
		return err
	}
	ours := map[string]int64{}
	var name string
	var id, next int64
	if _, err = pgx.ForEachRow(rows, []any{&name, &id}, func() error { ours[name], next = id, max(next, id); return nil }); err != nil {
		return err
	}
	settings, err := groupColumns(ctx, tx, "groups")
	if err != nil {
		return err
	}
	columns := "group_id name description created_at creator_id deactivated " + strings.Join(settings, " ")
	unnamed, withNames := into("groups", "group_id"), into("groups", columns)
	members, inside := into("group_members", "group_id user_id"), into("group_groups", "group_id inside")
	system := map[int64]bool{}
	all := []int64{}
	namedRows := []row{}
	seen := map[int64]bool{}
	err = i.x.each("realm", map[string]func(row) error{
		"zerver_usergroup": func(r row) error { all = append(all, r.id("id")); return nil },
		"zerver_namedusergroup": func(r row) error {
			seen[r.id("usergroup_ptr")] = true
			if r.yes("is_system_group") {
				own, ok := ours[r.text("name")]
				if !ok {
					return fmt.Errorf("%s: number %d is a group of Zulip's that isn't known", r.table, r.id("id"))
				}
				i.state.Groups[r.id("usergroup_ptr")] = own
				system[r.id("usergroup_ptr")] = true
				return nil
			}
			namedRows = append(namedRows, r)
			return nil
		},
	})
	if err != nil {
		return err
	}
	for _, old := range all {
		if system[old] {
			continue
		}
		next++
		i.state.Groups[old] = next
		if !seen[old] {
			unnamed.add(next)
		}
	}
	// We have no waiting period. So as long as somebody still waits, what is for full members
	// goes to a group with those who are. Otherwise the others could read more than in Zulip.
	waiting := 0
	for _, p := range i.people {
		if p.waiting {
			waiting++
		}
	}
	if waiting > 0 {
		next++
		row := []any{next, "full members at the import", "Those who had waited long enough in Zulip", time.Now(), nil, false}
		for _, s := range settings {
			who := ours["role:administrators"]
			if s == "can_mention_group" {
				who = ours["role:everyone"]
			}
			row = append(row, who)
		}
		withNames.add(row...)
		inside.add(next, ours["role:moderators"])
		for _, r := range i.people {
			if r.member && !r.waiting {
				members.add(next, r.id)
			}
		}
		for theirs, own := range i.state.Groups {
			if own == ours["role:fullmembers"] {
				i.state.Groups[theirs] = next
			}
		}
		i.state.leave("new members who were still waiting to become full ones. What was for full members is for the group \"full members at the import\" now", waiting)
	}
	for _, r := range namedRows {
		row := []any{i.group(r, "usergroup_ptr"), r.text("name"), r.text("description"), when(maybe[float64](r, "date_created")), maybe[int64](r, "creator"), r.yes("deactivated")}
		for _, s := range settings {
			row = append(row, i.group(r, s))
		}
		withNames.add(row...)
		if *r.problem != nil {
			return *r.problem
		}
	}
	err = i.x.each("realm", map[string]func(row) error{
		"zerver_usergroupmembership": func(r row) error {
			if !system[r.id("user_group")] { // those follow from the roles
				members.add(i.group(r, "user_group"), r.id("user_profile"))
			}
			return nil
		},
		"zerver_groupgroupmembership": func(r row) error {
			if !system[r.id("supergroup")] {
				inside.add(i.group(r, "supergroup"), i.group(r, "subgroup"))
			}
			return nil
		},
	})
	if err != nil {
		return err
	}
	i.state.Saved["groups with a name"] = int64(len(withNames.rows))
	i.state.Saved["people in groups"] = int64(len(members.rows))
	return saveAll(ctx, tx, unnamed, withNames, members, inside)
}

func when(seconds *float64) any {
	if seconds == nil {
		return nil
	}
	return moment(*seconds)
}

func (i *Import) channels(ctx context.Context, tx pgx.Tx) error {
	settings, err := groupColumns(ctx, tx, "channels")
	if err != nil {
		return err
	}
	folders := into("channel_folders", "folder_id name description place creator_id created_at archived")
	channels := into("channels", `channel_id name description creator_id created_at archived private shared_history is_default default_push
		topics_policy folder_id message_retention_days `+strings.Join(settings, " "))
	subscriptions := into("subscriptions", `user_id channel_id active color muted pinned desktop_notifications audible_notifications
		push_notifications email_notifications wildcard_mentions_notify`)
	defaults := map[int64]bool{}
	err = i.x.each("realm", map[string]func(row) error{
		"zerver_defaultstream": func(r row) error { defaults[r.id("stream")] = true; return nil },
		"zerver_channelfolder": func(r row) error {
			folders.add(r.id("id"), r.text("name"), r.text("description"), r.id("order"), maybe[int64](r, "creator"), r.time("date_created"), r.yes("is_archived"))
			return nil
		},
		"zerver_subscription": func(r row) error {
			at, ok := i.places[r.id("recipient")]
			if !ok {
				r.fail("recipient", "isn't in the export")
			}
			if at.channel {
				color := r.text("color")
				if !places.ValidColor(color) {
					color = "#c2c2c2"
				}
				subscriptions.add(r.id("user_profile"), at.id, r.yes("active"), color, r.yes("is_muted"), r.yes("pin_to_top"),
					maybe[bool](r, "desktop_notifications"), maybe[bool](r, "audible_notifications"), maybe[bool](r, "push_notifications"),
					maybe[bool](r, "email_notifications"), maybe[bool](r, "wildcard_mentions_notify"))
			}
			return nil
		},
	})
	if err != nil {
		return err
	}
	err = i.x.each("realm", map[string]func(row) error{"zerver_stream": func(r row) error {
		id, private, archived := r.id("id"), r.yes("invite_only"), r.yes("deactivated")
		policy, ok := named(r.id("topics_policy"), "inherit", "allow_empty_topic", "disable_empty_topic", "empty_topic_only")
		if !ok {
			r.fail("topics_policy", "is unknown")
		}
		if r.yes("is_web_public") {
			i.state.leave("channels that anyone on the internet could read. Now one needs an account", 1)
		}
		days := maybe[int64](r, "message_retention_days")
		if days != nil && *days <= 0 {
			*days = -1 // for ever
		}
		one := []any{id, r.text("name"), markup.Cut(r.text("description"), 1024, "…"), maybe[int64](r, "creator"), r.time("date_created"), archived, private,
			!private || r.yes("history_public_to_subscribers"), defaults[id] && !private && !archived, r.yes("default_push_notifications"),
			policy, maybe[int64](r, "folder"), days}
		for _, s := range settings {
			one = append(one, i.group(r, s))
		}
		channels.add(one...)
		return nil
	}})
	if err != nil {
		return err
	}
	i.state.Saved["channels"] = int64(len(channels.rows))
	i.state.Saved["people in channels, or who left them"] = int64(len(subscriptions.rows))
	if err := saveAll(ctx, tx, folders, channels, subscriptions); err != nil {
		return err
	}
	// Only now there are channels for bots to write to.
	return i.x.each("realm", map[string]func(row) error{"zerver_userprofile": func(r row) error {
		if r.null("bot_type") || r.null("default_sending_stream") && r.null("default_events_register_stream") {
			return nil
		}
		_, err := tx.Exec(ctx, "UPDATE users SET sends_to = $2, listens_to = $3 WHERE user_id = $1", r.id("id"),
			maybe[int64](r, "default_sending_stream"), maybe[int64](r, "default_events_register_stream"))
		return err
	}})
}

func (i *Import) conversations(ctx context.Context, tx pgx.Tx) error {
	conversations, inside := into("conversations", "conversation_id people"), into("conversation_people", "conversation_id user_id")
	err := i.x.each("realm", map[string]func(row) error{"zerver_huddle": func(r row) error {
		id := r.id("id")
		who := slices.Clone(i.inside[r.id("recipient")])
		slices.Sort(who)
		who = slices.Compact(who)
		if size := maybe[int64](r, "group_size"); size != nil && int(*size) != len(who) || len(who) == 0 {
			r.fail("group_size", "isn't the number of people in it")
			return nil
		}
		conversations.add(id, who)
		for _, p := range who {
			inside.add(id, p)
			if i.people[p] == nil {
				if err := i.otherBot(ctx, tx, p); err != nil {
					return err
				}
			}
		}
		return nil
	}})
	if err != nil {
		return err
	}
	i.state.Saved["conversations"] = int64(len(conversations.rows))
	return saveAll(ctx, tx, conversations, inside)
}

// settings are those of the organization.
func (i *Import) settings(ctx context.Context, tx pgx.Tx) error {
	permissions, err := groupColumns(ctx, tx, "permissions")
	if err != nil {
		return err
	}
	limit := func(r row, name string) *int64 {
		if n := maybe[int64](r, name); n != nil && *n > 0 {
			return n
		}
		return nil
	}
	err = i.x.each("realm", map[string]func(row) error{
		"zerver_realm": func(r row) error {
			set, values := []string{}, []any{}
			for n, name := range permissions {
				set = append(set, fmt.Sprintf("%s = $%d", name, n+1))
				values = append(values, i.group(r, name))
			}
			if *r.problem != nil {
				return nil
			}
			if _, err := tx.Exec(ctx, "UPDATE permissions SET "+strings.Join(set, ", "), values...); err != nil {
				return err
			}
			history, ok := named(r.id("message_edit_history_visibility_policy"), "all", "moves", "none")
			if !ok {
				r.fail("message_edit_history_visibility_policy", "is unknown")
				return nil
			}
			// Our own exports from before there were previews don't have this.
			links := r.fields["inline_url_embed_preview"] != nil && r.yes("inline_url_embed_preview")
			if _, err := tx.Exec(ctx, `UPDATE message_settings SET allow_message_editing = $1, message_content_edit_limit_seconds = $2,
				message_content_delete_limit_seconds = $3, message_edit_history_visibility_policy = $4, move_messages_within_stream_limit_seconds = $5,
				move_messages_between_streams_limit_seconds = $6, message_content_allowed_in_email_notifications = $7, message_retention_days = $8, inline_url_embed_preview = $9`,
				r.yes("allow_message_editing"), limit(r, "message_content_edit_limit_seconds"), limit(r, "message_content_delete_limit_seconds"), history,
				limit(r, "move_messages_within_stream_limit_seconds"), limit(r, "move_messages_between_streams_limit_seconds"),
				r.yes("message_content_allowed_in_email_notifications"), limit(r, "message_retention_days"), links); err != nil {
				return err
			}
			if r.id("waiting_period_threshold") > 0 {
				i.state.leave("waiting period. It isn't built yet, so new people are full members at once", 1)
			}
			if r.yes("emails_restricted_to_domains") {
				i.state.leave("list of domains that new people's addresses had to have", 1)
			}
			return nil
		},
		"zerver_realmuserdefault": func(r row) error {
			in := people.Settings(func(name string) (any, bool) {
				raw, ok := r.fields[name]
				var value any
				_ = json.Unmarshal(raw, &value)
				return value, ok
			})
			if in.Language != nil && *in.Language != "en" {
				in.Values["default_language"] = *in.Language
			}
			_, err := tx.Exec(ctx, "UPDATE user_defaults SET settings = $1, email_visibility = $2", in.Values, in.Visibility)
			return err
		},
	})
	return err
}

// choices are the smaller tables: what the organization set up, and what people chose.
func (i *Import) choices(ctx context.Context, tx pgx.Tx) error {
	linkifiers := into("linkifiers", "id position pattern url_template example_input reverse_template alternative_url_templates")
	fields := into("profile_fields", "id name kind hint data position summary required editable matching")
	emoji := into("realm_emoji", "emoji_id name author_id deactivated path picture still")
	mutes := into("user_mutes", "user_id muted since")
	words := into("alert_words", "user_id word")
	topics := into("user_topics", "user_id channel_id topic policy updated_at")
	statuses := into("user_statuses", "user_id text emoji_name emoji_code emoji_kind")
	known := map[int64]people.ImportedField{}
	kinds := map[int64]int64{}
	custom := map[string]bool{}
	accepted := []markup.Linkifier{}
	const noEmoji = "emoji without a picture that can be read"
	err := i.x.each("realm", map[string]func(row) error{
		"zerver_realmfilter": func(r row) error {
			one := markup.Linkifier{Pattern: r.text("pattern"), Template: r.text("url_template")}
			example, reverse, others := maybe[string](r, "example_input"), maybe[string](r, "reverse_template"), read[[]string](r, "alternative_url_templates")
			if *r.problem != nil {
				return nil
			}
			value := func(s *string) string {
				if s == nil {
					return ""
				}
				return *s
			}
			err := one.Validate(value(example), value(reverse), others)
			if err == nil {
				_, err = markup.CompileRules(append(slices.Clone(accepted), one))
			}
			if err != nil {
				i.state.leave("linkifiers with a pattern that doesn't work here", 1)
				return nil
			}
			accepted = append(accepted, one)
			linkifiers.add(r.id("id"), len(accepted), one.Pattern, one.Template, example, reverse, others)
			return nil
		},
		"zerver_customprofilefield": func(r row) error {
			one, ok := people.NewImportedField(r.text("name"), int(r.id("field_type")), r.text("hint"), r.text("field_data"),
				r.yes("display_in_profile_summary"), r.yes("use_for_user_matching"))
			if *r.problem == nil && !ok {
				i.state.leave("fields of profiles that nobody could set up here", 1)
				return nil
			}
			known[r.id("id")], kinds[r.id("id")] = one, r.id("field_type")
			fields.add(r.id("id"), r.text("name"), r.id("field_type"), r.text("hint"), r.text("field_data"), r.id("order"),
				r.yes("display_in_profile_summary"), r.yes("required"), r.yes("editable_by_user"), r.yes("use_for_user_matching"))
			return nil
		},
		"zerver_realmemoji": func(r row) error {
			data, err := i.picture("emoji", fmt.Sprintf("%d/emoji/images/%s", r.id("realm"), r.text("file_name")))
			if *r.problem != nil {
				return nil
			}
			var picture, still []byte
			if err == nil {
				picture, still, err = files.EmojiPicture(ctx, data)
			}
			author := maybe[int64](r, "author")
			if author == nil {
				author = &i.owner.id // Zulip has none for the oldest
			}
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				i.state.leave(noEmoji, 1)
				return nil
			}
			name, _, _ := strings.Cut(path.Base(r.text("file_name")), ".")
			end := ".png"
			if still != nil {
				end = ".gif"
			}
			custom[strconv.FormatInt(r.id("id"), 10)] = true
			// Its number is in the name, as two emoji could have the same picture's name.
			emoji.add(r.id("id"), r.text("name"), author, r.yes("deactivated"), fmt.Sprintf("%d-%s%s", r.id("id"), name, end), picture, still)
			return nil
		},
		"zerver_muteduser": func(r row) error {
			mutes.add(r.id("user_profile"), r.id("muted_user"), r.time("date_muted"))
			return nil
		},
		"zerver_alertword": func(r row) error {
			words.add(r.id("user_profile"), r.text("word"))
			return nil
		},
		"zerver_usertopic": func(r row) error {
			if policy := r.id("visibility_policy"); policy != 0 {
				topics.add(r.id("user_profile"), r.id("stream"), r.text("topic_name"), policy, r.time("last_updated"))
			}
			return nil
		},
	})
	if err != nil {
		return err
	}
	if err := saveAll(ctx, tx, linkifiers, fields, emoji, mutes, words, topics); err != nil {
		return err
	}
	values := into("profile_values", "user_id field_id value rendered")
	err = i.x.each("realm", map[string]func(row) error{
		"zerver_customprofilefieldvalue": func(r row) error {
			value := r.text("value")
			field, ok := known[r.id("field")]
			if *r.problem != nil || !ok || value == "" {
				return nil
			}
			ok, err := field.Takes(ctx, tx, value)
			if err != nil {
				return err
			}
			if !ok {
				i.state.leave("answers in profiles that nobody could write here, such as an address that isn't one", 1)
				return nil
			}
			var html *string
			if kind := kinds[r.id("field")]; kind == 1 || kind == 2 {
				if html, err = people.Formatted(ctx, tx, value); err != nil {
					return err
				}
			}
			values.add(r.id("user_profile"), r.id("field"), value, html)
			return nil
		},
		"zerver_userstatus": func(r row) error {
			text, name, code, kind := r.text("status_text"), r.text("emoji_name"), r.text("emoji_code"), r.text("reaction_type")
			if name != "" && !knownEmoji(custom, kind, code) {
				name, code, kind = "", "", "unicode_emoji"
			}
			if text != "" || name != "" {
				statuses.add(r.id("user_profile"), markup.Cut(text, 60, "…"), name, code, kind)
			}
			return nil
		},
	})
	if err != nil {
		return err
	}
	for what, table := range map[string]string{
		"scheduled messages. They aren't built yet": "zerver_scheduledmessage", "saved snippets. They aren't built yet": "zerver_savedsnippet",
		"playgrounds for code. They aren't built yet": "zerver_realmplayground", "settings that services gave their bots": "zerver_botconfigdata",
	} {
		i.state.leave(what, int(i.x.counts["realm"][table]))
	}
	i.state.Saved["linkifiers"], i.state.Saved["emoji"] = int64(len(accepted)), int64(len(custom))
	return saveAll(ctx, tx, values, statuses)
}

func knownEmoji(custom map[string]bool, kind, code string) bool {
	switch kind {
	case "realm_emoji":
		return custom[code]
	case "unicode_emoji":
		return markup.KnownEmojiCode(code)
	}
	return kind == "zulip_extra_emoji" && code == "zulip"
}

// picture reads the picture as it was uploaded, or else the smaller one of Zulip's.
func (i *Import) picture(folder, name string) ([]byte, error) {
	f, err := i.x.file(folder, name+".original")
	if errors.Is(err, fs.ErrNotExist) {
		f, err = i.x.file(folder, name)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	const most = files.PersonMiB << 20
	data, err := io.ReadAll(io.LimitReader(f, most+1))
	if err == nil && len(data) > most {
		err = errors.New("the picture is too large")
	}
	return data, err
}

// pictures are those of people.
func (i *Import) pictures(ctx context.Context, tx pgx.Tx) error {
	var records []struct {
		Person int64  `json:"user_profile_id"`
		Path   string `json:"path"`
	}
	if err := i.x.whole("avatars/records.json", &records); err != nil {
		return err
	}
	chosen := map[int64]string{}
	for _, r := range records {
		if name, ok := strings.CutSuffix(r.Path, ".original"); ok {
			chosen[r.Person] = name
		}
	}
	uploaded := map[int64]bool{}
	one := func(r row) error { uploaded[r.id("id")] = r.text("avatar_source") == "U"; return nil }
	if err := i.x.each("realm", map[string]func(row) error{"zerver_userprofile": one, "zerver_userprofile_mirrordummy": one}); err != nil {
		return err
	}
	saved := int64(0)
	for id, theirs := range uploaded {
		if !theirs {
			continue
		}
		data, err := i.picture("avatars", chosen[id])
		var picture *files.PersonPicture
		if err == nil {
			picture, err = files.NewPicture(ctx, data)
		}
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			i.state.leave("pictures of people that can't be read", 1)
			continue
		}
		if _, err := files.SavePicture(ctx, tx, id, picture, true); err != nil {
			return err
		}
		saved++
	}
	i.state.Saved["pictures of people"] = saved
	return nil
}
