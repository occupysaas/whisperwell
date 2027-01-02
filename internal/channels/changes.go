// Adapted from Zulip: zerver/views/streams.py, zerver/lib/streams.py and
// zerver/actions/streams.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. One lock holds from the question who
// may do something until it is done.

package channels

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/access"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/notices"
	"github.com/occupysaas/whisperwell/internal/people"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

// options are what both ways to make a channel have in common.
type options struct {
	Announce      bool          `json:"announce"`
	Private       bool          `json:"invite_only"`
	WebPublic     bool          `json:"is_web_public"`
	Default       bool          `json:"is_default_stream"`
	SharedHistory *bool         `json:"history_public_to_subscribers"`
	Retention     Retention     `json:"message_retention_days"`
	DefaultPush   bool          `json:"default_push_notifications"`
	TopicsPolicy  string        `json:"topics_policy"`
	Folder        *int64        `json:"folder_id"`
	Add           *people.Value `json:"can_add_subscribers_group"`
	Administer    *people.Value `json:"can_administer_channel_group"`
	CreateTopic   *people.Value `json:"can_create_topic_group"`
	DeleteAny     *people.Value `json:"can_delete_any_message_group"`
	DeleteOwn     *people.Value `json:"can_delete_own_message_group"`
	MoveOut       *people.Value `json:"can_move_messages_out_of_channel_group"`
	MoveWithin    *people.Value `json:"can_move_messages_within_channel_group"`
	Remove        *people.Value `json:"can_remove_subscribers_group"`
	Resolve       *people.Value `json:"can_resolve_topics_group"`
	Send          *people.Value `json:"can_send_message_group"`
	Subscribe     *people.Value `json:"can_subscribe_group"`
}

// settings are in the order of people.ChannelSettings.
func (o *options) settings() []*people.Value {
	return []*people.Value{o.Add, o.Administer, o.CreateTopic, o.DeleteAny, o.DeleteOwn, o.MoveOut, o.MoveWithin, o.Remove, o.Resolve, o.Send, o.Subscribe}
}

const (
	everyone = "role:everyone"
	nobody   = "role:nobody"
)

// need fails unless u has the permission.
func need(ctx context.Context, tx pgx.Tx, u auth.User, p access.Permission) error {
	ok, err := access.May(ctx, tx, u.ID, p)
	if err == nil && !ok {
		err = people.ErrNotAllowed
	}
	return err
}

// check says whether u may make a channel like this.
func (o *options) check(ctx context.Context, tx pgx.Tx, u auth.User) error {
	kind := access.CreatePublicChannel
	if o.Private {
		kind = access.CreatePrivateChannel
	}
	if err := need(ctx, tx, u, kind); err != nil {
		return err
	}
	switch {
	case o.Default && !u.Administrator():
		return people.ErrNotAllowed
	case o.Default && o.Private:
		return errDefaultPrivate
	case o.WebPublic:
		return errWebPublic
	case o.Retention.Days != nil && u.Role != auth.Owner:
		return people.ErrOwnerOnly
	}
	return nil
}

// checkAlways is what Zulip checks even if no channel is made.
func (o *options) checkAlways(ctx context.Context, tx pgx.Tx, u auth.User) error {
	if o.Folder != nil {
		if err := checkFolder(ctx, tx, *o.Folder); err != nil {
			return err
		}
	}
	if o.DefaultPush && !u.Administrator() {
		return people.ErrNotAllowed
	}
	if o.TopicsPolicy != "" && o.TopicsPolicy != "inherit" {
		return need(ctx, tx, u, access.SetTopicsPolicy)
	}
	return nil
}

func checkFolder(ctx context.Context, tx pgx.Tx, id int64) error {
	var there bool
	err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM channel_folders WHERE folder_id = $1)", id).Scan(&there)
	if err == nil && !there {
		err = errNoFolder
	}
	return err
}

// errProtected refuses a channel where people can't read what was written before
// they joined, and that says who may create a topic. "This topic is new" would
// tell them what they can't read.
var errProtected = &zulipapi.Error{Code: "BAD_REQUEST", Message: "Unsupported parameter combination: history_public_to_subscribers, can_create_topic_group",
	Data: map[string]any{"parameters": "history_public_to_subscribers, can_create_topic_group"}}

// newChannel makes a channel. The caller has checked the name, and that it's free.
func (o *options) newChannel(ctx context.Context, tx pgx.Tx, u auth.User, name, description string) (id int64, err error) {
	// The history of a public channel is for everyone.
	shared := !o.Private || o.SharedHistory != nil && *o.SharedHistory
	policy := o.TopicsPolicy
	if policy == "" {
		policy = "inherit"
	}
	columns, places := "", ""
	args := []any{name, description, u.ID, o.Private, shared, o.Default, o.DefaultPush, policy, o.Folder, o.Retention.Days}
	for i, sent := range o.settings() {
		setting := people.ChannelSettings[i]
		group, err := people.NewSetting(ctx, tx, u, setting, sent)
		if err != nil {
			return 0, err
		}
		if err := checkSetting(ctx, tx, u, setting, group, shared); err != nil {
			return 0, err
		}
		args = append(args, group)
		columns += ", " + setting.Name()
		places += fmt.Sprintf(", $%d", len(args))
	}
	err = tx.QueryRow(ctx, `INSERT INTO channels (name, description, creator_id, private, shared_history, is_default, default_push, topics_policy, folder_id, message_retention_days`+columns+`)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10`+places+") RETURNING channel_id", args...).Scan(&id)
	if err == nil {
		_, err = tx.Exec(ctx, "SELECT settle_retention()")
	}
	return id, err
}

// checkSetting refuses values that a channel can't have, or that u may not choose.
func checkSetting(ctx context.Context, tx pgx.Tx, u auth.User, setting people.Setting, group int64, shared bool) error {
	switch setting {
	case people.CanCreateTopic:
		if shared {
			return nil
		}
		is, err := people.IsSystemGroup(ctx, tx, group, everyone)
		if err == nil && !is {
			err = errProtected
		}
		return err
	case people.CanDeleteAnyMessage, people.CanDeleteOwnMessage:
		is, err := people.IsSystemGroup(ctx, tx, group, nobody)
		if err != nil || is {
			return err
		}
		return need(ctx, tx, u, access.SetDeletePolicy)
	}
	return nil
}

// found is a channel that a request names, as far as whoever asks may use it.
type found struct {
	id        int64
	name      string
	canOpen   bool
	canAdd    bool
	canRemove bool
	isNew     bool
	known     bool // whether whoever asks may know that it exists
}

// findByName returns the channels with these names, by their names in small
// letters. Archived ones are there too, because their names are taken.
func findByName(ctx context.Context, tx pgx.Tx, u auth.User, names []string) (map[string]*found, error) {
	rows, err := tx.Query(ctx, `SELECT lower(n), c.channel_id, c.name, coalesce(f.can_open, false), can_add_to_channel($1, c.channel_id), can_remove_from_channel($1, c.channel_id),
			f.channel_id IS NOT NULL OR EXISTS (SELECT FROM subscriptions s JOIN users b USING (user_id) WHERE s.channel_id = c.channel_id AND s.active AND b.bot_owner_id = $1)
		FROM unnest($2::text[]) AS n JOIN channels c ON lower(c.name) = lower(n) LEFT JOIN channels_for($1) f USING (channel_id)`, u.ID, names)
	if err != nil {
		return nil, err
	}
	all := map[string]*found{}
	var key string
	var one found
	_, err = pgx.ForEachRow(rows, []any{&key, &one.id, &one.name, &one.canOpen, &one.canAdd, &one.canRemove, &one.known}, func() error {
		channel := one
		all[key] = &channel
		return nil
	})
	return all, err
}

// key is a name as PostgreSQL compares it.
func key(ctx context.Context, tx pgx.Tx, name string) (small string, err error) {
	err = tx.QueryRow(ctx, "SELECT lower($1)", name).Scan(&small)
	return small, err
}

func (s *Service) create(c *zulipapi.Call) (any, error) {
	if c.User.Role == auth.Guest {
		return nil, people.ErrGuest
	}
	var in struct {
		options
		Name        string  `json:"name"`
		Description string  `json:"description"`
		Subscribers []int64 `json:"subscribers"`
	}
	if err := people.Read(c, &in); err != nil {
		return nil, err
	}
	if in.Retention.Wrong != nil {
		return nil, in.Retention.Wrong
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, zulipapi.Fail("name cannot be blank")
	}
	description, err := cleanDescription("description", in.Description)
	if err != nil {
		return nil, err
	}
	var id int64
	ctx := c.Request.Context()
	err = s.People.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
		if u.Role == auth.Guest {
			return people.ErrGuest
		}
		if err := checkName(name); err != nil {
			return err
		}
		// Before the name, or someone who can't make channels could find out the names
		// of private ones.
		if err := in.check(ctx, tx, u); err != nil {
			return err
		}
		taken, err := findByName(ctx, tx, u, []string{name})
		if err != nil {
			return err
		}
		if len(taken) > 0 {
			return nameTaken(name)
		}
		if err := in.checkAlways(ctx, tx, u); err != nil {
			return err
		}
		if id, err = in.newChannel(ctx, tx, u, name, description); err != nil {
			return err
		}
		ids, err := s.People.Find(ctx, tx, c, people.Principals{IDs: in.Subscribers})
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "SELECT join_channels($1, ARRAY[$2::bigint], NULL)", ids, id)
		return err
	})
	if in.Announce {
		c.Ignore("announce") // W4 brings the channel for it
	}
	return map[string]any{"id": id}, err
}

// pair is someone and a channel.
type pair struct{ person, channel int64 }

func collectPairs(rows pgx.Rows) (map[pair]bool, error) {
	all := map[pair]bool{}
	var one pair
	_, err := pgx.ForEachRow(rows, []any{&one.person, &one.channel}, func() error {
		all[one] = true
		return nil
	})
	return all, err
}

var colorForm = regexp.MustCompile(`^#[a-fA-F0-9]{3,6}$`)

// ValidColor says whether a channel can have this color.
func ValidColor(text string) bool { return colorForm.MatchString(text) }

func (s *Service) subscribe(c *zulipapi.Call) (any, error) {
	if c.User.Role == auth.Guest {
		return nil, people.ErrGuest
	}
	in := struct {
		options
		Channels []struct {
			Name        *string `json:"name"`
			Color       *string `json:"color"`
			Description *string `json:"description"`
		} `json:"subscriptions"`
		Principals people.Principals `json:"principals"`
		Fatal      bool              `json:"authorization_errors_fatal"`
		Tell       *bool             `json:"send_new_subscription_messages"`
	}{Fatal: true}
	if err := people.Read(c, &in); err != nil {
		return nil, err
	}
	if in.Retention.Wrong != nil {
		return nil, in.Retention.Wrong
	}
	names := []string{}
	for i, one := range in.Channels {
		where := fmt.Sprintf("subscriptions[%d]", i)
		if one.Name == nil {
			return nil, zulipapi.Fail(where + `["name"] field is missing: Field required`)
		}
		if one.Color != nil && !colorForm.MatchString(*one.Color) {
			return nil, zulipapi.Fail("Invalid " + where + ": Value error, color is not a valid hex color code")
		}
		if one.Description != nil {
			text, err := cleanDescription(where+`["description"]`, *one.Description)
			if err != nil {
				return nil, err
			}
			in.Channels[i].Description = &text
		}
		names = append(names, strings.TrimSpace(*one.Name))
	}
	// As in Zulip, someone who names their own address counts as adding others.
	others := len(in.Principals.Addresses) > 0 || slices.ContainsFunc(in.Principals.IDs, func(id int64) bool { return id != c.User.ID })
	var joined, already map[string][]string
	var refused []string
	tell, told := in.Tell == nil || *in.Tell, false
	ctx := c.Request.Context()
	err := s.People.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
		if u.Role == auth.Guest {
			return people.ErrGuest
		}
		joined, already, refused = map[string][]string{}, map[string][]string{}, []string{}
		if err := in.checkAlways(ctx, tx, u); err != nil {
			return err
		}
		for _, name := range names {
			if err := checkName(name); err != nil {
				return err
			}
		}
		there, err := findByName(ctx, tx, u, names)
		if err != nil {
			return err
		}
		if err := onlyOne(ctx, there); err != nil {
			return err
		}
		// Only what this very request makes is new. Everything else needs the
		// rights for a channel that exists.
		var channels []*found
		var colors []*string
		for i, name := range names {
			small, err := key(ctx, tx, name)
			if err != nil {
				return err
			}
			one := there[small]
			// Someone who can't make channels hears the same about a name that they may not know.
			if one == nil || !one.known {
				if err := in.check(ctx, tx, u); err != nil {
					return err
				}
			}
			if one == nil {
				description := ""
				if in.Channels[i].Description != nil {
					description = *in.Channels[i].Description
				}
				id, err := in.newChannel(ctx, tx, u, name, description)
				if err != nil {
					return err
				}
				one = &found{id: id, name: name, isNew: true}
				there[small] = one
			}
			if slices.Contains(channels, one) {
				continue
			}
			channels, colors = append(channels, one), append(colors, in.Channels[i].Color)
		}
		for _, one := range channels {
			if one.isNew || one.canOpen {
				continue
			}
			if in.Fatal {
				return zulipapi.Fail("Unable to access channel (" + one.name + ").")
			}
			refused = append(refused, one.name)
		}
		for _, one := range channels {
			if others && !one.isNew && one.canOpen && !one.canAdd {
				return people.ErrNotAllowed
			}
		}
		ids := []int64{u.ID}
		if others {
			if ids, err = s.People.Find(ctx, tx, c, in.Principals); err != nil {
				return err
			}
		}
		var into []*found
		var numbers []int64
		var wanted []*string
		for i, one := range channels {
			if one.isNew || one.canOpen {
				into, numbers, wanted = append(into, one), append(numbers, one.id), append(wanted, colors[i])
			}
		}
		rows, err := tx.Query(ctx, "SELECT person, channel FROM join_channels($1, $2, $3)", ids, numbers, wanted)
		if err != nil {
			return err
		}
		isNew, err := collectPairs(rows)
		if err != nil {
			return err
		}
		for _, id := range ids {
			person := strconv.FormatInt(id, 10)
			for _, one := range into {
				list := already
				if isNew[pair{id, one.id}] {
					list = joined
				}
				list[person] = append(list[person], one.name)
			}
		}
		told = len(joined) <= notices.MostPeople
		if !tell || !told {
			return nil
		}
		// Nobody hears about a channel that this request made.
		maps.DeleteFunc(isNew, func(p pair, _ bool) bool {
			return slices.ContainsFunc(into, func(one *found) bool { return one.id == p.channel && one.isNew })
		})
		about, err := concerned(ctx, tx, u, isNew, into)
		if err != nil {
			return err
		}
		return notices.Added(ctx, tx, notices.Person{ID: u.ID, Name: u.DisplayName}, about)
	})
	if err != nil {
		return nil, err
	}
	answer := map[string]any{"subscribed": joined, "already_subscribed": already}
	if !in.Fatal {
		answer["unauthorized"] = refused
	}
	if tell {
		answer["new_subscription_messages_sent"] = told
	}
	if in.Announce {
		c.Ignore("announce") // W4
	}
	return answer, nil
}

// concerned is who gets a message about what u changed: people other than u, no bots.
func concerned(ctx context.Context, tx pgx.Tx, u auth.User, changed map[pair]bool, channels []*found) (map[int64][]notices.Channel, error) {
	ids := []int64{}
	for one := range changed {
		if one.person != u.ID {
			ids = append(ids, one.person)
		}
	}
	rows, err := tx.Query(ctx, "SELECT user_id FROM users WHERE user_id = ANY($1) AND bot_type IS NULL", ids)
	if err != nil {
		return nil, err
	}
	ids, err = pgx.CollectRows(rows, pgx.RowTo[int64])
	about := map[int64][]notices.Channel{}
	for _, id := range ids {
		for _, one := range channels {
			if changed[pair{id, one.id}] {
				about[id] = append(about[id], notices.Channel{ID: one.id, Name: one.name})
			}
		}
	}
	return about, err
}

func (s *Service) unsubscribe(c *zulipapi.Call) (any, error) {
	var in struct {
		Names      []string          `json:"subscriptions"`
		Principals people.Principals `json:"principals"`
		Tell       *bool             `json:"send_messages_to_removed_subscribers"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	for i, name := range in.Names {
		in.Names[i] = strings.TrimSpace(name)
	}
	removed, not := []string{}, []string{}
	tell, told := in.Tell == nil || *in.Tell, false
	ctx := c.Request.Context()
	err := s.People.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
		removed, not = []string{}, []string{}
		ids := []int64{u.ID}
		others := false
		if len(in.Principals.IDs)+len(in.Principals.Addresses) > 0 {
			var err error
			if ids, err = s.People.Find(ctx, tx, c, in.Principals); err != nil {
				return err
			}
			// People may take themselves and their bots out.
			if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM users WHERE user_id = ANY($2) AND user_id <> $1 AND bot_owner_id IS DISTINCT FROM $1)", u.ID, ids).Scan(&others); err != nil {
				return err
			}
		}
		for _, name := range in.Names {
			if err := checkName(name); err != nil {
				return err
			}
		}
		there, err := findByName(ctx, tx, u, in.Names)
		if err != nil {
			return err
		}
		if err := onlyOne(ctx, there); err != nil {
			return err
		}
		for _, one := range there {
			if others && one.known && !one.canRemove {
				return people.ErrNotAllowed
			}
		}
		var channels []*found
		var missing []string
		for _, name := range in.Names {
			small, err := key(ctx, tx, name)
			if err != nil {
				return err
			}
			switch one := there[small]; {
			case one == nil || !one.known:
				missing = append(missing, name)
			case !slices.Contains(channels, one):
				channels = append(channels, one)
			}
		}
		if len(missing) > 0 {
			return zulipapi.Fail("Channel(s) (" + strings.Join(missing, ", ") + ") do not exist")
		}
		var numbers []int64
		for _, one := range channels {
			numbers = append(numbers, one.id)
		}
		if _, err := tx.Exec(ctx, "SELECT watch_pairs($1, $2)", ids, numbers); err != nil {
			return err
		}
		// In this order, as someone who reads everything locks theirs.
		if _, err := tx.Exec(ctx, "SELECT FROM subscriptions WHERE user_id = ANY($1) AND channel_id = ANY($2) AND active ORDER BY user_id, channel_id FOR NO KEY UPDATE", ids, numbers); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, "UPDATE subscriptions SET active = false WHERE user_id = ANY($1) AND channel_id = ANY($2) AND active RETURNING user_id, channel_id", ids, numbers)
		if err != nil {
			return err
		}
		were, err := collectPairs(rows)
		if err != nil {
			return err
		}
		for _, id := range ids {
			for _, one := range channels {
				if were[pair{id, one.id}] {
					removed = append(removed, one.name)
				} else {
					not = append(not, one.name)
				}
			}
		}
		if !tell {
			return nil
		}
		about, err := concerned(ctx, tx, u, were, channels)
		if err != nil {
			return err
		}
		if told = len(about) > 0 && len(about) <= notices.MostPeople; !told {
			return nil
		}
		return notices.Removed(ctx, tx, notices.Person{ID: u.ID, Name: u.DisplayName}, about)
	})
	if err != nil {
		return nil, err
	}
	answer := map[string]any{"removed": removed, "not_removed": not}
	if tell {
		answer["messages_sent_to_removed_subscribers"] = told
	}
	return answer, nil
}

type onlyKey struct{}

// Only makes subscribing and unsubscribing refuse every channel but this one. A program may
// name a channel by its number, and the name can belong to another one a moment later.
func Only(ctx context.Context, channel int64) context.Context {
	return context.WithValue(ctx, onlyKey{}, channel)
}

func onlyOne(ctx context.Context, there map[string]*found) error {
	channel, ok := ctx.Value(onlyKey{}).(int64)
	if !ok {
		return nil
	}
	for _, one := range there {
		if one.id == channel {
			return nil
		}
	}
	return zulipapi.Fail("The channel was just renamed.")
}
