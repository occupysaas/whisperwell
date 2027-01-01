// Adapted from Zulip: zerver/views/users.py, zerver/lib/users.py, zerver/actions/bots.py
// and zerver/actions/user_settings.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. The key of a bot is shown once, only its
// hash is saved, and its owner hears about each new one. Bots that run on the server can't
// be made.

// Package bots lets people make accounts for their programs, and change them.
package bots

import (
	"context"
	"errors"
	"fmt"
	netmail "net/mail"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/access"
	"github.com/occupysaas/whisperwell/internal/audit"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/files"
	"github.com/occupysaas/whisperwell/internal/notices"
	"github.com/occupysaas/whisperwell/internal/outbound"
	"github.com/occupysaas/whisperwell/internal/people"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

// Service has the operations for bots.
type Service struct {
	People *people.Service
	Files  *files.Service
	// Sites are those in a local network that bots can send messages to.
	Sites outbound.Sites
}

var (
	errGuest   = zulipapi.Fail("Not allowed for guest users")
	errBot     = zulipapi.Fail("This endpoint does not accept bot requests.")
	errMissing = zulipapi.Fail("No such bot")
	errDenied  = zulipapi.Fail("Insufficient permission")
	errBadName = zulipapi.Fail("Bad name or username")
	errOff     = zulipapi.Fail("The bot is turned off. Turn it on before you make a new key.")
	// The key can't be read, so a program that asks for it has to be told why.
	errKeyOnce = zulipapi.Fail("Whisperwell shows the key of a bot only once, when it's made. If you don't have it any more, make a new one.")
)

// Handlers adds the operations.
func (s *Service) Handlers(a *zulipapi.API) {
	a.BotKey = keyMade
	for id, h := range map[string]zulipapi.Handler{
		"get-bots": s.list, "create-bot": s.create, "update-bot": s.update, "deactivate-bot": s.deactivate,
		"get-bot-api-key": s.key, "regenerate-bot-api-key": s.newKey,
	} {
		a.Handle(id, func(c *zulipapi.Call) (any, error) {
			if err := mayManage(c.User, id == "get-bots" || id == "deactivate-bot"); err != nil {
				return nil, err
			}
			return h(c)
		})
	}
}

// mayManage says whether u is someone who can have bots at all. Guests can't, but may see
// and turn off those that they made before they became one.
func mayManage(u auth.User, ending bool) error {
	switch {
	case u.Role == auth.Guest && !ending:
		return errGuest
	case u.BotType != 0:
		return errBot
	}
	return nil
}

// change runs do as auth.Service.Change does, for people who may still have bots.
func (s *Service) change(c *zulipapi.Call, ending bool, do func(ctx context.Context, tx pgx.Tx, u auth.User) error) error {
	ctx := c.Request.Context()
	return s.People.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
		if err := mayManage(u, ending); err != nil {
			return err
		}
		return do(ctx, tx, u)
	})
}

// find locks the bot in the address, if u may change it.
func find(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, u auth.User) (auth.User, error) {
	bot, err := auth.FindUser(ctx, tx, c.ID("bot_id"))
	switch {
	case errors.Is(err, pgx.ErrNoRows) || err == nil && bot.BotType == 0:
		return bot, errMissing
	case err != nil:
		return bot, err
	case bot.BotOwner != u.ID && !u.Administrator():
		return bot, errDenied
	case !u.MayEnter(bot):
		// Whoever can make a new key can do what the bot can.
		return bot, people.ErrOwnerOnly
	}
	return bot, nil
}

func (s *Service) list(c *zulipapi.Call) (any, error) {
	if err := c.Read(&struct{}{}); err != nil {
		return nil, err
	}
	rows, err := s.People.DB.Query(c.Request.Context(), "SELECT u.user_id, u.email::text, u.display_name, "+people.PictureSQL+", "+defaultsSQL+
		" WHERE u.active AND u.bot_type IS NOT NULL AND u.bot_owner_id = $1 ORDER BY u.created_at, u.user_id", c.User.ID)
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (map[string]any, error) {
		var id int64
		var email, name string
		var picture *string
		var d defaults
		if err := row.Scan(append([]any{&id, &email, &name, &picture}, d.fields()...)...); err != nil {
			return nil, err
		}
		return d.in(map[string]any{"user_id": id, "username": email, "full_name": name, "avatar_url": people.Picture(id, picture, false)}), nil
	})
	return map[string]any{"bots": all}, err
}

// address makes the address of a bot from its short name. It gets no mail.
func (s *Service) address(c *zulipapi.Call, short string) (string, error) {
	short = strings.TrimSpace(short)
	email := short + "-bot@" + s.People.Domain(c)
	if a, err := netmail.ParseAddress(email); short == "" || err != nil || a.Address != email || len(email) > 254 {
		return "", errBadName
	}
	return email, nil
}

func taken(ctx context.Context, tx pgx.Tx, sql string, args ...any) (is bool, err error) {
	err = tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM users WHERE "+sql+")", args...).Scan(&is)
	return is, err
}

func checkName(raw string) (string, error) {
	name, problem := auth.CheckName(raw)
	if problem != "" {
		return "", zulipapi.Fail(problem)
	}
	return name, nil
}

func checkFree(ctx context.Context, tx pgx.Tx, name string) error {
	used, err := taken(ctx, tx, "active AND display_name = $1", name)
	if err == nil && used {
		err = zulipapi.Fail("Name is already in use.")
	}
	return err
}

func (s *Service) create(c *zulipapi.Call) (any, error) {
	picture, err := s.picture(c)
	if err != nil {
		return nil, err
	}
	in := struct {
		Type      int64   `json:"bot_type"`
		FullName  string  `json:"full_name"`
		ShortName string  `json:"short_name"`
		SendsTo   *string `json:"default_sending_stream"`
		ListensTo *string `json:"default_events_register_stream"`
		All       *bool   `json:"default_all_public_streams"`
		Address   *string `json:"payload_url"`
		Format    int64   `json:"interface_type"`
		Command   *string `json:"command"`
	}{Type: auth.GeneralBot, Format: 1}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	email, err := s.address(c, in.ShortName)
	if err != nil {
		return nil, err
	}
	var answer map[string]any
	err = s.change(c, false, func(ctx context.Context, tx pgx.Tx, u auth.User) error {
		name, err := checkName(in.FullName)
		if err != nil {
			return err
		}
		if used, err := taken(ctx, tx, "email_matches(email, $1)", email); err != nil {
			return err
		} else if used {
			return zulipapi.Fail("Email is already in use.")
		}
		if err := checkFree(ctx, tx, name); err != nil {
			return err
		}
		if err := people.MayHaveBot(ctx, tx, u.ID, in.Type); err != nil {
			return err
		}
		if in.Type != auth.GeneralBot && in.Type != auth.WebhookBot && in.Type != auth.OutgoingBot {
			return zulipapi.Fail("Invalid bot type")
		}
		if err := people.RoomForBot(ctx, tx, u.ID); err != nil {
			return err
		}
		sends, err := channel(ctx, tx, u, in.SendsTo)
		if err != nil {
			return err
		}
		listens, err := channel(ctx, tx, u, in.ListensTo)
		if err != nil {
			return err
		}
		// Its address is no secret, as it says nothing about anybody.
		var id int64
		err = tx.QueryRow(ctx, `INSERT INTO users (email, display_name, password_hash, role, bot_type, bot_owner_id, email_visibility, sends_to, listens_to, listens_to_all)
			VALUES ($1, $2, '', $3, $4, $5, 1, $6, $7, coalesce($8, false)) RETURNING user_id`,
			email, name, auth.Member, in.Type, u.ID, sends, listens, in.All).Scan(&id)
		if err = auth.EmailTaken(err); err == auth.ErrEmailTaken {
			return zulipapi.Fail("Email is already in use.")
		}
		if err != nil {
			return err
		}
		var file *string
		if picture != nil {
			if file, err = files.SavePicture(ctx, tx, id, picture, true); err != nil {
				return err
			}
		}
		key, err := auth.NewBotKey(ctx, tx, id)
		if err != nil {
			return err
		}
		d, err := defaultsOf(ctx, tx, u.ID, id)
		if err != nil {
			return err
		}
		answer = d.in(map[string]any{"user_id": id, "api_key": key, "avatar_url": people.Picture(id, file, false)})
		if in.Type == auth.OutgoingBot {
			if answer["token"], answer["signing_secret"], err = s.serve(ctx, tx, id, wanted{in.Address, in.Command, in.Format}); err != nil {
				return err
			}
		}
		return notices.BotMade(ctx, tx, u.ID, notices.Person{ID: id, Name: name})
	})
	return answer, err
}

func (s *Service) picture(c *zulipapi.Call) (*files.PersonPicture, error) {
	picture, err := s.Files.ReadPicture(c)
	if errors.Is(err, zulipapi.ErrNoFile) {
		return nil, nil
	}
	if errors.Is(err, zulipapi.ErrTwoFiles) {
		return nil, zulipapi.Fail("You may only upload one file at a time")
	}
	return picture, err
}

func (s *Service) update(c *zulipapi.Call) (any, error) {
	picture, err := s.picture(c)
	if err != nil {
		return nil, err
	}
	var in struct {
		FullName  *string    `json:"full_name"`
		ShortName *string    `json:"short_name"`
		Role      *auth.Role `json:"role"`
		Owner     *int64     `json:"bot_owner_id"`
		SendsTo   *string    `json:"default_sending_stream"`
		ListensTo *string    `json:"default_events_register_stream"`
		All       *bool      `json:"default_all_public_streams"`
		Address   *string    `json:"service_payload_url"`
		Format    int64      `json:"service_interface"`
		Command   *string    `json:"command"`
	}
	in.Format = 1
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	if in.Role != nil && !in.Role.Valid() {
		return nil, zulipapi.Fail("Invalid role: Value error, Not in the list of possible values")
	}
	answer := map[string]any{"service_interface": in.Format, "service_payload_url": in.Address, "config_data": nil}
	err = s.change(c, false, func(ctx context.Context, tx pgx.Tx, u auth.User) error {
		bot, err := find(ctx, tx, c, u)
		if err != nil {
			return err
		}
		if in.ShortName != nil {
			email, err := s.address(c, *in.ShortName)
			if err != nil {
				return err
			}
			if email != bot.Email {
				used, err := taken(ctx, tx, "email_matches(email, $1) AND user_id <> $2", email, bot.ID)
				if err != nil {
					return err
				}
				if used {
					return zulipapi.Fail("Email address already in use")
				}
				if err := auth.ChangeEmail(ctx, tx, bot.ID, email); err != nil {
					return err
				}
			}
		}
		if in.FullName != nil {
			name, err := checkName(*in.FullName)
			if err != nil {
				return err
			}
			if name != bot.DisplayName {
				if err := checkFree(ctx, tx, name); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, "UPDATE users SET display_name = $2 WHERE user_id = $1", bot.ID, name); err != nil {
					return err
				}
				bot.DisplayName = name
			}
		}
		// The owner comes first, because the role can't be higher than theirs.
		if in.Owner != nil && *in.Owner != bot.BotOwner {
			if err := s.give(ctx, tx, u, &bot, *in.Owner); err != nil {
				return err
			}
		}
		if in.Role != nil && *in.Role != bot.Role {
			if (*in.Role == auth.Owner || bot.Role == auth.Owner) && u.Role != auth.Owner {
				return people.ErrOwnerOnly
			}
			if !u.Administrator() {
				return people.ErrAdminOnly
			}
			if err := s.People.Auth.SetRole(ctx, tx, bot, *in.Role); err != nil {
				return err
			}
		}
		for _, one := range []struct {
			column string
			name   *string
		}{{"sends_to", in.SendsTo}, {"listens_to", in.ListensTo}} {
			if one.name == nil {
				continue
			}
			var id *int64
			if *one.name != "" {
				if id, err = channel(ctx, tx, u, one.name); err != nil {
					return err
				}
			}
			if _, err := tx.Exec(ctx, "UPDATE users SET "+one.column+" = $2 WHERE user_id = $1", bot.ID, id); err != nil {
				return err
			}
		}
		if in.All != nil {
			if _, err := tx.Exec(ctx, "UPDATE users SET listens_to_all = $2 WHERE user_id = $1", bot.ID, *in.All); err != nil {
				return err
			}
		}
		if err := s.move(ctx, tx, u, bot, wanted{in.Address, in.Command, in.Format}); err != nil {
			return err
		}
		if picture != nil {
			if _, err := files.SavePicture(ctx, tx, bot.ID, picture, false); err != nil {
				return err
			}
		}
		return s.describe(ctx, tx, c, bot, answer)
	})
	return answer, err
}

// give makes someone else the owner of a bot.
func (s *Service) give(ctx context.Context, tx pgx.Tx, u auth.User, bot *auth.User, to int64) error {
	if !u.Administrator() {
		return people.ErrAdminOnly
	}
	owner, err := auth.FindUser(ctx, tx, to)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return zulipapi.Fail("Failed to change owner, no such user")
	case err != nil:
		return err
	case !owner.Active:
		return zulipapi.Fail("Failed to change owner, user is deactivated")
	case owner.BotType != 0:
		return zulipapi.Fail("Failed to change owner, bots can't own other bots")
	}
	if err := people.RoomForBot(ctx, tx, owner.ID); err != nil {
		return err
	}
	var before *notices.Person
	if bot.BotOwner != 0 {
		before = &notices.Person{ID: bot.BotOwner}
		if err := tx.QueryRow(ctx, "SELECT display_name FROM users WHERE user_id = $1", bot.BotOwner).Scan(&before.Name); err != nil {
			return err
		}
	}
	// The database lowers its role to that of the owner.
	if err := tx.QueryRow(ctx, "UPDATE users SET bot_owner_id = $2 WHERE user_id = $1 RETURNING role", bot.ID, owner.ID).Scan(&bot.Role); err != nil {
		return err
	}
	bot.BotOwner = owner.ID
	return notices.BotOwner(ctx, tx, owner.ID, notices.Person{ID: u.ID, Name: u.DisplayName}, before, notices.Person{ID: bot.ID, Name: bot.DisplayName})
}

// describe puts what a bot is like now in an answer.
func (s *Service) describe(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, bot auth.User, answer map[string]any) error {
	d, err := defaultsOf(ctx, tx, c.User.ID, bot.ID)
	if err != nil {
		return err
	}
	d.in(answer)
	var picture, owner *string
	var ownerID *int64
	var everyone *bool
	if err := tx.QueryRow(ctx, "SELECT "+people.PictureSQL+`, o.user_id, o.email::text, o.email_visibility = 1
		FROM users u LEFT JOIN users o ON o.user_id = u.bot_owner_id WHERE u.user_id = $1`, bot.ID).Scan(&picture, &ownerID, &owner, &everyone); err != nil {
		return err
	}
	answer["full_name"], answer["avatar_url"] = bot.DisplayName, people.Picture(bot.ID, picture, false)
	if ownerID != nil {
		answer["bot_owner"] = people.Address(s.People.Domain(c), *ownerID, *owner, *everyone)
	}
	return nil
}

func (s *Service) deactivate(c *zulipapi.Call) (any, error) {
	if err := c.Read(&struct{}{}); err != nil {
		return nil, err
	}
	return nil, s.change(c, true, func(ctx context.Context, tx pgx.Tx, u auth.User) error {
		bot, err := find(ctx, tx, c, u)
		if err != nil || !bot.Active {
			return err
		}
		return s.People.Auth.Deactivate(ctx, tx, bot)
	})
}

func (s *Service) key(c *zulipapi.Call) (any, error) {
	return nil, s.change(c, false, func(ctx context.Context, tx pgx.Tx, u auth.User) error {
		if _, err := find(ctx, tx, c, u); err != nil {
			return err
		}
		return errKeyOnce
	})
}

// keyMade writes down that a bot has a new key, and tells its owner. by can be the bot.
func keyMade(ctx context.Context, tx pgx.Tx, by, bot auth.User) error {
	if err := audit.Record(ctx, tx, by.ID, "api"); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "SELECT audit_bot_key($1)", bot.ID); err != nil {
		return err
	}
	var owner *int64 // since the bot signed in, someone else may have become it
	if err := tx.QueryRow(ctx, "SELECT bot_owner_id FROM users WHERE user_id = $1", bot.ID).Scan(&owner); err != nil || owner == nil {
		return err
	}
	return notices.BotKey(ctx, tx, *owner, notices.Person{ID: by.ID, Name: by.DisplayName}, notices.Person{ID: bot.ID, Name: bot.DisplayName})
}

func (s *Service) newKey(c *zulipapi.Call) (any, error) {
	answer := map[string]any{}
	err := s.change(c, false, func(ctx context.Context, tx pgx.Tx, u auth.User) error {
		bot, err := find(ctx, tx, c, u)
		if err != nil {
			return err
		}
		if !bot.Active {
			return errOff // or whoever turns it on would let someone in
		}
		if answer["api_key"], err = auth.NewBotKey(ctx, tx, bot.ID); err != nil {
			return err
		}
		if err := newSecrets(ctx, tx, bot.ID, answer); err != nil {
			return err
		}
		return keyMade(ctx, tx, u, bot)
	})
	if err != nil {
		return nil, err
	}
	return answer, nil
}

// channel finds one by its name that u can open. Without a name there is none.
func channel(ctx context.Context, q access.Querier, u auth.User, name *string) (*int64, error) {
	if name == nil {
		return nil, nil
	}
	var id int64
	err := q.QueryRow(ctx, "SELECT c.channel_id FROM channels c JOIN channels_for($1) f USING (channel_id) WHERE f.can_open AND lower(c.name) = lower($2) AND NOT c.archived",
		u.ID, strings.ReplaceAll(strings.TrimSpace(*name), "\x00", "\uFFFF")).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, zulipapi.Fail(fmt.Sprintf("Invalid channel name '%s'", *name))
	}
	return &id, err
}
