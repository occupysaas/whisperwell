package slack

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/api"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/httpapi"
	"github.com/occupysaas/whisperwell/internal/notices"
)

// possible are the events that programs can hear of.
var possible = []string{"message.channels", "message.groups", "message.im", "message.mpim", "app_mention", "reaction_added", "reaction_removed",
	"member_joined_channel", "member_left_channel", "channel_created", "channel_rename", "channel_archive", "channel_unarchive",
	"group_rename", "group_archive", "group_unarchive", "team_join", "user_change"}

func (s *Service) appRoutes(mux *http.ServeMux) {
	const at = " /whisperwell/1/bots/{botId}/slack"
	mux.HandleFunc("GET"+at, s.Auth.Require(s.showApp))
	mux.HandleFunc("PUT"+at, s.Auth.Require(s.setApp))
	mux.HandleFunc("DELETE"+at, s.Auth.Require(s.endApp))
	mux.HandleFunc("POST"+at+"/keys", s.Auth.Require(s.renewKeys))
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

var errNoBot = httpapi.Fail(http.StatusNotFound, "No such bot")

// appBot finds an ordinary bot that u may change. Whoever has the keys of its program reads
// what it reads, so the rules are those for its API key.
func appBot(ctx context.Context, db querier, u auth.User, id int64) (bot auth.User, err error) {
	err = db.QueryRow(ctx, "SELECT user_id, display_name, coalesce(bot_owner_id, 0), role FROM users WHERE user_id = $1 AND bot_type = 1 AND server_bot IS NULL AND active AND ($3 OR bot_owner_id = $2)",
		id, u.ID, u.Administrator()).Scan(&bot.ID, &bot.DisplayName, &bot.BotOwner, &bot.Role)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		err = errNoBot
	case err == nil && (u.Role == auth.Guest || u.BotType != 0 || !u.MayEnter(bot)):
		err = httpapi.Fail(http.StatusForbidden, "You aren't allowed to change this bot.")
	}
	return bot, err
}

func readApp(ctx context.Context, db querier, bot int64) (out api.SlackApp, secret string, err error) {
	out.Possible = possible
	err = db.QueryRow(ctx, "SELECT address, events, secret FROM slack_apps WHERE user_id = $1", bot).Scan(&out.Address, &out.Events, &secret)
	if errors.Is(err, pgx.ErrNoRows) {
		err = httpapi.Fail(http.StatusNotFound, "This bot doesn't hear of events.")
	}
	return out, secret, err
}

func (s *Service) showApp(w http.ResponseWriter, r *http.Request, u auth.User) error {
	bot, err := appBot(r.Context(), s.DB, u, httpapi.ID(r, "botId"))
	if err != nil {
		return err
	}
	out, _, err := readApp(r.Context(), s.DB, bot.ID)
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, out)
	return nil
}

func newSecret() string {
	random := make([]byte, 16)
	_, _ = rand.Read(random) // it never fails
	return hex.EncodeToString(random)
}

func (s *Service) setApp(w http.ResponseWriter, r *http.Request, u auth.User) error {
	in, err := httpapi.Read[api.SlackAppChange](w, r)
	if err != nil {
		return err
	}
	for _, name := range in.Events {
		if !slices.Contains(possible, name) {
			return httpapi.Invalid(map[string]string{"events": "There is no event with this name."})
		}
	}
	slices.Sort(in.Events)
	in.Events = slices.Compact(in.Events)
	if in.Events == nil {
		in.Events = []string{}
	}
	ctx := r.Context()
	bot, err := appBot(ctx, s.DB, u, httpapi.ID(r, "botId"))
	if err != nil {
		return err
	}
	// Programs check the signature of the very first request, so they need the secret before.
	before, secret, err := readApp(ctx, s.DB, bot.ID)
	var missing *httpapi.Error
	fresh := errors.As(err, &missing)
	if err != nil && !fresh {
		return err
	}
	checked := in.Address != nil && (before.Address == nil || *in.Address != *before.Address)
	if checked {
		if fresh {
			return httpapi.Invalid(map[string]string{"address": "Save without an address first, and give the program its secret."})
		}
		if why := s.verify(ctx, *in.Address, secret); why != "" {
			return httpapi.Invalid(map[string]string{"address": why})
		}
	}
	var out api.SlackApp
	key, hash := newAppKey()
	err = s.Auth.Change(ctx, u, func(tx pgx.Tx, u auth.User) error {
		if bot, err = appBot(ctx, tx, u, bot.ID); err != nil {
			return err
		}
		if fresh {
			secret = newSecret()
			tag, err := tx.Exec(ctx, "INSERT INTO slack_apps (user_id, events, secret, key_hash) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING", bot.ID, in.Events, secret, hash)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return httpapi.Fail(http.StatusConflict, "Someone else just changed this.")
			}
			if err := keysMade(ctx, tx, u, bot); err != nil {
				return err
			}
		} else {
			// The address was checked with this secret.
			tag, err := tx.Exec(ctx, "UPDATE slack_apps SET address = $2, events = $3 WHERE user_id = $1 AND secret = $4", bot.ID, in.Address, in.Events, secret)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return httpapi.Fail(http.StatusConflict, "Someone else just changed this.")
			}
		}
		if checked && u.ID != bot.BotOwner && bot.BotOwner != 0 {
			to, _ := s.Sites.Post(*in.Address)
			if err := notices.BotAddress(ctx, tx, bot.BotOwner, notices.Person{ID: u.ID, Name: u.DisplayName}, notices.Person{ID: bot.ID, Name: bot.DisplayName}, to.Scheme+"://"+to.Host); err != nil {
				return err
			}
		}
		out, _, err = readApp(ctx, tx, bot.ID)
		return err
	})
	if err != nil {
		return err
	}
	if fresh {
		out.SigningSecret, out.AppToken = &secret, &key
	}
	httpapi.JSON(w, http.StatusOK, out)
	return nil
}

// keysMade tells the owner of a bot, as with its API key, also if it was themselves.
func keysMade(ctx context.Context, tx pgx.Tx, by, bot auth.User) error {
	if bot.BotOwner == 0 {
		return nil
	}
	return notices.BotListens(ctx, tx, bot.BotOwner, notices.Person{ID: by.ID, Name: by.DisplayName}, notices.Person{ID: bot.ID, Name: bot.DisplayName})
}

// warn tells the owner of a bot that its program doesn't take events, at most once an hour.
func (s *Service) warn(ctx context.Context, id int64) {
	err := s.Auth.Begin(ctx, func(tx pgx.Tx) error {
		if err := auth.LockAdministration(ctx, tx); err != nil {
			return err
		}
		var bot auth.User
		err := tx.QueryRow(ctx, "SELECT u.user_id, display_name, bot_owner_id FROM users u JOIN slack_apps USING (user_id) WHERE u.user_id = $1 AND active AND bot_owner_id IS NOT NULL", id).
			Scan(&bot.ID, &bot.DisplayName, &bot.BotOwner)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if due, err := notices.Due(ctx, tx, bot.ID, bot.BotOwner); err != nil || !due {
			return err
		}
		return notices.BotDeaf(ctx, tx, bot.BotOwner, notices.Person{ID: bot.ID, Name: bot.DisplayName})
	})
	if err != nil && ctx.Err() == nil {
		slog.Error("the owner of a bot wasn't told about a problem", "error", err)
	}
}

// warnLate tells owners whose programs have taken nothing for almost an hour. After that, events are dropped.
func (s *Service) warnLate(ctx context.Context) error {
	rows, err := s.DB.Query(ctx, "SELECT DISTINCT bot_id FROM slack_events WHERE happened_at < clock_timestamp() - interval '55 minutes'")
	if err != nil {
		return err
	}
	late, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	for _, bot := range late {
		s.warn(ctx, bot)
	}
	return err
}

func (s *Service) endApp(w http.ResponseWriter, r *http.Request, u auth.User) error {
	ctx := r.Context()
	err := s.Auth.Change(ctx, u, func(tx pgx.Tx, u auth.User) error {
		bot, err := appBot(ctx, tx, u, httpapi.ID(r, "botId"))
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "DELETE FROM slack_apps WHERE user_id = $1", bot.ID)
		return err
	})
	if err == nil {
		w.WriteHeader(http.StatusNoContent)
	}
	return err
}

func (s *Service) renewKeys(w http.ResponseWriter, r *http.Request, u auth.User) error {
	ctx := r.Context()
	var out api.SlackApp
	secret := newSecret()
	key, hash := newAppKey()
	err := s.Auth.Change(ctx, u, func(tx pgx.Tx, u auth.User) error {
		bot, err := appBot(ctx, tx, u, httpapi.ID(r, "botId"))
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE slack_apps SET secret = $2, key_hash = $3 WHERE user_id = $1", bot.ID, secret, hash); err != nil {
			return err
		}
		if out, _, err = readApp(ctx, tx, bot.ID); err != nil {
			return err
		}
		return keysMade(ctx, tx, u, bot)
	})
	if err != nil {
		return err
	}
	out.SigningSecret, out.AppToken = &secret, &key
	httpapi.JSON(w, http.StatusOK, out)
	return nil
}

// verify asks whether whoever is at an address expects events from here. why is empty if so.
func (s *Service) verify(ctx context.Context, address, secret string) (why string) {
	if _, ok := s.Sites.Post(address); !ok {
		return "The address has to begin with https:// and be on the internet, or belong to a site that whoever runs this server allows."
	}
	challenge := rand.Text()
	body, _ := json.Marshal(map[string]string{"type": "url_verification", "challenge": challenge}) // texts are always JSON
	res, err := s.send(ctx, address, secret, body, nil)
	if err != nil {
		return "There was no answer from this address within 3 seconds."
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(res.Body, 10_000))
	if err != nil || res.StatusCode/100 != 2 {
		return "The program at this address answered with an error."
	}
	var said struct{ Challenge string }
	got := strings.TrimSpace(string(data))
	if json.Unmarshal(data, &said) == nil && said.Challenge != "" {
		got = said.Challenge
	}
	if got != challenge {
		return "The program at this address didn't send the challenge back."
	}
	return ""
}

const patience = 3 * time.Second
