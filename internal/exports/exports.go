// Package exports writes an organization to one file, in the format of Zulip 13's exports,
// which package imports reads.
//
// The meaning of the tables and flags, and what is left out for people who didn't agree, is
// adapted from Zulip: zerver/lib/export.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: Go, our tables, one snapshot of the database, and less about
// people who didn't agree: private channels nobody who agreed is in, and older versions of
// messages that the organization hides, are left out.
package exports

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/whisperwell/internal/files"
	"github.com/occupysaas/whisperwell/internal/people"
)

// Kind is whose data an export has.
type Kind string

const (
	Public  Kind = "public"               // no private data
	Consent Kind = "full_with_consent"    // also what people can read who agreed
	Full    Kind = "full_without_consent" // everything, only for who runs the server
)

const (
	folder    = "whisperwell-export/"
	batch     = 1000 // messages in one file, as in Zulip
	version   = "13.5"
	realm     = 1 // Zulip's number of the organization. We have only one
	noticesID = "notification-bot@zulip.com"
)

// Export is one that is being written.
type Export struct {
	DB    *pgxpool.Pool
	Files *files.Service
	Kind  Kind

	tx     pgx.Tx
	out    *tar.Writer
	stats  map[string]any
	now    time.Time
	hidden map[int64]string    // made-up addresses
	edited map[string][]string // the settings that people chose, by their ID
}

// Write writes the .tar.gz file. All of it is from the same moment.
func (e *Export) Write(ctx context.Context, to io.Writer) error {
	if e.Kind != Public && e.Kind != Consent && e.Kind != Full {
		return fmt.Errorf("there is no export of the kind %q", e.Kind)
	}
	e.stats, e.now, e.hidden, e.edited = map[string]any{}, time.Now(), map[int64]string{}, map[string][]string{}
	zip := gzip.NewWriter(to)
	e.out = tar.NewWriter(zip)
	conn, end, err := own(ctx, e.DB)
	if err != nil {
		return err
	}
	defer end()
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return err
	}
	// It has only temporary tables to undo.
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	e.tx = tx
	for _, part := range []func(context.Context) error{e.choose, e.organization, e.messages, e.attachments, e.pictures, e.emoji} {
		if err := part(ctx); err != nil {
			return err
		}
	}
	if err := e.json("realm_icons/records.json", []any{}); err != nil {
		return err
	}
	// What Zulip's format has no place for: which settings people chose themselves.
	if err := e.json("whisperwell.json", map[string]any{"edited_settings": e.edited}); err != nil {
		return err
	}
	if err := e.json("stats.json", e.stats); err != nil {
		return err
	}
	if err := e.json("migration_status.json", map[string]any{"zulip_version": version, "migrations_by_app": map[string]any{}}); err != nil {
		return err
	}
	return errors.Join(e.out.Close(), zip.Close())
}

// own takes a connection out of the pool. An export can take long, and the pool of a small
// server has only four, which others wait for.
func own(ctx context.Context, db *pgxpool.Pool) (*pgx.Conn, func(), error) {
	pooled, err := db.Acquire(ctx)
	if err != nil {
		return nil, nil, err
	}
	conn := pooled.Hijack()
	return conn, func() { _ = conn.Close(context.WithoutCancel(ctx)) }, nil
}

// choose makes tables of what belongs to the export. Everything else asks only them.
func (e *Export) choose(ctx context.Context) error {
	agreed := "SELECT user_id FROM users WHERE server_bot IS NULL"
	switch e.Kind {
	case Public:
		agreed += " AND false"
	case Consent:
		// Only their own choice counts, not what administrators set for new people. Their bots
		// stay on, but don't count as readers: nobody agreed to what is written to a bot. Whoever is
		// gone reads nothing.
		agreed = `WITH yes AS (SELECT user_id FROM users WHERE active AND bot_type IS NULL AND server_bot IS NULL AND ` + Agreed + `)
			SELECT user_id FROM yes UNION SELECT user_id FROM users WHERE active AND bot_owner_id IN (SELECT user_id FROM yes)`
	}
	for _, sql := range []string{
		"CREATE TEMPORARY TABLE x_agreed ON COMMIT DROP AS " + agreed,
		// What those who agreed read in private channels that they are in.
		`CREATE TEMPORARY TABLE x_reads ON COMMIT DROP AS SELECT DISTINCT r.channel_id, r.after, r.until
			FROM x_agreed a CROSS JOIN LATERAL readable(a.user_id) r
			JOIN users u ON u.user_id = a.user_id AND u.bot_type IS NULL
			JOIN subscriptions s ON s.user_id = a.user_id AND s.channel_id = r.channel_id AND s.active
			JOIN channels c ON c.channel_id = r.channel_id AND c.private WHERE $1::text = 'full_with_consent'`,
		`CREATE TEMPORARY TABLE x_channels ON COMMIT DROP AS SELECT channel_id FROM channels
			WHERE $1::text = 'full_without_consent' OR NOT private OR channel_id IN (SELECT channel_id FROM x_reads)`,
		`CREATE TEMPORARY TABLE x_conversations ON COMMIT DROP AS SELECT conversation_id FROM conversations
			WHERE $1::text = 'full_without_consent' OR conversation_id IN (SELECT conversation_id FROM conversation_people JOIN x_agreed USING (user_id) JOIN users USING (user_id) WHERE bot_type IS NULL)`,
		`CREATE TEMPORARY TABLE x_messages ON COMMIT DROP AS
			SELECT message_id FROM messages JOIN x_conversations USING (conversation_id)
			UNION SELECT message_id FROM messages JOIN channels USING (channel_id) WHERE $1::text = 'full_without_consent' OR NOT private
			UNION SELECT message_id FROM messages m JOIN x_reads r ON r.channel_id = m.channel_id AND m.arrival > r.after AND m.arrival <= coalesce(r.until, m.arrival)`,
		"CREATE UNIQUE INDEX ON x_messages (message_id)",
		"CREATE UNIQUE INDEX ON x_agreed (user_id)",
		`CREATE TEMPORARY TABLE x_programs ON COMMIT DROP AS SELECT client, row_number() OVER (ORDER BY client) AS id
			FROM (SELECT DISTINCT client FROM messages JOIN x_messages USING (message_id)) c`,
		// Groups without a name are only the values of settings. Those of other channels stay here.
		`CREATE TEMPORARY TABLE x_groups ON COMMIT DROP AS SELECT group_id FROM groups WHERE name IS NOT NULL
			UNION SELECT v.value::text::bigint FROM permissions p, jsonb_each(to_jsonb(p)) v WHERE v.key LIKE 'can\_%' OR v.key LIKE '%\_group'
			UNION SELECT v.value::text::bigint FROM groups g, jsonb_each(to_jsonb(g)) v WHERE g.name IS NOT NULL AND v.key LIKE '%\_group' AND v.value <> 'null'
			UNION SELECT v.value::text::bigint FROM channels c JOIN x_channels USING (channel_id), jsonb_each(to_jsonb(c)) v WHERE v.key LIKE '%\_group'`,
		"ANALYZE x_messages", "ANALYZE x_agreed", "ANALYZE x_channels", "ANALYZE x_conversations",
	} {
		// Making a table can't have parameters. The kind is one of three constants.
		if _, err := e.tx.Exec(ctx, strings.ReplaceAll(sql, "$1::text", "'"+string(e.Kind)+"'")); err != nil {
			return fmt.Errorf("choose what to export: %w", err)
		}
	}
	return nil
}

// Agreed is a condition for a row of users: they let administrators export what they can read.
const Agreed = "agreed_to_export(settings, edited_settings)"

// file adds one of a known size.
func (e *Export) file(name string, size int64) error {
	if !filepath.IsLocal(name) {
		return fmt.Errorf("%q can't be a file in an export", name)
	}
	return e.out.WriteHeader(&tar.Header{Name: folder + name, Mode: 0o600, Size: size, ModTime: e.now.Truncate(time.Second)})
}

func (e *Export) bytes(name string, data []byte) error {
	if err := e.file(name, int64(len(data))); err != nil {
		return err
	}
	_, err := e.out.Write(data)
	return err
}

func (e *Export) json(name string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return e.bytes(name, data)
}

type counter struct{ n int64 }

func (c *counter) Write(p []byte) (int, error) { c.n += int64(len(p)); return len(p), nil }

// tables is a JSON file with several tables.
type tables struct {
	ctx    context.Context
	tx     pgx.Tx
	to     *bufio.Writer
	counts map[string]int64
	err    error
}

// large writes a file of tables that may not fit into memory. An archive needs the size of
// a file before the file, so the tables are read twice. The snapshot makes both the same.
func (e *Export) large(ctx context.Context, name string, fill func(*tables)) error {
	size := &counter{}
	for _, to := range []io.Writer{size, e.out} {
		if to != io.Writer(size) {
			if err := e.file(name+".json", size.n); err != nil {
				return err
			}
		}
		if err := e.fill(ctx, name, to, fill); err != nil {
			return err
		}
	}
	return nil
}

// small writes one that does.
func (e *Export) small(ctx context.Context, name string, fill func(*tables)) error {
	var b bytes.Buffer
	if err := e.fill(ctx, name, &b, fill); err != nil {
		return err
	}
	return e.bytes(name+".json", b.Bytes())
}

func (e *Export) fill(ctx context.Context, name string, to io.Writer, fill func(*tables)) error {
	t := &tables{ctx: ctx, tx: e.tx, to: bufio.NewWriterSize(to, 1<<16), counts: map[string]int64{}}
	fill(t)
	if t.err != nil {
		return fmt.Errorf("export %s: %w", name, t.err)
	}
	if _, err := t.to.WriteString("}\n"); err != nil {
		return err
	}
	e.stats[name] = t.counts
	return t.to.Flush()
}

func (t *tables) write(text string) {
	if t.err == nil {
		_, t.err = t.to.WriteString(text)
	}
}

func (t *tables) begin(name string) {
	if len(t.counts) == 0 {
		t.write("{")
	} else {
		t.write(",\n")
	}
	t.write(`"` + name + `":[`)
	t.counts[name] = 0
}

func (t *tables) row(name, data string) {
	if t.counts[name] > 0 {
		t.write(",\n")
	}
	t.counts[name]++
	t.write(data)
}

// add writes a table from a query for one JSON value in each row.
func (t *tables) add(name, sql string, args ...any) {
	t.begin(name)
	if t.err != nil {
		return
	}
	rows, err := t.tx.Query(t.ctx, sql, args...)
	if err != nil {
		t.err = err
		return
	}
	var data string
	_, err = pgx.ForEachRow(rows, []any{&data}, func() error { t.row(name, data); return t.err })
	t.err = errors.Join(t.err, err)
	t.write("]")
}

// each writes a table from values that are made here.
func each[T any](t *tables, name string, values []T) {
	t.begin(name)
	for _, v := range values {
		data, err := json.Marshal(v)
		if err != nil && t.err == nil {
			t.err = err
		}
		t.row(name, string(data))
	}
	t.write("]")
}

// madeUp is the address of someone who hides theirs from administrators too.
func (e *Export) madeUp(id int64) string {
	if e.hidden[id] == "" {
		random := make([]byte, 16)
		_, _ = rand.Read(random) // it never fails
		e.hidden[id] = "exported-user-" + hex.EncodeToString(random) + "@whisperwell.invalid"
	}
	return e.hidden[id]
}

// a stand-in for a bot that Zulip had, from an import.
const standIn = `(server_bot IS NULL AND NOT active AND email ~ '^bot-[0-9]+@whisperwell[.]invalid$')`

func (e *Export) users(ctx context.Context) (list []map[string]any, defaults map[string]any, err error) {
	var values map[string]any
	var visibility int
	if err := e.tx.QueryRow(ctx, "SELECT settings, email_visibility FROM user_defaults").Scan(&values, &visibility); err != nil {
		return nil, nil, err
	}
	values["email_address_visibility"] = visibility
	defaults = people.ExportedSettings(values)
	defaults["id"], defaults["realm"] = 1, realm
	delete(defaults, "timezone") // Zulip has none for new people
	rows, err := e.tx.Query(ctx, `SELECT user_id, email, display_name, active, extract(epoch FROM created_at)::float8, role, email_visibility, coalesce(language, 'en'), time_zone,
			settings, bot_type, bot_owner_id, (SELECT channel_id FROM x_channels WHERE channel_id = sends_to), (SELECT channel_id FROM x_channels WHERE channel_id = listens_to), listens_to_all,
			picture_version, EXISTS (SELECT FROM user_pictures p WHERE p.user_id = u.user_id), EXISTS (SELECT FROM x_agreed a WHERE a.user_id = u.user_id), NOT sees_address(200, email_visibility), `+Agreed+`, edited_settings
		FROM users u WHERE server_bot IS NULL AND NOT `+standIn+` ORDER BY user_id`)
	if err != nil {
		return nil, nil, err
	}
	list, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (map[string]any, error) {
		var id, picture int64
		var email, name, language, zone string
		var active, all, uploaded, agreed, hidden, own bool
		var created float64
		var role, visibility int
		var saved map[string]any
		var edited []string
		var kind *int
		var owner, sends, listens *int64
		err := row.Scan(&id, &email, &name, &active, &created, &role, &visibility, &language, &zone, &saved, &kind, &owner, &sends, &listens, &all, &picture, &uploaded, &agreed, &hidden, &own, &edited)
		if err != nil {
			return nil, err
		}
		if !agreed {
			saved = map[string]any{}
			for k, v := range values {
				saved[k] = v
			}
			language = "en"
			if l, ok := values["default_language"].(string); ok {
				language = l
			}
		}
		if hidden && e.Kind != Full { // from administrators too
			// Nobody could reach them there, so the account is off until someone gives it an address.
			email, active = e.madeUp(id), false
		}
		if agreed {
			e.edited[strconv.FormatInt(id, 10)] = edited
		}
		saved["email_address_visibility"], saved["default_language"], saved["timezone"] = visibility, language, zone
		if zone == "" {
			delete(saved, "timezone")
		}
		// The import takes this for their own choice, so it may not come from administrators.
		saved["allow_private_data_export"] = own
		one := people.ExportedSettings(saved)
		source := "G"
		if uploaded {
			source = "U"
		}
		for k, v := range map[string]any{
			"id": id, "realm": realm, "email": email, "delivery_email": email, "full_name": name, "is_active": active, "date_joined": created, "role": role,
			"is_bot": kind != nil, "bot_type": kind, "bot_owner": owner, "default_sending_stream": sends, "default_events_register_stream": listens,
			"default_all_public_streams": all, "avatar_source": source, "avatar_version": picture, "long_term_idle": false, "last_active_message_id": nil,
			"is_mirror_dummy": false, "is_deleted": false,
		} {
			one[k] = v
		}
		return one, nil
	})
	return list, defaults, err
}

func (e *Export) organization(ctx context.Context) error {
	users, defaults, err := e.users(ctx)
	if err != nil {
		return err
	}
	agreed := " JOIN x_agreed a ON a.user_id = "
	return e.large(ctx, "realm", func(t *tables) {
		t.add("zerver_realm", `SELECT (to_jsonb(p) - 'id' || (to_jsonb(m) - 'singleton') || jsonb_build_object('id', 1, 'waiting_period_threshold', 0, 'emails_restricted_to_domains', false,
			'message_edit_history_visibility_policy', array_position(ARRAY['all', 'moves', 'none'], m.message_edit_history_visibility_policy)))::text FROM permissions p, message_settings m`)
		each(t, "zerver_realmuserdefault", []map[string]any{defaults})
		each(t, "zerver_userprofile", users)
		each(t, "zerver_userprofile_mirrordummy", []any{})
		t.add("zerver_userprofile_crossrealm", `SELECT jsonb_build_object('id', user_id, 'recipient_id', NULL, 'email', CASE WHEN server_bot IS NOT NULL THEN '`+noticesID+`'
			WHEN display_name = 'Welcome Bot' THEN 'welcome-bot@zulip.com' WHEN display_name = 'Email Gateway' THEN 'emailgateway@zulip.com' ELSE email END)::text
			FROM users WHERE server_bot IS NOT NULL OR `+standIn+` ORDER BY user_id`)
		// A token is a secret, and an import makes a new one.
		t.add("zerver_service", `SELECT jsonb_build_object('id', user_id, 'user_profile', user_id, 'name', split_part(email, '@', 1), 'base_url', address, 'interface', format, 'token', '')::text
			FROM bot_services JOIN users USING (user_id) ORDER BY user_id`)
		t.add("zerver_client", "SELECT jsonb_build_object('id', id, 'name', client)::text FROM x_programs ORDER BY id")
		t.add("zerver_usergroup", "SELECT jsonb_build_object('id', group_id, 'realm', 1)::text FROM x_groups ORDER BY group_id")
		t.add("zerver_namedusergroup", `SELECT (jsonb_build_object('id', group_id, 'usergroup_ptr', group_id, 'name', name, 'description', description, 'is_system_group', system,
			'date_created', extract(epoch FROM created_at), 'creator', creator_id, 'deactivated', deactivated, 'realm_for_sharding', 1) ||
			(SELECT jsonb_object_agg(key, value) FROM jsonb_each(to_jsonb(g)) WHERE key LIKE '%\_group'))::text FROM groups g WHERE name IS NOT NULL ORDER BY group_id`)
		t.add("zerver_usergroupmembership", `SELECT jsonb_build_object('id', row_number() OVER (), 'user_group', group_id, 'user_profile', user_id)::text
			FROM (SELECT group_id, user_id FROM group_members JOIN x_groups USING (group_id) ORDER BY 1, 2) x`)
		t.add("zerver_groupgroupmembership", `SELECT jsonb_build_object('id', row_number() OVER (), 'supergroup', group_id, 'subgroup', inside)::text
			FROM (SELECT group_id, inside FROM group_groups JOIN x_groups USING (group_id) ORDER BY 1, 2) x`)
		t.add("zerver_channelfolder", `SELECT jsonb_build_object('id', folder_id, 'realm', 1, 'name', name, 'description', description, 'order', place, 'creator', creator_id,
			'date_created', extract(epoch FROM created_at), 'is_archived', archived)::text FROM channel_folders ORDER BY folder_id`)
		t.add("zerver_stream", `SELECT (jsonb_build_object('id', channel_id, 'realm', 1, 'recipient', channel_id * 2, 'name', name, 'description', description, 'creator', creator_id,
			'date_created', extract(epoch FROM created_at), 'deactivated', archived, 'invite_only', private, 'is_web_public', false, 'history_public_to_subscribers', shared_history,
			'default_push_notifications', default_push, 'folder', folder_id, 'message_retention_days', message_retention_days,
			'topics_policy', array_position(ARRAY['inherit', 'allow_empty_topic', 'disable_empty_topic', 'empty_topic_only'], topics_policy)) ||
			(SELECT jsonb_object_agg(key, value) FROM jsonb_each(to_jsonb(c)) WHERE key LIKE '%\_group'))::text FROM channels c JOIN x_channels USING (channel_id) ORDER BY channel_id`)
		t.add("zerver_defaultstream", "SELECT jsonb_build_object('id', channel_id, 'realm', 1, 'stream', channel_id)::text FROM channels JOIN x_channels USING (channel_id) WHERE is_default ORDER BY channel_id")
		t.add("zerver_recipient", `SELECT jsonb_build_object('id', id, 'type', kind, 'type_id', of)::text FROM (SELECT channel_id * 2 AS id, 2 AS kind, channel_id AS of FROM x_channels
			UNION ALL SELECT conversation_id * 2 + 1, 3, conversation_id FROM x_conversations) x ORDER BY id`)
		t.add("zerver_huddle", `SELECT jsonb_build_object('id', conversation_id, 'recipient', conversation_id * 2 + 1, 'group_size', cardinality(people))::text
			FROM conversations JOIN x_conversations USING (conversation_id) ORDER BY conversation_id`)
		// That someone is in a channel is known to all in it. What they chose for it, and what they left, isn't.
		t.add("zerver_subscription", `SELECT jsonb_build_object('id', row_number() OVER (), 'user_profile', person, 'recipient', recipient, 'active', active, 'is_user_active', on_server, 'color', color, 'is_muted', muted,
			'pin_to_top', pinned, 'desktop_notifications', a1, 'audible_notifications', a2, 'push_notifications', a3, 'email_notifications', a4, 'wildcard_mentions_notify', a5)::text FROM (
			SELECT s.user_id AS person, s.channel_id * 2 AS recipient, s.active, u.active AS on_server, s.color, s.muted, s.pinned, s.desktop_notifications AS a1, s.audible_notifications AS a2,
				s.push_notifications AS a3, s.email_notifications AS a4, s.wildcard_mentions_notify AS a5 FROM subscriptions s JOIN x_channels USING (channel_id) JOIN x_agreed USING (user_id) JOIN users u USING (user_id)
			UNION ALL SELECT s.user_id, s.channel_id * 2, true, u.active, '#c2c2c2', false, false, NULL, NULL, NULL, NULL, NULL FROM subscriptions s JOIN x_channels USING (channel_id) JOIN users u USING (user_id)
				WHERE s.active AND NOT EXISTS (SELECT FROM x_agreed a WHERE a.user_id = s.user_id)
			UNION ALL SELECT p.user_id, p.conversation_id * 2 + 1, true, u.active, '#c2c2c2', false, false, NULL, NULL, NULL, NULL, NULL FROM conversation_people p JOIN x_conversations USING (conversation_id) JOIN users u USING (user_id)
			ORDER BY 2, 1) x`)
		t.add("zerver_realmfilter", `SELECT jsonb_build_object('id', id, 'realm', 1, 'pattern', pattern, 'url_template', url_template, 'example_input', example_input, 'reverse_template', reverse_template,
			'alternative_url_templates', alternative_url_templates, 'order', position)::text FROM linkifiers ORDER BY position, id`)
		t.add("zerver_customprofilefield", `SELECT jsonb_build_object('id', id, 'realm', 1, 'name', name, 'field_type', kind, 'hint', hint, 'field_data', data, 'order', position,
			'display_in_profile_summary', summary, 'required', required, 'editable_by_user', editable, 'use_for_user_matching', matching)::text FROM profile_fields ORDER BY id`)
		t.add("zerver_customprofilefieldvalue", `SELECT jsonb_build_object('id', row_number() OVER (), 'user_profile', user_id, 'field', field_id, 'value', value, 'rendered_value', rendered)::text
			FROM (SELECT * FROM profile_values ORDER BY user_id, field_id) x`)
		t.add("zerver_realmemoji", `SELECT jsonb_build_object('id', emoji_id, 'realm', 1, 'name', name, 'author', author_id, 'deactivated', deactivated, 'is_animated', still IS NOT NULL,
			'file_name', `+emojiFile+`)::text FROM realm_emoji ORDER BY emoji_id`)
		t.add("zerver_muteduser", `SELECT jsonb_build_object('id', row_number() OVER (), 'user_profile', user_id, 'muted_user', muted, 'date_muted', extract(epoch FROM since))::text
			FROM (SELECT x.* FROM user_mutes x`+agreed+`x.user_id ORDER BY x.user_id, muted) x`)
		t.add("zerver_alertword", "SELECT jsonb_build_object('id', added, 'realm', 1, 'user_profile', x.user_id, 'word', word)::text FROM alert_words x"+agreed+"x.user_id ORDER BY added")
		t.add("zerver_usertopic", `SELECT jsonb_build_object('id', row_number() OVER (), 'user_profile', user_id, 'stream', channel_id, 'recipient', channel_id * 2, 'topic_name', topic,
			'visibility_policy', policy, 'last_updated', extract(epoch FROM updated_at))::text FROM (SELECT x.* FROM user_topics x JOIN x_channels USING (channel_id)`+agreed+`x.user_id ORDER BY 1, 2, 3) x`)
		t.add("zerver_userstatus", `SELECT jsonb_build_object('id', x.user_id, 'user_profile', x.user_id, 'status_text', text, 'emoji_name', emoji_name, 'emoji_code', emoji_code, 'reaction_type', emoji_kind)::text
			FROM user_statuses x`+agreed+`x.user_id ORDER BY x.user_id`)
		each(t, "zerver_realmauditlog", []any{}) // the import needs it only for people who were away in Zulip
		t.add("zerver_reaction", `SELECT jsonb_build_object('id', reaction_id, 'message', message_id, 'user_profile', user_id, 'emoji_name', emoji_name, 'emoji_code', emoji_code, 'reaction_type', reaction_type)::text
			FROM reactions JOIN x_messages USING (message_id) ORDER BY reaction_id`)
		t.add("zerver_submessage", `SELECT jsonb_build_object('id', submessage_id, 'message', message_id, 'sender', sender_id, 'msg_type', 'widget', 'content', content)::text
			FROM submessages JOIN x_messages USING (message_id) ORDER BY message_id, kind <> 'poll', submessage_id`)
	})
}

// emojiFile is the name that the import gives the picture its own number in front of.
const emojiFile = "regexp_replace(path, '^' || emoji_id || '-', '')"
