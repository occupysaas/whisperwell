// Adapted from Zulip: zerver/lib/webhooks/common.py and webhook_view in zerver/decorator.py,
// commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. The key in an address works only for webhook
// bots, and a form with the JSON in it works for every tool.

// Package webhooks turns what other tools report into messages.
package webhooks

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/httpapi"
	"github.com/occupysaas/whisperwell/internal/markup"
	"github.com/occupysaas/whisperwell/internal/messages"
	"github.com/occupysaas/whisperwell/internal/notices"
	"github.com/occupysaas/whisperwell/internal/people"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

// maxBody is the largest request. GitHub's pushes with many commits can have a few megabytes.
const maxBody = 5 << 20

// Service answers at /api/v1/external/{tool}.
type Service struct {
	People *people.Service
	Posts  *messages.Service
}

// Routes adds the addresses.
func (s *Service) Routes(mux *http.ServeMux) {
	for _, t := range tools {
		mux.HandleFunc("/api/v1/external/"+t.path, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				w.Header().Set("Allow", http.MethodPost)
				zulipapi.WriteError(w, r, &zulipapi.Error{Status: http.StatusMethodNotAllowed, Message: "Method Not Allowed", Data: map[string]any{"allowed_methods": []string{"POST"}}})
				return
			}
			bot, err := s.bot(w, r)
			if err != nil {
				zulipapi.WriteError(w, r, err)
				return
			}
			answer := map[string]any{"result": "success", "msg": ""}
			err = s.receive(w, r, t, bot)
			var unknown errUnknownEvent
			if errors.As(err, &unknown) {
				// Not a failure: tools can stop sending after a few of those.
				answer["code"], answer["webhook_name"], answer["event_type"] = "UNSUPPORTED_WEBHOOK_EVENT_TYPE", t.name, string(unknown)
				answer["msg"] = "The '" + string(unknown) + "' event isn't currently supported by the " + t.name + " webhook; ignoring"
			} else if err != nil {
				t.fail(w, r, err)
				return
			}
			maps.Copy(answer, t.answer)
			httpapi.JSON(w, http.StatusOK, answer)
		})
	}
}

// tool is one that can send what it has to say.
type tool struct {
	path, name string
	client     string // the name of the program in Zulip's API
	answer     map[string]any
	fail       func(http.ResponseWriter, *http.Request, error)
	read       func(s *Service, r *http.Request, query url.Values, p value) (report, error)
}

// report is what a tool has to say. Without a text there's nothing to send.
type report struct {
	event, topic, text string
	// record is what it's about, such as the key of an issue. All about it is in one topic.
	record string
	// delivery is the tool's number for what it sent. It's the same if it comes again.
	delivery string
	// quiet is one that an address has to ask for with only_events.
	quiet bool
}

var tools = []tool{
	{path: "slack_incoming", name: "Slack", client: "ZulipSlackIncomingWebhook", answer: map[string]any{"ok": true}, fail: slackError,
		read: func(_ *Service, _ *http.Request, _ url.Values, p value) (report, error) {
			topic, text, err := slack(p)
			return report{topic: topic, text: text}, err
		}},
	{path: "github", name: "GitHub", client: "ZulipGitHubWebhook", fail: zulipapi.WriteError, read: (*Service).gitHub},
	{path: "jira", name: "Jira", client: "ZulipJiraWebhook", fail: zulipapi.WriteError, read: (*Service).jira},
	{path: "gidora", name: "Gidora", client: "WhisperwellGidoraWebhook", fail: zulipapi.WriteError, read: (*Service).gidora},
}

// slackError is an error as programs for Slack expect it.
func slackError(w http.ResponseWriter, r *http.Request, err error) {
	var e *zulipapi.Error
	if !errors.As(err, &e) {
		known := httpapi.Known(r, err)
		e = &zulipapi.Error{Status: known.Status, Message: known.Message}
	}
	status := e.Status
	if status == 0 {
		status = http.StatusBadRequest
	}
	httpapi.JSON(w, status, map[string]any{"ok": false, "error": e.Message})
}

func (s *Service) bot(w http.ResponseWriter, r *http.Request) (auth.User, error) {
	key := r.URL.Query().Get("api_key")
	if key == "" {
		return auth.User{}, &zulipapi.Error{Code: "REQUEST_VARIABLE_MISSING", Message: "Missing 'api_key' argument", Data: map[string]any{"var_name": "api_key"}}
	}
	bot, ok, err := s.People.Auth.AddressUser(w, r, key)
	if err == nil && !ok {
		err = &zulipapi.Error{Status: http.StatusUnauthorized, Code: "INVALID_API_KEY", Message: "Invalid API key"}
	}
	return bot, err
}

func (s *Service) receive(w http.ResponseWriter, r *http.Request, t tool, bot auth.User) error {
	query := r.URL.Query()
	for _, values := range query {
		if !utf8.ValidString(values[len(values)-1]) {
			return zulipapi.Fail("Malformed payload")
		}
	}
	data, err := payload(w, r)
	if err != nil {
		return err
	}
	p, err := parse(data)
	if err != nil {
		s.warn(r.Context(), bot, unread(t, bot))
		return zulipapi.Fail("Malformed JSON")
	}
	said, err := t.read(s, r, query, p)
	var header errNoHeader
	switch {
	case errors.As(err, &header):
		s.warn(r.Context(), bot, unread(t, bot))
		return &zulipapi.Error{Code: "MISSING_HTTP_EVENT_HEADER", Message: "Missing the HTTP event header '" + string(header) + "'", Data: map[string]any{"header": string(header)}}
	case errors.Is(err, errShape):
		s.warn(r.Context(), bot, unread(t, bot))
		return &zulipapi.Error{Code: "ANOMALOUS_WEBHOOK_PAYLOAD", Message: "Unable to parse request: Did " + t.name + " generate this event?", Data: map[string]any{"webhook_name": t.name}}
	case err != nil:
		return err
	}
	if said.text == "" || said.quiet && !query.Has("only_events") {
		return nil
	}
	if wanted, err := wants(query, said.event); err != nil || !wanted {
		return err
	}
	topic := strings.Map(func(r rune) rune {
		if people.InvalidCharacter(string(r)) > 0 {
			return -1 // a strange title mustn't keep the message from arriving
		}
		return r
	}, said.topic)
	if query.Has("topic") {
		topic = query.Get("topic")
	}
	channel := query.Get("stream")
	err = s.Posts.Report(r, bot, messages.Report{Client: t.client, Channel: channel, Topic: topic, Text: said.text, Record: said.record, Fixed: query.Has("topic"), Delivery: said.delivery})
	var refused *zulipapi.Error
	if channel != "" && errors.As(err, &refused) {
		s.warn(r.Context(), bot, func(ctx context.Context, tx pgx.Tx) error {
			return notices.BotRefused(ctx, tx, bot.BotOwner, notices.Person{ID: bot.ID, Name: bot.DisplayName}, markup.Cut(channel, 100, "…"))
		})
		if refused.Code == "STREAM_DOES_NOT_EXIST" {
			return nil // as in Zulip: the owner knows, and the tool can't do anything about it
		}
	}
	return err
}

// payload is the JSON of a request: its body, or payload in a form.
func payload(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return nil, &zulipapi.Error{Status: http.StatusRequestEntityTooLarge, Code: "BAD_REQUEST", Message: "The request is too large."}
	}
	if err != nil {
		return nil, zulipapi.Fail("Malformed payload")
	}
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	// curl says that it's a form also when it's the JSON alone.
	if text := strings.TrimSpace(string(data)); kind != "application/x-www-form-urlencoded" || strings.HasPrefix(text, "{") {
		return data, nil
	}
	form, err := url.ParseQuery(strings.ReplaceAll(string(data), ";", "%3B"))
	if err != nil {
		return nil, zulipapi.Fail("Malformed payload")
	}
	if !form.Has("payload") {
		return nil, &zulipapi.Error{Code: "REQUEST_VARIABLE_MISSING", Message: "Missing 'payload' argument", Data: map[string]any{"var_name": "payload"}}
	}
	return []byte(form.Get("payload")), nil
}

// wants says whether the address asks for this event. Its two lists can have patterns such
// as pull_request*.
func wants(query url.Values, event string) (bool, error) {
	for _, name := range []string{"only_events", "exclude_events"} {
		if !query.Has(name) {
			continue
		}
		var patterns []string
		if err := json.Unmarshal([]byte(query.Get(name)), &patterns); err != nil || patterns == nil {
			return false, zulipapi.Fail(name + " is not a list of texts")
		}
		if event == "" {
			continue // this tool has no names for events
		}
		fits := slices.ContainsFunc(patterns, func(pattern string) bool {
			ok, err := path.Match(strings.ReplaceAll(pattern, "[!", "[^"), event)
			return ok && err == nil
		})
		if fits != (name == "only_events") {
			return false, nil
		}
	}
	return true, nil
}

type notice func(ctx context.Context, tx pgx.Tx) error

func unread(t tool, bot auth.User) notice {
	return func(ctx context.Context, tx pgx.Tx) error {
		return notices.BotUnread(ctx, tx, bot.BotOwner, notices.Person{ID: bot.ID, Name: bot.DisplayName}, t.name)
	}
}

// warn tells the owner of a bot that something is wrong, at most once an hour. Without
// that message the tool still gets its answer.
func (s *Service) warn(ctx context.Context, bot auth.User, text notice) {
	err := s.People.Auth.Begin(ctx, func(tx pgx.Tx) error {
		if err := auth.LockAdministration(ctx, tx); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO bot_warnings AS w (user_id, warned_at) SELECT user_id, clock_timestamp() FROM users WHERE user_id = $1 AND active AND bot_owner_id = $2
			ON CONFLICT (user_id) DO UPDATE SET warned_at = clock_timestamp() WHERE w.warned_at <= clock_timestamp() - interval '1 hour'`, bot.ID, bot.BotOwner)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		return text(ctx, tx)
	})
	if err != nil {
		slog.Error("the owner of a bot wasn't told about a problem", "error", err)
	}
}

// errNoHeader is a request without the header that says what it's about.
type errNoHeader string

func (e errNoHeader) Error() string { return "webhooks: no header " + string(e) }

func (s *Service) gitHub(r *http.Request, query url.Values, p value) (report, error) {
	kind := r.Header.Get("X-GitHub-Event")
	if kind == "" {
		return report{}, errNoHeader("X-GitHub-Event")
	}
	options := gitHubOptions{emoji: true, titles: query.Has("topic")}
	if query.Has("branches") {
		branches := query.Get("branches")
		options.branches = &branches
	}
	for name, into := range map[string]*bool{"ignore_private_repositories": &options.skipPrivate, "include_repository_name": &options.repository, "include_emoji_indicators": &options.emoji} {
		if query.Has(name) {
			if text := []byte(query.Get(name)); !json.Valid(text) {
				return report{}, zulipapi.Fail(name + " is not valid JSON")
			} else if json.Unmarshal(text, into) != nil {
				return report{}, zulipapi.Fail(name + " is not a boolean")
			}
		}
	}
	event, topic, text, err := gitHub(kind, p, options, func(login string) (string, error) { return s.named(r.Context(), "github", login) })
	return report{event: event, topic: topic, text: text}, err
}

// named is a mention of the only person whose profile has this name on another site, such as
// github. It doesn't notify them.
func (s *Service) named(ctx context.Context, site, login string) (string, error) {
	rows, err := s.People.DB.Query(ctx, `SELECT u.user_id, u.display_name FROM profile_values v JOIN profile_fields f ON f.id = v.field_id JOIN users u USING (user_id)
		WHERE f.kind = 7 AND f.data::jsonb->>'subtype' = $2 AND lower(v.value) = lower($1) AND u.active LIMIT 2`, login, site)
	if err != nil {
		return "", err
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[notices.Person])
	if err != nil || len(found) != 1 {
		return "", err
	}
	return markup.Person(found[0].ID, found[0].Name), nil
}
