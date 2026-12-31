// Adapted from Zulip: zerver/views/presence.py and zerver/lib/presence.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: Go, with one visibility rule for reads and events.

package people

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/httpapi"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

const PresenceInterval = 60
const PresenceOffline = 200

type presence struct {
	id           int64
	email        string
	active, idle int64
}

func (p presence) modern() map[string]any {
	return map[string]any{"active_timestamp": p.active, "idle_timestamp": p.idle}
}

func (p presence) legacy(single bool) map[string]any {
	status, stamp := "idle", p.idle
	if p.active+PresenceInterval+10 >= p.idle { // a report may come a little late
		status, stamp = "active", p.active
	}
	website := map[string]any{"status": status, "timestamp": stamp}
	aggregate := map[string]any{"status": status, "timestamp": stamp}
	if single {
		if time.Now().Unix()-stamp > PresenceOffline {
			aggregate["status"] = "offline"
		}
	} else {
		website["client"], website["pushable"], aggregate["client"] = "website", false, "website"
	}
	return map[string]any{"website": website, "aggregated": aggregate}
}

const visiblePresence = "u.active AND " + knownTo

// knownTo says that $1 sees what u says about themselves. A guest does only if they share
// a channel or a conversation.
const knownTo = `EXISTS (
    SELECT FROM users v WHERE v.user_id = $1 AND v.active AND
        (v.role <> 600 OR v.user_id = u.user_id OR EXISTS (
            SELECT FROM subscriptions a JOIN subscriptions b USING(channel_id) JOIN channels c USING(channel_id)
            WHERE a.user_id = v.user_id AND b.user_id = u.user_id AND a.active AND b.active AND NOT c.archived)
        OR EXISTS (SELECT FROM conversation_people a JOIN conversation_people b USING(conversation_id)
            WHERE a.user_id = v.user_id AND b.user_id = u.user_id)))`

const presenceFields = `u.user_id, u.email, u.email_visibility=1, coalesce(p.last_active,u.created_at), p.connected`

func timestamp() float64 { return float64(time.Now().UnixMicro()) / 1e6 }

func presences(ctx context.Context, db querier, reader int64, domain string, slim bool, since, days *int64) (map[string]any, error) {
	last, history := int64(-1), int64(14)
	if since != nil {
		last = *since
		slim = true
	}
	if days != nil {
		history = min(max(*days, 0), 365000)
	}
	all := map[string]any{}
	result := map[string]any{"presences": all, "server_timestamp": timestamp()}
	// Read the cursor from the rows themselves, in the same snapshot.
	rows, err := db.Query(ctx, `SELECT `+presenceFields+`,p.update_id FROM presence p JOIN users u USING(user_id)
        WHERE p.update_id > $2 AND $3::int > 0 AND ($2 > 0 OR p.connected >= now() - $3::int * interval '1 day')
            AND u.bot_type IS NULL AND `+visiblePresence, reader, last, history)
	if err != nil {
		return nil, err
	}
	var p presence
	var public bool
	var active, idle time.Time
	var update int64
	_, err = pgx.ForEachRow(rows, []any{&p.id, &p.email, &public, &active, &idle, &update}, func() error {
		p.active, p.idle = active.Unix(), idle.Unix()
		if slim {
			all[strconv.FormatInt(p.id, 10)] = p.modern()
		} else {
			all[Address(domain, p.id, p.email, public)] = p.legacy(false)
		}
		last = max(last, update)
		return nil
	})
	result["presence_last_update_id"] = last
	return result, err
}

func (s *Service) realmPresence(c *zulipapi.Call) (any, error) {
	data, err := presences(c.Request.Context(), s.DB, c.User.ID, s.domain(c), false, nil, nil)
	delete(data, "presence_last_update_id")
	return data, err
}

func (s *Service) updatePresence(c *zulipapi.Call) (any, error) {
	if c.User.BotType != 0 {
		return nil, errNotAllowed
	}
	var in struct {
		Status string `json:"status"`
		Ping   bool   `json:"ping_only"`
		Slim   bool   `json:"slim_presence"`
		Since  *int64 `json:"last_update_id"`
		Days   *int64 `json:"history_limit_days"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	ctx := c.Request.Context()
	var event *bool
	if err := s.DB.QueryRow(ctx, "SELECT report_presence($1,$2)", c.User.ID, in.Status == "active").Scan(&event); err != nil {
		return nil, err
	}
	if event != nil && *event && s.Auth.Committed != nil {
		s.Auth.Committed()
	}
	if in.Ping {
		return nil, nil
	}
	if event == nil {
		return map[string]any{"presences": map[string]any{}, "server_timestamp": timestamp(), "presence_last_update_id": -1}, nil
	}
	return presences(ctx, s.DB, c.User.ID, s.domain(c), in.Slim, in.Since, in.Days)
}

// Only a public address or its substitute works, even for administrators.
func onePresence(ctx context.Context, db querier, reader int64, domain, key string) (presence, error) {
	id, err := strconv.ParseInt(key, 10, 64)
	email := ""
	if err != nil {
		email = strings.ToLower(savable(key))
		if m := placeholder.FindStringSubmatch(email); m != nil && m[2] == strings.ToLower(domain) {
			id, _ = strconv.ParseInt(m[1], 10, 64)
		}
	}
	rows, err := db.Query(ctx, `SELECT `+presenceFields+`, u.bot_type IS NOT NULL FROM users u LEFT JOIN presence p USING(user_id)
        WHERE (u.user_id = $2 OR (u.email_visibility = 1 AND email_matches(u.email, $3))) AND `+visiblePresence, reader, id, email)
	if err != nil {
		return presence{}, err
	}
	p, err := pgx.CollectExactlyOneRow(rows, func(row pgx.CollectableRow) (presence, error) {
		var p presence
		var public, bot bool
		var active time.Time
		var idle *time.Time
		if err := row.Scan(&p.id, &p.email, &public, &active, &idle, &bot); err != nil {
			return p, err
		}
		p.email = Address(domain, p.id, p.email, public)
		if email != "" && p.id != id && !strings.EqualFold(p.email, email) {
			return p, errNobody
		}
		if bot {
			return p, zulipapi.Fail("Presence is not supported for bot users.")
		}
		if idle == nil {
			return p, zulipapi.Fail("No presence data for " + key)
		}
		p.active, p.idle = active.Unix(), idle.Unix()
		return p, nil
	})
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, pgx.ErrTooManyRows) {
		return p, errNobody
	}
	return p, err
}

func (s *Service) userPresence(c *zulipapi.Call) (any, error) {
	p, err := onePresence(c.Request.Context(), s.DB, c.User.ID, s.domain(c), c.Path("user_id_or_email"))
	if err != nil {
		return nil, err
	}
	data := p.legacy(true)
	for k, v := range p.modern() {
		data[k] = v
	}
	return map[string]any{"presence": data, "server_timestamp": timestamp()}, nil
}

func (s *Service) presenceLive(live *events.Service) {
	live.State("presence", func(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, w events.Wishes, state map[string]any) error {
		data, err := presences(ctx, tx, c.User.ID, s.domain(c), w.SlimPresence, nil, w.PresenceDays)
		for k, v := range data {
			state[k] = v
		}
		return err
	})
	live.Kind("presence", func(ctx context.Context, tx pgx.Tx, to *events.Reader, c events.Change) ([]map[string]any, error) {
		key := strconv.FormatInt(c.Object, 10)
		p, err := onePresence(ctx, tx, to.ID, to.Domain, key)
		var hidden *zulipapi.Error
		if errors.As(err, &hidden) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if to.SimplePresence {
			return []map[string]any{{"presences": map[string]any{key: p.modern()}}}, nil
		}
		return []map[string]any{{"user_id": p.id, "email": p.email, "server_timestamp": timestamp(), "presence": map[string]any{"website": p.legacy(false)["website"]}}}, nil
	})
}

func (s *Service) changePresence(w http.ResponseWriter, r *http.Request, u auth.User) error {
	in, err := httpapi.Read[struct {
		Disabled *bool `json:"disabled"`
	}](w, r)
	if err != nil {
		return err
	}
	if in.Disabled == nil {
		return httpapi.Fail(http.StatusBadRequest, "Send whether presence is disabled.")
	}
	ctx := r.Context()
	err = s.Auth.Administer(ctx, u, func(tx pgx.Tx, _ auth.User) error {
		_, err := tx.Exec(ctx, "UPDATE presence_settings SET disabled=$1", *in.Disabled)
		return err
	})
	if err == nil {
		w.WriteHeader(http.StatusNoContent)
	}
	return err
}
