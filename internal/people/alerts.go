// Adapted from Zulip: zerver/views/alert_words.py, zerver/actions/alert_words.py and
// zerver/lib/alert_words.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go, with a limit on how many words someone has.

package people

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

// Sending looks for everyone's words, so there is a limit.
const (
	mostAlertWords = 100
	longestAlert   = 100
)

func alertWords(ctx context.Context, tx pgx.Tx, id int64) (words []string, err error) {
	err = tx.QueryRow(ctx, "SELECT coalesce(array_agg(word ORDER BY added), '{}') FROM alert_words WHERE user_id = $1", id).Scan(&words)
	return words, err
}

func alertsLive(live *events.Service) {
	live.State("alert_words", func(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, _ events.Wishes, state map[string]any) (err error) {
		state["alert_words"], err = alertWords(ctx, tx, c.User.ID)
		return err
	})
	live.Kind("alert_words", func(_ context.Context, _ pgx.Tx, _ *events.Reader, c events.Change) ([]map[string]any, error) {
		return []map[string]any{{"alert_words": json.RawMessage(c.Note)}}, nil
	})
}

// changeAlerts adds or removes words, or lists them, by the request's method.
func (s *Service) changeAlerts(c *zulipapi.Call) (any, error) {
	var in struct {
		Words []string `json:"alert_words"`
	}
	ctx, method := c.Request.Context(), c.Request.Method
	if method != http.MethodGet {
		if err := c.Read(&in); err != nil {
			return nil, err
		}
	}
	var clean []string
	for i, word := range in.Words {
		if method == http.MethodPost {
			if utf8.RuneCountInString(word) > longestAlert {
				return nil, zulipapi.Fail(fmt.Sprintf("alert_words[%d] is too long (limit: %d characters)", i, longestAlert))
			}
			if strings.ContainsRune(word, 0) {
				return nil, zulipapi.Fail(fmt.Sprintf("alert_words[%d] is not valid", i))
			}
			word = strings.TrimSpace(word)
		}
		if word != "" && !strings.ContainsRune(word, 0) {
			clean = append(clean, word)
		}
	}
	var words []string
	err := s.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) (err error) {
		switch method {
		case http.MethodPost:
			_, err = tx.Exec(ctx, `INSERT INTO alert_words (user_id, word) SELECT $1, word FROM unnest($2::text[]) WITH ORDINALITY AS w(word, n) ORDER BY n ON CONFLICT DO NOTHING`, u.ID, clean)
		case http.MethodDelete:
			_, err = tx.Exec(ctx, "DELETE FROM alert_words WHERE user_id = $1 AND lowered IN (SELECT lower(word) FROM unnest($2::text[]) AS word)", u.ID, clean)
		}
		if err == nil {
			words, err = alertWords(ctx, tx, u.ID)
		}
		if err != nil || method == http.MethodGet {
			return err
		}
		if method == http.MethodPost && len(words) > mostAlertWords {
			return zulipapi.Fail(fmt.Sprintf("You can have at most %d alert words.", mostAlertWords))
		}
		note, err := json.Marshal(words)
		if err == nil {
			_, err = tx.Exec(ctx, "INSERT INTO events(kind,people,note) VALUES ('alert_words',ARRAY[$1::bigint],$2)", u.ID, string(note))
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"alert_words": words}, nil
}
