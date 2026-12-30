// Adapted from Zulip: zerver/views/realm_linkifiers.py and zerver/actions/realm_linkifiers.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go with PostgreSQL transactions.

package server

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/markup"
	"github.com/occupysaas/whisperwell/internal/people"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

type linkifier struct {
	ID           int64    `json:"id"`
	Pattern      string   `json:"pattern"`
	Template     string   `json:"url_template"`
	Example      *string  `json:"example_input"`
	Reverse      *string  `json:"reverse_template"`
	Alternatives []string `json:"alternative_url_templates"`
}

func listLinkifiers(ctx context.Context, db interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}) ([]linkifier, error) {
	rows, err := db.Query(ctx, "SELECT id,pattern,url_template,example_input,reverse_template,alternative_url_templates FROM linkifiers ORDER BY position")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[linkifier])
}

func linkifiers(a *zulipapi.API, s *people.Service, live *events.Service) {
	const kind = "realm_linkifiers"
	live.State(kind, func(ctx context.Context, tx pgx.Tx, _ *zulipapi.Call, w events.Wishes, state object) error {
		if !w.Templates {
			state[kind] = []linkifier{}
			return nil
		}
		list, err := listLinkifiers(ctx, tx)
		state[kind] = list
		return err
	})
	live.Kind(kind, func(_ context.Context, _ pgx.Tx, _ *events.Reader, c events.Change) ([]object, error) {
		return []object{{kind: json.RawMessage(c.Note)}}, nil
	})
	a.Handle("get-linkifiers", func(c *zulipapi.Call) (any, error) {
		list, err := listLinkifiers(c.Request.Context(), s.DB)
		return object{"linkifiers": list}, err
	})
	for _, op := range []string{"add-linkifier", "update-linkifier", "remove-linkifier", "reorder-linkifiers"} {
		a.Handle(op, func(c *zulipapi.Call) (any, error) {
			ctx := c.Request.Context()
			result := object{}
			// Change locks administration before checking the role and reading the order.
			err := s.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
				if !u.Administrator() {
					return &zulipapi.Error{Code: "UNAUTHORIZED_PRINCIPAL", Message: "Must be an organization administrator"}
				}
				list, err := listLinkifiers(ctx, tx)
				if err != nil {
					return err
				}
				if err := changeLinkifiers(ctx, tx, c, op, list, result); err != nil || op == "reorder-linkifiers" && len(list) == 0 {
					return err
				}
				// A queue may read several changes together. Keep each order as it was.
				list, err = listLinkifiers(ctx, tx)
				if err != nil {
					return err
				}
				data, err := json.Marshal(list)
				if err != nil {
					return err
				}
				_, err = tx.Exec(ctx, "SELECT tell_everyone('realm_linkifiers',NULL,NULL,NULL,$1)", string(data))
				return err
			})
			return result, err
		})
	}
}

func changeLinkifiers(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, op string, list []linkifier, result object) error {
	if op == "reorder-linkifiers" {
		var in struct {
			IDs []int64 `json:"ordered_linkifier_ids"`
		}
		if err := c.Read(&in); err != nil {
			return err
		}
		return reorder(ctx, tx, list, in.IDs)
	}
	l := linkifier{Alternatives: []string{}}
	if op != "add-linkifier" {
		for _, item := range list {
			if item.ID == c.ID("filter_id") {
				l = item
				break
			}
		}
		if l.ID == 0 {
			return zulipapi.Fail("Linkifier not found.")
		}
		if op == "remove-linkifier" {
			_, err := tx.Exec(ctx, "DELETE FROM linkifiers WHERE id=$1", l.ID)
			return err
		}
	}
	if err := c.Read(&l); err != nil {
		return err
	}
	if err := l.save(ctx, tx, list); err != nil {
		return err
	}
	if op == "add-linkifier" {
		result["id"] = l.ID
	}
	return nil
}

func optionalText(p **string) string {
	if *p == nil {
		return ""
	}
	s := strings.TrimSpace(**p)
	*p = &s
	if s == "" {
		*p = nil
	}
	return s
}

func (l *linkifier) save(ctx context.Context, tx pgx.Tx, list []linkifier) error {
	l.Pattern = strings.TrimSpace(l.Pattern)
	l.Template = strings.TrimSpace(l.Template)
	rule := markup.Linkifier{Pattern: l.Pattern, Template: l.Template}
	if err := rule.Validate(optionalText(&l.Example), optionalText(&l.Reverse), l.Alternatives); err != nil {
		// Zulip also says which field is wrong.
		field := "__all__"
		switch says := err.Error(); {
		case l.Pattern == "" || strings.HasPrefix(says, "Bad regular expression"):
			field = "pattern"
		case l.Template == "" || says == "Invalid URL template.":
			field = "url_template"
		}
		return &zulipapi.Error{Code: "BAD_REQUEST", Message: err.Error(), Data: object{"errors": object{field: []string{err.Error()}}}}
	}
	for _, old := range list {
		if old.ID != l.ID && old.Pattern == l.Pattern {
			return zulipapi.Fail("Realm filter with this Realm and Pattern already exists.")
		}
	}
	if l.ID == 0 {
		if len(list) >= markup.MaxRules {
			return zulipapi.Fail("Too many linkifiers.")
		}
		return tx.QueryRow(ctx, `INSERT INTO linkifiers(pattern,url_template,example_input,reverse_template,alternative_url_templates,position)
            SELECT $1,$2,$3,$4,$5,coalesce(max(position),0)+1 FROM linkifiers RETURNING id`, l.Pattern, l.Template, l.Example, l.Reverse, l.Alternatives).Scan(&l.ID)
	}
	_, err := tx.Exec(ctx, `UPDATE linkifiers SET pattern=$1,url_template=$2,example_input=$3,reverse_template=$4,alternative_url_templates=$5 WHERE id=$6`, l.Pattern, l.Template, l.Example, l.Reverse, l.Alternatives, l.ID)
	return err
}

func reorder(ctx context.Context, tx pgx.Tx, list []linkifier, ids []int64) error {
	seen := map[int64]bool{}
	for _, id := range ids {
		if seen[id] {
			return zulipapi.Fail("The ordered list must not contain duplicated linkifiers")
		}
		seen[id] = true
	}
	for _, l := range list {
		delete(seen, l.ID)
	}
	if len(seen) != 0 || len(ids) != len(list) {
		return zulipapi.Fail("The ordered list must enumerate all existing linkifiers exactly once")
	}
	_, err := tx.Exec(ctx, `UPDATE linkifiers l SET position=t.n FROM unnest($1::bigint[]) WITH ORDINALITY t(id,n) WHERE l.id=t.id`, ids)
	return err
}
