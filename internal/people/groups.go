// Adapted from Zulip: zerver/views/user_groups.py, zerver/lib/user_groups.py,
// zerver/actions/user_groups.py and zerver/models/groups.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. Groups that a sign-in provider
// manages are ours, and one lock keeps two changes from making a circle.

// Package people answers the operations for people and groups, and says who is in
// which group.
package people

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/whisperwell/internal/access"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/httpapi"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

// Service answers the operations for people and groups.
type Service struct {
	DB   *pgxpool.Pool
	Auth *auth.Service
}

// Routes adds our own operations: Zulip's list of members has no pages and no names,
// and its documented API has no permissions.
func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("PUT /whisperwell/1/presence", s.Auth.Require(s.changePresence))
	mux.HandleFunc("GET /whisperwell/1/group/{groupId}/member", s.Auth.Require(s.members))
	mux.HandleFunc("GET /whisperwell/1/history", s.Auth.Require(s.history))
	mux.HandleFunc("GET /whisperwell/1/permissions", s.Auth.Require(s.permissions))
	mux.HandleFunc("PUT /whisperwell/1/permissions/{name}", s.Auth.Require(s.changePermission))
}

// Groups adds Zulip's operations for groups.
func (s *Service) Groups(a *zulipapi.API) {
	a.Handle("get-user-groups", noGuests(s.getGroups))
	a.Handle("create-user-group", noGuests(s.createGroup))
	a.Handle("update-user-group", noGuests(s.updateGroup))
	a.Handle("deactivate-user-group", s.deactivateGroup)
	a.Handle("update-user-group-members", noGuests(s.updateMembers))
	a.Handle("update-user-group-subgroups", noGuests(s.updateSubgroups))
	a.Handle("get-user-group-members", noGuests(s.getMembers))
	a.Handle("get-is-user-group-member", noGuests(s.isMember))
	a.Handle("get-user-group-subgroups", noGuests(s.getSubgroups))
}

// The system groups that the code asks for by name.
const (
	nobodyGroup   = "role:nobody"
	everyoneGroup = "role:everyone"
	internetGroup = "role:internet"
)

const maxGroupName = 100

var (
	errNoGroup          = zulipapi.Fail("Invalid user group")
	errGroupDeactivated = zulipapi.Fail("User group is deactivated.")
	errGuest            = zulipapi.Fail("Not allowed for guest users")
	errProviderManages  = zulipapi.Fail("A sign-in provider manages this group. Change who is in it there.")
)

func noGuests(h zulipapi.Handler) zulipapi.Handler {
	return func(c *zulipapi.Call) (any, error) {
		if c.User.Role == auth.Guest {
			return nil, errGuest
		}
		return h(c)
	}
}

// setting is one of the settings that say who may do something in a group.
type setting struct {
	name string
	// everyone says whether guests can have it.
	everyone bool
	// somebody says that it can't be nobody.
	somebody bool
	// usual is the system group that has it in a new group. Without one it's
	// whoever makes the group.
	usual string
}

var (
	canAdd     = setting{name: "can_add_members_group"}
	canJoin    = setting{name: "can_join_group", usual: nobodyGroup}
	canLeave   = setting{name: "can_leave_group", everyone: true, usual: everyoneGroup}
	canManage  = setting{name: "can_manage_group"}
	canMention = setting{name: "can_mention_group", everyone: true, usual: everyoneGroup}
	canRemove  = setting{name: "can_remove_members_group", usual: nobodyGroup}

	groupSettings = []setting{canAdd, canJoin, canLeave, canManage, canMention, canRemove}
)

// may says whether u is someone whom a setting with this group as its value allows.
func may(ctx context.Context, tx pgx.Tx, u auth.User, s setting, value int64) (ok bool, err error) {
	if !s.everyone && u.Role == auth.Guest {
		return false, nil
	}
	return access.InGroup(ctx, tx, u.ID, value)
}

// group is a group with a name.
type group struct {
	id          int64
	name        string
	description string
	system      bool
	deactivated bool
	managed     bool // by a provider
	settings    map[string]int64
}

// findGroup reads a group with a name.
func findGroup(ctx context.Context, tx pgx.Tx, id int64, deactivatedToo bool) (group, error) {
	g := group{id: id, settings: map[string]int64{}}
	values := make([]int64, len(groupSettings))
	into := []any{&g.name, &g.description, &g.system, &g.deactivated, &g.managed}
	sql := "SELECT name, description, system, deactivated, EXISTS (SELECT FROM provider_groups p WHERE p.group_id = g.group_id)"
	for i, s := range groupSettings {
		sql += ", " + s.name
		into = append(into, &values[i])
	}
	err := tx.QueryRow(ctx, sql+" FROM groups g WHERE group_id = $1 AND name IS NOT NULL", id).Scan(into...)
	if errors.Is(err, pgx.ErrNoRows) {
		return g, errNoGroup
	}
	if err != nil {
		return g, err
	}
	for i, s := range groupSettings {
		g.settings[s.name] = values[i]
	}
	if g.deactivated && !deactivatedToo {
		return g, errGroupDeactivated
	}
	return g, nil
}

// changeable finds a group that u may change by one of the settings. Whoever
// manages it or all groups may change everything. The caller holds the lock of
// auth.Service.Change.
func changeable(ctx context.Context, tx pgx.Tx, u auth.User, id int64, deactivatedToo bool, by ...setting) (group, error) {
	g, err := findGroup(ctx, tx, id, deactivatedToo)
	if err != nil {
		return g, err
	}
	if g.system {
		return g, errNotAllowed
	}
	var ok bool
	err = tx.QueryRow(ctx, "SELECT manages_group($1, $2)", u.ID, id).Scan(&ok)
	for _, s := range by {
		if ok || err != nil {
			break
		}
		ok, err = may(ctx, tx, u, s, g.settings[s.name])
	}
	if err == nil && !ok {
		err = errNotAllowed
	}
	return g, err
}

// value is what a setting can be: one group, or people and groups.
type value struct {
	group int64
	some  *some
}

type some struct {
	Members   []int64 `json:"direct_members"`
	Subgroups []int64 `json:"direct_subgroups"`
}

func (v value) MarshalJSON() ([]byte, error) {
	if v.some != nil {
		return json.Marshal(v.some)
	}
	return json.Marshal(v.group)
}

func (v *value) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || data[0] != '{' {
		id, err := strconv.ParseInt(string(data), 10, 64)
		if err != nil {
			return errWrongValue
		}
		v.group = id
		return nil
	}
	var in struct {
		Members   *[]int64 `json:"direct_members"`
		Subgroups *[]int64 `json:"direct_subgroups"`
	}
	if err := json.Unmarshal(data, &in); err != nil || in.Members == nil || in.Subgroups == nil {
		return errWrongValue
	}
	v.some = &some{Members: distinct(*in.Members), Subgroups: distinct(*in.Subgroups)}
	return nil
}

var errWrongValue = errors.New("a setting is the number of a group, or an object with direct_members and direct_subgroups")

func distinct(ids []int64) []int64 {
	out := append([]int64{}, ids...)
	slices.Sort(out)
	return slices.Compact(out)
}

func (v value) equal(w value) bool {
	if v.some == nil || w.some == nil {
		return v.some == nil && w.some == nil && v.group == w.group
	}
	return slices.Equal(v.some.Members, w.some.Members) && slices.Equal(v.some.Subgroups, w.some.Subgroups)
}

// plain turns one group alone, or nobody, into that group.
func (v value) plain(nobody int64) value {
	if v.some == nil || len(v.some.Members) > 0 || len(v.some.Subgroups) > 1 {
		return v
	}
	if len(v.some.Subgroups) == 1 {
		return value{group: v.some.Subgroups[0]}
	}
	return value{group: nobody}
}

// valueSQL is the value of the setting column as JSON.
func valueSQL(column string) string {
	return `(SELECT CASE WHEN v.name IS NOT NULL THEN to_jsonb(v.group_id) ELSE jsonb_build_object(
		'direct_members', ARRAY(SELECT p.user_id FROM group_people p WHERE p.group_id = v.group_id ORDER BY p.user_id),
		'direct_subgroups', ARRAY(SELECT i.inside FROM group_groups i WHERE i.group_id = v.group_id ORDER BY i.inside)) END
		FROM groups v WHERE v.group_id = ` + column + ")"
}

// checkPeople fails for the first of ids that isn't an active person or bot.
func checkPeople(ctx context.Context, tx pgx.Tx, ids []int64) error {
	var wrong int64
	err := tx.QueryRow(ctx, `SELECT id FROM unnest($1::bigint[]) WITH ORDINALITY AS i(id, n)
		WHERE NOT EXISTS (SELECT FROM users WHERE user_id = id AND active AND server_bot IS NULL) ORDER BY n LIMIT 1`, ids).Scan(&wrong)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err == nil {
		return zulipapi.Fail(fmt.Sprintf("Invalid user ID: %d", wrong))
	}
	return err
}

// checkGroups fails for the first of ids that isn't a group, or if one is deactivated.
func checkGroups(ctx context.Context, tx pgx.Tx, ids []int64) error {
	var id int64
	var there bool
	err := tx.QueryRow(ctx, `SELECT id, g.group_id IS NOT NULL FROM unnest($1::bigint[]) WITH ORDINALITY AS i(id, n)
		LEFT JOIN groups g ON g.group_id = id AND g.name IS NOT NULL
		WHERE g.group_id IS NULL OR g.deactivated ORDER BY g.group_id IS NULL DESC, n LIMIT 1`, ids).Scan(&id, &there)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil
	case err != nil:
		return err
	case there:
		return errGroupDeactivated
	}
	return zulipapi.Fail(fmt.Sprintf("Invalid user group ID: %d", id))
}

// saveValue checks a value for a setting and returns the group that it is now.
func saveValue(ctx context.Context, tx pgx.Tx, s setting, v value) (int64, error) {
	if v.some == nil {
		g, err := findGroup(ctx, tx, v.group, false)
		if err != nil {
			return 0, err
		}
		if g.name == internetGroup || g.name == everyoneGroup && !s.everyone || g.name == nobodyGroup && s.somebody {
			return 0, zulipapi.Fail(fmt.Sprintf("'%s' setting cannot be set to '%s' group.", s.name, g.name))
		}
		return g.id, nil
	}
	if err := checkPeople(ctx, tx, v.some.Members); err != nil {
		return 0, err
	}
	if err := checkGroups(ctx, tx, v.some.Subgroups); err != nil {
		return 0, err
	}
	return newValue(ctx, tx, *v.some)
}

// newValue makes a group without a name.
func newValue(ctx context.Context, tx pgx.Tx, v some) (id int64, err error) {
	if err := tx.QueryRow(ctx, "INSERT INTO groups (name) VALUES (NULL) RETURNING group_id").Scan(&id); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, "INSERT INTO group_members (group_id, user_id) SELECT $1, unnest($2::bigint[])", id, v.Members); err != nil {
		return 0, err
	}
	_, err = tx.Exec(ctx, "INSERT INTO group_groups (group_id, inside) SELECT $1, unnest($2::bigint[])", id, v.Subgroups)
	return id, err
}

func systemGroup(ctx context.Context, tx pgx.Tx, name string) (id int64, err error) {
	err = tx.QueryRow(ctx, "SELECT system_group($1)", name).Scan(&id)
	return id, err
}

func checkGroupName(name string) error {
	if strings.TrimSpace(name) == "" {
		return zulipapi.Fail("User group name can't be empty!")
	}
	if utf8.RuneCountInString(name) > maxGroupName {
		return zulipapi.Fail(fmt.Sprintf("User group name cannot exceed %d characters.", maxGroupName))
	}
	for _, start := range []string{"@", "role:", "user:", "stream:", "channel:"} {
		if strings.HasPrefix(name, start) {
			return zulipapi.Fail("User group name cannot start with '" + start + "'.")
		}
	}
	if strings.ContainsRune(name, 0) {
		return zulipapi.Fail("Invalid characters in user group name.")
	}
	return nil
}

// checkDescription refuses what PostgreSQL can't save.
func checkDescription(text string) error {
	if strings.ContainsRune(text, 0) {
		return zulipapi.Fail("Invalid characters in description.")
	}
	return nil
}

// groupNameTaken explains a failure to save a name that another group has.
func groupNameTaken(err error, name string) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.ConstraintName == "groups_name" {
		return zulipapi.Fail("User group '" + name + "' already exists.")
	}
	return err
}

// userGroup is a group in Zulip's format.
type userGroup struct {
	ID          int64           `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Members     []int64         `json:"members"`
	Subgroups   []int64         `json:"direct_subgroup_ids"`
	CreatorID   *int64          `json:"creator_id"`
	DateCreated *int64          `json:"date_created"`
	System      bool            `json:"is_system_group"`
	Deactivated bool            `json:"deactivated"`
	Add         json.RawMessage `json:"can_add_members_group"`
	Join        json.RawMessage `json:"can_join_group"`
	Leave       json.RawMessage `json:"can_leave_group"`
	Manage      json.RawMessage `json:"can_manage_group"`
	Mention     json.RawMessage `json:"can_mention_group"`
	Remove      json.RawMessage `json:"can_remove_members_group"`
}

func (s *Service) getGroups(c *zulipapi.Call) (any, error) {
	var in struct {
		Deactivated bool `json:"include_deactivated_groups"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	all, err := groupsIn(c.Request.Context(), s.DB, in.Deactivated, nil)
	return map[string]any{"user_groups": all}, err
}

// querier is the database, or one state of it.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// groupsIn reads the groups that people know, or one of them.
func groupsIn(ctx context.Context, db querier, deactivated bool, only *int64) ([]userGroup, error) {
	sql := `SELECT g.group_id, g.name, g.description, g.creator_id, g.created_at, g.system, g.deactivated,
		ARRAY(SELECT p.user_id FROM group_people p WHERE p.group_id = g.group_id ORDER BY p.user_id),
		ARRAY(SELECT i.inside FROM group_groups i WHERE i.group_id = g.group_id ORDER BY i.inside)`
	for _, s := range groupSettings {
		sql += ", " + valueSQL("g."+s.name)
	}
	rows, err := db.Query(ctx, sql+" FROM groups g WHERE g.name IS NOT NULL AND ($1 OR NOT g.deactivated) AND ($2::bigint IS NULL OR g.group_id = $2) ORDER BY g.group_id", deactivated, only)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (g userGroup, err error) {
		var created *time.Time
		err = row.Scan(&g.ID, &g.Name, &g.Description, &g.CreatorID, &created, &g.System, &g.Deactivated, &g.Members, &g.Subgroups,
			&g.Add, &g.Join, &g.Leave, &g.Manage, &g.Mention, &g.Remove)
		if created != nil {
			seconds := created.Unix()
			g.DateCreated = &seconds
		}
		return g, err
	})
}

func (s *Service) createGroup(c *zulipapi.Call) (any, error) {
	ctx := c.Request.Context()
	var in struct {
		Name        string  `json:"name"`
		Description string  `json:"description"`
		Members     []int64 `json:"members"`
		Subgroups   []int64 `json:"subgroups"`
		Add         *value  `json:"can_add_members_group"`
		Join        *value  `json:"can_join_group"`
		Leave       *value  `json:"can_leave_group"`
		Manage      *value  `json:"can_manage_group"`
		Mention     *value  `json:"can_mention_group"`
		Remove      *value  `json:"can_remove_members_group"`
	}
	if err := read(c, &in); err != nil {
		return nil, err
	}
	var id int64
	err := s.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
		if ok, err := access.May(ctx, tx, u.ID, access.CreateGroups); err != nil || !ok {
			return cmpError(err, errNotAllowed)
		}
		if err := checkPeople(ctx, tx, in.Members); err != nil {
			return err
		}
		if err := checkGroupName(in.Name); err != nil {
			return err
		}
		if err := checkDescription(in.Description); err != nil {
			return err
		}
		columns, places := "", ""
		args := []any{in.Name, in.Description, u.ID}
		for i, sent := range []*value{in.Add, in.Join, in.Leave, in.Manage, in.Mention, in.Remove} {
			setting := groupSettings[i]
			group, err := NewSetting(ctx, tx, u, setting, sent)
			if err != nil {
				return err
			}
			args = append(args, group)
			columns += ", " + setting.name
			places += fmt.Sprintf(", $%d", len(args))
		}
		if err := tx.QueryRow(ctx, "INSERT INTO groups (name, description, creator_id, created_at"+columns+") VALUES ($1, $2, $3, now()"+places+") RETURNING group_id", args...).Scan(&id); err != nil {
			return groupNameTaken(err, in.Name)
		}
		if _, err := tx.Exec(ctx, "INSERT INTO group_members (group_id, user_id) SELECT $1, unnest($2::bigint[])", id, distinct(in.Members)); err != nil {
			return err
		}
		if err := checkGroups(ctx, tx, in.Subgroups); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO group_groups (group_id, inside) SELECT $1, unnest($2::bigint[])", id, distinct(in.Subgroups))
		return err
	})
	return map[string]any{"group_id": id}, err
}

func cmpError(err, otherwise error) error {
	if err != nil {
		return err
	}
	return otherwise
}

// read is Call.Read for operations with settings.
func read(c *zulipapi.Call, into any) error {
	err := c.Read(into)
	if errors.Is(err, errWrongValue) {
		return zulipapi.Fail("Invalid value: " + errWrongValue.Error())
	}
	return err
}

func (s *Service) updateGroup(c *zulipapi.Call) (any, error) {
	var in struct {
		Name        *string `json:"name"`
		Description *string `json:"description"`
		Deactivated *bool   `json:"deactivated"`
		Add         *Change `json:"can_add_members_group"`
		Join        *Change `json:"can_join_group"`
		Leave       *Change `json:"can_leave_group"`
		Manage      *Change `json:"can_manage_group"`
		Mention     *Change `json:"can_mention_group"`
		Remove      *Change `json:"can_remove_members_group"`
	}
	if err := read(c, &in); err != nil {
		return nil, err
	}
	changes := []*Change{in.Add, in.Join, in.Leave, in.Manage, in.Mention, in.Remove}
	if in.Name == nil && in.Description == nil && in.Deactivated == nil && !slices.ContainsFunc(changes, func(c *Change) bool { return c != nil }) {
		return nil, zulipapi.Fail("No new data supplied")
	}
	for i, change := range changes {
		if err := change.Check(groupSettings[i]); err != nil {
			return nil, err
		}
	}
	ctx := c.Request.Context()
	return nil, s.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
		g, err := changeable(ctx, tx, u, c.ID("user_group_id"), true)
		if err != nil {
			return err
		}
		if in.Name != nil && *in.Name != g.name {
			if err := checkGroupName(*in.Name); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "UPDATE groups SET name = $2 WHERE group_id = $1", g.id, *in.Name); err != nil {
				return groupNameTaken(err, *in.Name)
			}
		}
		if in.Description != nil {
			if err := checkDescription(*in.Description); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "UPDATE groups SET description = $2 WHERE group_id = $1 AND description <> $2", g.id, *in.Description); err != nil {
				return err
			}
		}
		// Deactivating is an operation of its own.
		if in.Deactivated != nil && !*in.Deactivated {
			if _, err := tx.Exec(ctx, "UPDATE groups SET deactivated = false WHERE group_id = $1 AND deactivated", g.id); err != nil {
				return err
			}
		}
		for i, change := range changes {
			if _, err := ChangeSetting(ctx, tx, "groups", "group_id", g.id, groupSettings[i], change); err != nil {
				return err
			}
		}
		return nil
	})
}

// Change is a new value for a setting. With Old, it's refused if the setting has
// another value by now.
type Change struct {
	New *value `json:"new"`
	Old *value `json:"old"`
}

// Check refuses a change without a new value. No change at all is fine.
func (c *Change) Check(s Setting) error {
	if c != nil && c.New == nil {
		return zulipapi.Fail(s.name + `["new"] field is missing`)
	}
	return nil
}

// ChangeSetting saves a change of the row id in table, and says whether the value
// is another one now.
func ChangeSetting(ctx context.Context, tx pgx.Tx, table, key string, id int64, s Setting, c *Change) (changed bool, err error) {
	if c == nil {
		return false, nil
	}
	nobody, err := systemGroup(ctx, tx, nobodyGroup)
	if err != nil {
		return false, err
	}
	var before int64
	var data []byte
	var now value
	if err := tx.QueryRow(ctx, "SELECT t."+s.name+", "+valueSQL("t."+s.name)+" FROM "+table+" t WHERE t."+key+" = $1", id).Scan(&before, &data); err != nil {
		return false, err
	}
	if err := json.Unmarshal(data, &now); err != nil {
		return false, err
	}
	// Someone who was deactivated can leave an empty list behind, which is nobody too.
	if c.Old != nil && !c.Old.plain(nobody).equal(now.plain(nobody)) {
		return false, &zulipapi.Error{Code: "EXPECTATION_MISMATCH", Message: "'old' value does not match the expected value.", Data: map[string]any{"field_name": "old"}}
	}
	wanted := c.New.plain(nobody)
	if now.equal(wanted) {
		return false, nil
	}
	group, err := saveValue(ctx, tx, s, wanted)
	if err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, "UPDATE "+table+" SET "+s.name+" = $2 WHERE "+key+" = $1", id, group); err != nil {
		return false, err
	}
	// The value from before, if it was a group without a name. It has no other use.
	_, err = tx.Exec(ctx, "DELETE FROM groups WHERE group_id = $1 AND name IS NULL", before)
	return true, err
}

func (s *Service) deactivateGroup(c *zulipapi.Call) (any, error) {
	if err := c.Read(&struct{}{}); err != nil {
		return nil, err
	}
	ctx := c.Request.Context()
	return nil, s.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
		g, err := changeable(ctx, tx, u, c.ID("user_group_id"), false)
		if err != nil {
			return err
		}
		if g.managed {
			// People would go on joining it when they sign in.
			return zulipapi.Fail("A sign-in provider manages this group. End that in the sign-in settings first.")
		}
		objections, used, err := usesOf(ctx, tx, u, g.id)
		if err != nil {
			return err
		}
		if used {
			return &zulipapi.Error{Code: "CANNOT_DEACTIVATE_GROUP_IN_USE", Message: "Cannot deactivate user group in use.", Data: map[string]any{"objections": objections}}
		}
		_, err = tx.Exec(ctx, "UPDATE groups SET deactivated = true WHERE group_id = $1", g.id)
		return err
	})
}

// usesOf says whether a group is used, and what for, in Zulip's words. Channels that
// u doesn't know of are left out of the list, but they count.
func usesOf(ctx context.Context, tx pgx.Tx, u auth.User, id int64) (out []map[string]any, used bool, err error) {
	out = []map[string]any{}
	var around []int64
	err = tx.QueryRow(ctx, `SELECT ARRAY(SELECT group_id FROM group_groups JOIN groups USING (group_id)
		WHERE inside = $1 AND name IS NOT NULL AND NOT deactivated ORDER BY group_id)`, id).Scan(&around)
	if err != nil {
		return nil, false, err
	}
	if len(around) > 0 {
		out = append(out, map[string]any{"type": "subgroup", "supergroup_ids": around})
		used = true
	}
	for _, use := range []struct {
		kind, key, from, seen string
		settings              []setting
	}{
		{"channel", "channel_id", "channels t WHERE NOT t.archived", "t.channel_id IN (SELECT channel_id FROM channels_for($2))", ChannelSettings},
		{"realm", "id", "permissions t", "$2::bigint IS NOT NULL", permissionSettings()},
		{"user_group", "group_id", "groups t WHERE NOT t.deactivated AND t.name IS NOT NULL", "$2::bigint IS NOT NULL", groupSettings},
	} {
		names, columns := []string{}, []string{}
		for _, s := range use.settings {
			names, columns = append(names, "'"+s.name+"'"), append(columns, s.name)
		}
		rows, err := tx.Query(ctx, `SELECT t.`+use.key+`, array_agg(v.setting ORDER BY v.n), `+use.seen+` FROM (SELECT * FROM `+use.from+`) t
			CROSS JOIN LATERAL unnest(ARRAY[`+strings.Join(names, ", ")+`], ARRAY[`+strings.Join(columns, ", ")+`]) WITH ORDINALITY AS v(setting, value, n)
			WHERE v.value = $1 OR v.value IN (
				SELECT i.group_id FROM group_groups i JOIN groups n USING (group_id) WHERE i.inside = $1 AND n.name IS NULL)
			GROUP BY t.`+use.key+` ORDER BY t.`+use.key, id, u.ID)
		if err != nil {
			return nil, false, err
		}
		var user int64
		var settings []string
		var seen bool
		if _, err = pgx.ForEachRow(rows, []any{&user, &settings, &seen}, func() error {
			used = true
			if !seen {
				return nil
			}
			found := map[string]any{"type": use.kind, "settings": slices.Clone(settings)}
			if use.kind != "realm" {
				found[use.key] = user
			}
			out = append(out, found)
			return nil
		}); err != nil {
			return nil, false, err
		}
	}
	return out, used, nil
}

func (s *Service) updateMembers(c *zulipapi.Call) (any, error) {
	var in struct {
		Add             []int64 `json:"add"`
		Delete          []int64 `json:"delete"`
		AddSubgroups    []int64 `json:"add_subgroups"`
		DeleteSubgroups []int64 `json:"delete_subgroups"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	if len(in.Add)+len(in.Delete)+len(in.AddSubgroups)+len(in.DeleteSubgroups) == 0 {
		return nil, zulipapi.Fail(`Nothing to do. Specify at least one of "add", "delete", "add_subgroups" or "delete_subgroups".`)
	}
	return nil, s.changeInside(c, in.Add, in.Delete, in.AddSubgroups, in.DeleteSubgroups)
}

func (s *Service) updateSubgroups(c *zulipapi.Call) (any, error) {
	var in struct {
		Add    []int64 `json:"add"`
		Delete []int64 `json:"delete"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	if len(in.Add)+len(in.Delete) == 0 {
		return nil, zulipapi.Fail(`Nothing to do. Specify at least one of "add" or "delete".`)
	}
	return nil, s.changeInside(c, nil, nil, in.Add, in.Delete)
}

// changeInside changes who and what is directly in a group: all of it or nothing.
func (s *Service) changeInside(c *zulipapi.Call, add, remove, addGroups, removeGroups []int64) error {
	ctx, id := c.Request.Context(), c.ID("user_group_id")
	return s.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
		for _, step := range []struct {
			ids []int64
			do  func(context.Context, pgx.Tx, auth.User, int64, []int64) error
		}{{add, addMembers}, {remove, removeMembers}, {addGroups, addSubgroups}, {removeGroups, removeSubgroups}} {
			if len(step.ids) == 0 {
				continue
			}
			if err := step.do(ctx, tx, u, id, step.ids); err != nil {
				return err
			}
		}
		return nil
	})
}

func addMembers(ctx context.Context, tx pgx.Tx, u auth.User, id int64, people []int64) error {
	by := []setting{canAdd}
	if len(people) == 1 && people[0] == u.ID {
		by = append(by, canJoin)
	}
	g, err := changeable(ctx, tx, u, id, true, by...)
	if err != nil {
		return err
	}
	if g.managed {
		return errProviderManages
	}
	if err := checkPeople(ctx, tx, people); err != nil {
		return err
	}
	var already int64
	err = tx.QueryRow(ctx, "SELECT user_id FROM group_members WHERE group_id = $1 AND user_id = ANY($2) ORDER BY user_id LIMIT 1", id, people).Scan(&already)
	if err == nil {
		return zulipapi.Fail(fmt.Sprintf("User %d is already a member of this group", already))
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	_, err = tx.Exec(ctx, "INSERT INTO group_members (group_id, user_id) SELECT $1, unnest($2::bigint[])", id, distinct(people))
	return err
}

func removeMembers(ctx context.Context, tx pgx.Tx, u auth.User, id int64, people []int64) error {
	if err := checkPeople(ctx, tx, people); err != nil {
		return err
	}
	by := []setting{canRemove}
	if len(people) == 1 && people[0] == u.ID {
		by = append(by, canLeave)
	}
	g, err := changeable(ctx, tx, u, id, true, by...)
	if err != nil {
		return err
	}
	if g.managed {
		return errProviderManages
	}
	var missing int64
	err = tx.QueryRow(ctx, `SELECT id FROM unnest($2::bigint[]) WITH ORDINALITY AS i(id, n)
		WHERE NOT EXISTS (SELECT FROM group_members WHERE group_id = $1 AND user_id = id) ORDER BY n LIMIT 1`, id, people).Scan(&missing)
	if err == nil {
		return zulipapi.Fail(fmt.Sprintf("There is no member '%d' in this user group", missing))
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	_, err = tx.Exec(ctx, "DELETE FROM group_members WHERE group_id = $1 AND user_id = ANY($2)", id, people)
	return err
}

func addSubgroups(ctx context.Context, tx pgx.Tx, u auth.User, id int64, groups []int64) error {
	g, err := changeable(ctx, tx, u, id, true, canAdd)
	if err != nil {
		return err
	}
	if g.managed {
		return errProviderManages
	}
	if err := checkGroups(ctx, tx, groups); err != nil {
		return err
	}
	var already int64
	err = tx.QueryRow(ctx, "SELECT inside FROM group_groups WHERE group_id = $1 AND inside = ANY($2) ORDER BY inside LIMIT 1", id, groups).Scan(&already)
	if err == nil {
		return zulipapi.Fail(fmt.Sprintf("User group %d is already a subgroup of this group.", already))
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	var circle bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM unnest($2::bigint[]) AS i(id), groups_within(i.id) AS w WHERE w = $1)", id, groups).Scan(&circle); err != nil {
		return err
	}
	if circle {
		return zulipapi.Fail(fmt.Sprintf("User group %d is already a subgroup of one of the passed subgroups.", id))
	}
	_, err = tx.Exec(ctx, "INSERT INTO group_groups (group_id, inside) SELECT $1, unnest($2::bigint[])", id, distinct(groups))
	return err
}

func removeSubgroups(ctx context.Context, tx pgx.Tx, u auth.User, id int64, groups []int64) error {
	if _, err := changeable(ctx, tx, u, id, true); err != nil {
		return err
	}
	if err := checkGroups(ctx, tx, groups); err != nil {
		return err
	}
	var missing int64
	err := tx.QueryRow(ctx, `SELECT id FROM unnest($2::bigint[]) AS i(id)
		WHERE NOT EXISTS (SELECT FROM group_groups WHERE group_id = $1 AND inside = id) ORDER BY id LIMIT 1`, id, groups).Scan(&missing)
	if err == nil {
		return zulipapi.Fail(fmt.Sprintf("User group %d is not a subgroup of this group.", missing))
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	_, err = tx.Exec(ctx, "DELETE FROM group_groups WHERE group_id = $1 AND inside = ANY($2)", id, groups)
	return err
}

// ask runs a question about a group with a name that isn't deactivated.
func (s *Service) ask(c *zulipapi.Call, question func(ctx context.Context, tx pgx.Tx, id int64) error) error {
	ctx, id := c.Request.Context(), c.ID("user_group_id")
	return pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, err := findGroup(ctx, tx, id, false); err != nil {
			return err
		}
		return question(ctx, tx, id)
	})
}

type directOnly struct {
	Members   bool `json:"direct_member_only"`
	Subgroups bool `json:"direct_subgroup_only"`
}

func (s *Service) getMembers(c *zulipapi.Call) (any, error) {
	var in directOnly
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	ids := []int64{}
	err := s.ask(c, func(ctx context.Context, tx pgx.Tx, id int64) error {
		return tx.QueryRow(ctx, `WITH RECURSIVE within(id) AS (
				SELECT $1::bigint UNION SELECT i.inside FROM within w JOIN group_groups i ON i.group_id = w.id
					JOIN groups g ON g.group_id = i.inside WHERE NOT $2 AND NOT g.deactivated
			) SELECT ARRAY(SELECT DISTINCT user_id FROM group_people WHERE group_id IN (SELECT id FROM within) ORDER BY user_id)`, id, in.Members).Scan(&ids)
	})
	return map[string]any{"members": ids}, err
}

func (s *Service) isMember(c *zulipapi.Call) (any, error) {
	var in directOnly
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	var is bool
	err := s.ask(c, func(ctx context.Context, tx pgx.Tx, id int64) error {
		if err := Active(ctx, tx, c.ID("user_id")); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT CASE WHEN $3 THEN EXISTS (SELECT FROM group_people WHERE group_id = $2 AND user_id = $1)
			ELSE is_in_group($1, $2) END`, c.ID("user_id"), id, in.Members).Scan(&is)
	})
	return map[string]any{"is_user_group_member": is}, err
}

func (s *Service) getSubgroups(c *zulipapi.Call) (any, error) {
	var in directOnly
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	ids := []int64{}
	err := s.ask(c, func(ctx context.Context, tx pgx.Tx, id int64) error {
		return tx.QueryRow(ctx, `SELECT ARRAY(SELECT id FROM (
				SELECT inside AS id FROM group_groups WHERE group_id = $1 AND $2
				UNION SELECT w FROM groups_within($1) AS w WHERE NOT $2 AND w <> $1) AS found ORDER BY id)`, id, in.Subgroups).Scan(&ids)
	})
	return map[string]any{"subgroups": ids}, err
}

// members is a page of the people who are directly in a group, for its page in the
// administration. Those whose accounts are turned off are left out.
func (s *Service) members(w http.ResponseWriter, r *http.Request, u auth.User) error {
	if !u.Administrator() {
		return httpapi.Fail(http.StatusForbidden, "Only an administrator can see this.")
	}
	id := httpapi.ID(r, "groupId")
	var there bool
	if err := s.DB.QueryRow(r.Context(), "SELECT EXISTS (SELECT FROM groups WHERE group_id = $1 AND name IS NOT NULL)", id).Scan(&there); err != nil {
		return err
	}
	if !there {
		return httpapi.Fail(http.StatusNotFound, "The group was not found.")
	}
	return s.Auth.PeoplePage(w, r, u, "u.user_id IN (SELECT user_id FROM group_people WHERE group_id = $1)", id)
}
