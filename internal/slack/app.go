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
	mux.HandleFunc("POST"+at, s.Auth.Require(s.beginApp))
	mux.HandleFunc("PUT"+at, s.Auth.Require(s.setApp))
	mux.HandleFunc("DELETE"+at, s.Auth.Require(s.endApp))
	mux.HandleFunc("POST"+at+"/keys", s.Auth.Require(s.renewKeys))
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

var errNoBot = httpapi.Fail(http.StatusNotFound, "No such bot")

// appBot finds an ordinary bot that u may change. Whoever has the keys of its program reads
// what it reads, so the rules are those for its API key.
func appBot(ctx context.Context, db querier, u auth.User, id int64) (bot auth.User, err error) {
	rows, err := db.Query(ctx, "SELECT "+auth.Columns+" FROM users u WHERE u.user_id = $1 AND u.bot_type = 1 AND u.server_bot IS NULL AND u.active AND ($3 OR u.bot_owner_id = $2)", id, u.ID, u.Administrator())
	if err != nil {
		return bot, err
	}
	bot, err = pgx.CollectExactlyOneRow(rows, auth.ScanUser)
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

func readChange(w http.ResponseWriter, r *http.Request) (in api.SlackAppChange, err error) {
	if in, err = httpapi.Read[api.SlackAppChange](w, r); err != nil {
		return in, err
	}
	for _, name := range in.Events {
		if !slices.Contains(possible, name) {
			return in, httpapi.Invalid(map[string]string{"events": "There is no event with this name."})
		}
	}
	slices.Sort(in.Events)
	in.Events = slices.Compact(in.Events)
	if in.Events == nil {
		in.Events = []string{}
	}
	return in, nil
}

var errChanged = httpapi.Fail(http.StatusConflict, "Someone else just changed this.")

// beginApp makes the keys. Programs check the signature of the very first request, so they
// need the secret before they have an address.
func (s *Service) beginApp(w http.ResponseWriter, r *http.Request, u auth.User) error {
	in, err := readChange(w, r)
	if err != nil {
		return err
	}
	if in.Address != nil {
		return httpapi.Invalid(map[string]string{"address": "Save without an address first, and give the program its secret."})
	}
	ctx := r.Context()
	var out api.SlackApp
	secret := newSecret()
	key, hash := newAppKey()
	err = s.Auth.Change(ctx, u, func(tx pgx.Tx, u auth.User) error {
		bot, err := appBot(ctx, tx, u, httpapi.ID(r, "botId"))
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, "INSERT INTO slack_apps (user_id, events, secret, key_hash) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING", bot.ID, in.Events, secret, hash)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errChanged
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

func (s *Service) setApp(w http.ResponseWriter, r *http.Request, u auth.User) error {
	in, err := readChange(w, r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	bot, err := appBot(ctx, s.DB, u, httpapi.ID(r, "botId"))
	if err != nil {
		return err
	}
	before, secret, err := readApp(ctx, s.DB, bot.ID)
	if err != nil {
		return err
	}
	checked := in.Address != nil && (before.Address == nil || *in.Address != *before.Address)
	if checked {
		if why := s.verify(ctx, *in.Address, secret); why != "" {
			return httpapi.Invalid(map[string]string{"address": why})
		}
	}
	var out api.SlackApp
	err = s.Auth.Change(ctx, u, func(tx pgx.Tx, u auth.User) error {
		if bot, err = appBot(ctx, tx, u, bot.ID); err != nil {
			return err
		}
		// The address was checked with this secret.
		tag, err := tx.Exec(ctx, "UPDATE slack_apps SET address = $2, events = $3 WHERE user_id = $1 AND secret = $4", bot.ID, in.Address, in.Events, secret)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errChanged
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

// clean drops what nobody took for an hour, and tells the owners.
func (s *Service) clean(ctx context.Context) error {
	if _, err := s.DB.Exec(ctx, "DELETE FROM slack_deleted WHERE deleted_at < statement_timestamp() - interval '1 hour'"); err != nil {
		return err
	}
	if _, err := s.DB.Exec(ctx, "DELETE FROM slack_asks WHERE made_at < statement_timestamp() - interval '1 minute'"); err != nil {
		return err
	}
	if _, err := s.DB.Exec(ctx, "DELETE FROM slack_answers WHERE made_at < statement_timestamp() - interval '30 minutes'"); err != nil {
		return err
	}
	for table, life := range map[string]string{"slack_triggers": "1 minute", "slack_views": "1 day", "slack_offers": "1 day", "slack_notes": "1 hour"} {
		if _, err := s.DB.Exec(ctx, "DELETE FROM "+table+" WHERE made_at < statement_timestamp() - $1::interval", life); err != nil {
			return err
		}
	}
	rows, err := s.DB.Query(ctx, `WITH late AS (DELETE FROM slack_events WHERE happened_at <= statement_timestamp() - interval '1 hour' RETURNING bot_id)
		SELECT DISTINCT bot_id FROM late`)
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
