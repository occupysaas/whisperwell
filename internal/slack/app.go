package slack

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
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

// bot finds an ordinary bot that u may change.
func appBot(ctx context.Context, db querier, u auth.User, id int64) (bot auth.User, err error) {
	err = db.QueryRow(ctx, "SELECT user_id, display_name, coalesce(bot_owner_id, 0) FROM users WHERE user_id = $1 AND bot_type = 1 AND server_bot IS NULL AND active AND ($3 OR bot_owner_id = $2)",
		id, u.ID, u.Administrator()).Scan(&bot.ID, &bot.DisplayName, &bot.BotOwner)
	if errors.Is(err, pgx.ErrNoRows) {
		err = errNoBot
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
		out, _, err = readApp(ctx, tx, bot.ID)
		return err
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
