// Adapted from Zulip: zerver/views/users.py, zerver/lib/users.py and zerver/actions/users.py,
// commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. Bots can have a command. Token and secret are
// shown once, and the owner hears if someone else changes the address.

package bots

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/api"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/httpapi"
	"github.com/occupysaas/whisperwell/internal/messages"
	"github.com/occupysaas/whisperwell/internal/notices"
	"github.com/occupysaas/whisperwell/internal/webhooks"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

// taken by the app, by programs for Zulip, or by what Zulip had once.
var reserved = []string{"me", "poll", "todo", "ping", "dark", "night", "light", "day", "fluid-width", "fixed-width", "settings"}

// checkCommand reads a command, with or without its slash. An empty one is none.
func checkCommand(text string) (*string, error) {
	text = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(text), "/"))
	if text == "" {
		return nil, nil
	}
	if !messages.Command.MatchString(text) {
		return nil, zulipapi.Fail("A command can have 32 small letters, digits, hyphens and underscores.")
	}
	if slices.Contains(reserved, text) {
		return nil, errCommandTaken
	}
	return &text, nil
}

var errCommandTaken = zulipapi.Fail("This command is already in use.")

// wanted is what a request says about the server behind a bot.
type wanted struct {
	address, command *string
	format           int64
}

// check wants an address that the server may send messages to. name is the argument with it.
func (s *Service) check(w wanted, name string) error {
	if w.format != 1 && w.format != 2 {
		return zulipapi.Fail("Invalid interface type")
	}
	if w.address != nil {
		if u, err := url.Parse(*w.address); err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
			return zulipapi.Fail("Invalid " + name + ": Value error, Not a URL")
		}
		if _, ok := s.Sites.Post(*w.address); !ok {
			return zulipapi.Fail("The address has to begin with https:// and be on the internet, or belong to a site that whoever runs this server allows.")
		}
	}
	return nil
}

// free takes a command from a bot that is turned off. The caller holds the lock on the
// administration, so nobody else takes it meanwhile.
func free(ctx context.Context, tx pgx.Tx, bot int64, command *string) error {
	if command == nil {
		return nil
	}
	if _, err := tx.Exec(ctx, "UPDATE bot_services s SET command = NULL FROM users u WHERE u.user_id = s.user_id AND NOT u.active AND s.command = $1 AND s.user_id <> $2", command, bot); err != nil {
		return err
	}
	var used bool
	err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM bot_services WHERE command = $1 AND user_id <> $2)", command, bot).Scan(&used)
	if err == nil && used {
		err = errCommandTaken
	}
	return err
}

// serve saves the server behind a new bot, or behind one from Zulip that had none. It returns
// the new token and secret.
func (s *Service) serve(ctx context.Context, tx pgx.Tx, bot int64, w wanted) (token, secret string, err error) {
	if w.address == nil {
		return "", "", zulipapi.Fail("Missing 'payload_url' argument")
	}
	if err := s.check(w, "payload_url"); err != nil {
		return "", "", err
	}
	var command *string
	if w.command != nil {
		if command, err = checkCommand(*w.command); err != nil {
			return "", "", err
		}
	}
	if err := free(ctx, tx, bot, command); err != nil {
		return "", "", err
	}
	token, secret = webhooks.NewSecrets()
	_, err = tx.Exec(ctx, "INSERT INTO bot_services (user_id, address, format, command, token, secret) VALUES ($1, $2, $3, $4, $5, $6)", bot, w.address, w.format, command, token, secret)
	return token, secret, err
}

// move changes the server behind a bot.
func (s *Service) move(ctx context.Context, tx pgx.Tx, u, bot auth.User, w wanted) error {
	if w.address == nil && w.command == nil {
		return nil
	}
	if bot.BotType != auth.OutgoingBot {
		return zulipapi.Fail("Only bots for outgoing webhooks have an address and a command.")
	}
	var address string
	err := tx.QueryRow(ctx, "SELECT address FROM bot_services WHERE user_id = $1", bot.ID).Scan(&address)
	if errors.Is(err, pgx.ErrNoRows) {
		if _, _, err := s.serve(ctx, tx, bot.ID, w); err != nil { // a new key shows its token and secret
			return err
		}
		return s.moved(ctx, tx, u, bot, *w.address)
	}
	if err != nil {
		return err
	}
	if w.command != nil {
		command, err := checkCommand(*w.command)
		if err != nil {
			return err
		}
		if err := free(ctx, tx, bot.ID, command); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE bot_services SET command = $2 WHERE user_id = $1", bot.ID, command); err != nil {
			return err
		}
	}
	if w.address == nil {
		return nil
	}
	if err := s.check(w, "service_payload_url"); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE bot_services SET address = $2, format = $3 WHERE user_id = $1", bot.ID, w.address, w.format); err != nil {
		return err
	}
	if *w.address == address {
		return nil
	}
	return s.moved(ctx, tx, u, bot, *w.address)
}

// moved tells the owner of a bot that someone else decided where its messages go.
func (s *Service) moved(ctx context.Context, tx pgx.Tx, u, bot auth.User, address string) error {
	if u.ID == bot.BotOwner || bot.BotOwner == 0 {
		return nil
	}
	to, _ := s.Sites.Post(address)
	return notices.BotAddress(ctx, tx, bot.BotOwner, notices.Person{ID: u.ID, Name: u.DisplayName}, notices.Person{ID: bot.ID, Name: bot.DisplayName}, to.Scheme+"://"+to.Host)
}

// newSecrets ends the old token and secret of a bot, if it has any, and adds new ones to an
// answer.
func newSecrets(ctx context.Context, tx pgx.Tx, bot int64, answer map[string]any) error {
	token, secret := webhooks.NewSecrets()
	tag, err := tx.Exec(ctx, "UPDATE bot_services SET token = $2, secret = $3 WHERE user_id = $1", bot, token, secret)
	if err == nil && tag.RowsAffected() == 1 {
		answer["token"], answer["signing_secret"] = token, secret
	}
	return err
}

// services are those of a bot, in Zulip's format. The token isn't shown again.
func services(ctx context.Context, tx pgx.Tx, bots []int64) (map[int64][]any, error) {
	rows, err := tx.Query(ctx, "SELECT user_id, address, format FROM bot_services WHERE user_id = ANY($1)", bots)
	if err != nil {
		return nil, err
	}
	all := map[int64][]any{}
	var id int64
	var address string
	var format int
	_, err = pgx.ForEachRow(rows, []any{&id, &address, &format}, func() error {
		all[id] = []any{map[string]any{"base_url": address, "interface": format, "token": ""}}
		return nil
	})
	return all, err
}

// Routes adds what Zulip's API doesn't have: the commands, and the server behind a bot.
func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /whisperwell/1/commands", s.People.Auth.Require(s.commands))
	mux.HandleFunc("GET /whisperwell/1/bots/{botId}", s.People.Auth.Require(s.behind))
}

func (s *Service) commands(w http.ResponseWriter, r *http.Request, _ auth.User) error {
	rows, err := s.People.DB.Query(r.Context(), "SELECT user_id, command FROM bot_services JOIN users USING (user_id) WHERE active AND command IS NOT NULL ORDER BY command")
	if err != nil {
		return err
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[api.BotCommand])
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, api.BotCommands{Commands: all})
	return nil
}

func (s *Service) behind(w http.ResponseWriter, r *http.Request, u auth.User) error {
	id, _ := strconv.ParseInt(r.PathValue("botId"), 10, 64)
	var out api.BotServer
	err := s.People.DB.QueryRow(r.Context(), `SELECT address, format, command FROM bot_services JOIN users USING (user_id) WHERE user_id = $1 AND ($3 OR bot_owner_id = $2)`,
		id, u.ID, u.Administrator()).Scan(&out.Address, &out.Format, &out.Command)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpapi.Fail(http.StatusNotFound, "No such bot")
	}
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, out)
	return nil
}
