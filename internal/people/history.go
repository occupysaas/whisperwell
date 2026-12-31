package people

import (
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/api"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/httpapi"
)

// historyKinds are what the log can be narrowed to, with the tables that belong to each.
var historyKinds = map[string][]string{
	"people":      {"users", "user_settings", "user_defaults", "oidc_links"},
	"invitations": {"invitations"},
	"groups":      {"groups", "group_members", "group_groups"},
	"channels":    {"channels", "channel_folders", "subscriptions"},
	"permissions": {"permissions", "presence_settings"},
	"messages":    {"messages", "message_settings"},
	"exports":     {"exports"},
	"signIn":      {"sign_in_settings", "account_domains", "provider_groups"},
}

// limited is the action when someone can't sign in for a while, after too many attempts.
const limited = "limited"

func historyKind(table, action string) string {
	if action == limited {
		return "signIn"
	}
	for kind, tables := range historyKinds {
		if slices.Contains(tables, table) {
			return kind
		}
	}
	return "other" // of a newer server
}

// What audit_setting writes, for a group with a name and for one without.
var (
	oneGroup = regexp.MustCompile(`^group (\d+) `)
	several  = regexp.MustCompile(`^people ([\d ]+|-), groups ([\d ]+|-)$`)
)

type change struct {
	Field string  `json:"fieldName"`
	From  *string `json:"changedFrom"`
	To    *string `json:"changedTo"`
}

// referred are the numbers that a value of the log names.
type referred struct{ people, groups, channels []int64 }

func numbersIn(text string) (ids []int64) {
	for part := range strings.FieldsSeq(text) {
		if id, err := strconv.ParseInt(part, 10, 64); err == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

// refers reads a value. Without numbers of something, it is text.
func refers(field, value string) (r referred, ok bool) {
	switch field {
	case "user_id", "sender_id", "invited_by", "bot_owner_id":
		r.people = numbersIn(value)
	case "inside", "groups":
		r.groups = numbersIn(value)
	case "channel_id", "channels":
		r.channels = numbersIn(value)
	default:
		// A setting that says who may do something. Other texts can be anything.
		if !strings.HasPrefix(field, "can_") && !strings.HasPrefix(field, "direct_message_") && field != "create_multiuse_invite_group" {
			return r, false
		}
		if found := oneGroup.FindStringSubmatch(value); found != nil {
			r.groups = numbersIn(found[1])
		} else if found := several.FindStringSubmatch(value); found != nil {
			r.people, r.groups = numbersIn(found[1]), numbersIn(found[2])
		} else {
			return r, false
		}
	}
	return r, true
}

// history is the log of what administrators changed, from the newest on.
func (s *Service) history(w http.ResponseWriter, r *http.Request, u auth.User) error {
	if !u.Administrator() {
		return httpapi.Fail(http.StatusForbidden, "Only administrators can do this.")
	}
	q := r.URL.Query()
	tables, known := historyKinds[q.Get("kind")]
	if !known && q.Get("kind") != "" {
		return httpapi.Fail(http.StatusBadRequest, "There is no such kind.")
	}
	var before, person *int64
	for name, value := range map[string]**int64{"before": &before, "person": &person} {
		if text := q.Get(name); text != "" {
			n, err := strconv.ParseInt(text, 10, 64)
			if err != nil || n < 1 {
				return httpapi.Fail(http.StatusBadRequest, name+" has to be a number above 0.")
			}
			*value = &n
		}
	}
	const most = 50
	ctx, out := r.Context(), api.HistoryPage{Entries: []api.HistoryEntry{}}
	return pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, created, actor, actor_name, object_type, action, object_id, object_name, changes FROM audit_entries
			WHERE ($1::bigint IS NULL OR id < $1) AND ($2::text[] IS NULL OR object_type = ANY ($2) AND action <> $6 OR action = $6 AND 'sign_in_settings' = ANY ($2)) AND ($3::bigint IS NULL OR actor = $3::text)
				AND EXISTS (SELECT FROM users WHERE user_id = $4 AND administrator AND active)
			ORDER BY id DESC LIMIT $5`, before, tables, person, u.ID, most+1, limited)
		if err != nil {
			return err
		}
		type found struct {
			id                                     int64
			created                                time.Time
			actor, name, table, action, about, was string
			changes                                []change
		}
		all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (f found, err error) {
			err = row.Scan(&f.id, &f.created, &f.actor, &f.name, &f.table, &f.action, &f.about, &f.was, &f.changes)
			return f, err
		})
		if err != nil {
			return err
		}
		if out.More = len(all) > most; out.More {
			all = all[:most]
		}
		var ids referred
		for i, one := range all {
			if one.table == "user_settings" { // the log has only the number
				ids.people = append(ids.people, numbersIn(one.about)...)
			}
			if one.table == "invitations" && one.was == "" {
				all[i].was = "#" + one.about
			}
			for _, c := range one.changes {
				for _, value := range []*string{c.From, c.To} {
					if value != nil {
						in, _ := refers(c.Field, *value)
						ids.people, ids.groups, ids.channels = append(ids.people, in.people...), append(ids.groups, in.groups...), append(ids.channels, in.channels...)
					}
				}
			}
		}
		names := [3]map[int64]string{}
		for i, question := range []struct {
			sql string
			ids []int64
		}{
			{"SELECT user_id, audit_label(display_name) FROM users WHERE user_id = ANY ($1)", ids.people},
			{"SELECT group_id, audit_label(name) FROM groups WHERE name IS NOT NULL AND group_id = ANY ($1)", ids.groups},
			{"SELECT channel_id, audit_label(name) FROM channels WHERE channel_id = ANY ($1)", ids.channels},
		} {
			names[i] = map[int64]string{}
			rows, err := tx.Query(ctx, question.sql, question.ids)
			if err != nil {
				return err
			}
			var id int64
			var name string
			if _, err := pgx.ForEachRow(rows, []any{&id, &name}, func() error { names[i][id] = name; return nil }); err != nil {
				return err
			}
		}
		named := func(kind int, ids []int64) *[]string {
			if ids == nil {
				return nil
			}
			list := []string{}
			for _, id := range ids {
				// What is gone has only its number, as has a name with an address in it.
				name := names[kind][id]
				if name == "" {
					name = strconv.FormatInt(id, 10)
				}
				list = append(list, name)
			}
			return &list
		}
		value := func(field string, text *string) *api.HistoryValue {
			// The log has nothing for a value that is empty or must not be kept.
			if text == nil || *text == "" {
				return nil
			}
			if in, ok := refers(field, *text); ok {
				return &api.HistoryValue{People: named(0, in.people), Groups: named(1, in.groups), Channels: named(2, in.channels)}
			}
			return &api.HistoryValue{Text: text}
		}
		for _, one := range all {
			if one.table == "user_settings" {
				if person := named(0, numbersIn(one.about)); person != nil {
					one.was = (*person)[0]
				}
			}
			entry := api.HistoryEntry{Id: one.id, Created: one.created, ActorName: one.name, Kind: api.HistoryEntryKind(historyKind(one.table, one.action)), Type: one.table,
				Action: one.action, ObjectId: one.about, ObjectName: one.was, Changes: []api.HistoryChange{}}
			if id, err := strconv.ParseInt(one.actor, 10, 64); err == nil {
				entry.ActorId = &id
			}
			for _, c := range one.changes {
				if c.Field != "conversation_id" { // it says nothing to people
					entry.Changes = append(entry.Changes, api.HistoryChange{Field: c.Field, From: value(c.Field, c.From), To: value(c.Field, c.To)})
				}
			}
			out.Entries = append(out.Entries, entry)
		}
		httpapi.JSON(w, http.StatusOK, out)
		return nil
	})
}
