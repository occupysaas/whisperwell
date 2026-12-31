// Adapted from Zulip: zerver/lib/narrow.py and zerver/views/message_fetch.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go with indexed word prefixes.

package messages

import (
	"context"
	"errors"
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/occupysaas/whisperwell/internal/search"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

func (n *narrow) addSearch(ctx context.Context, tx pgx.Tx, t term) error {
	text := t.text()
	if len(text) > 4096 || len(n.search) >= 32 {
		return badNarrow("Search is too long")
	}
	words := search.Words(text)
	n.count += len(words)
	if n.count > 64 {
		return badNarrow("Too many search words (maximum 64)")
	}
	for _, w := range words {
		if len(w) > 128 {
			return badNarrow("Search word exceeds 128 bytes")
		}
	}
	condition := "false"
	if len(words) > 0 {
		// PostgreSQL has to know the words when it plans, or it goes through every message.
		var query string
		if err := tx.QueryRow(ctx, "SELECT search_query($1)::text", words).Scan(&query); err != nil {
			return err
		}
		condition = "x.words @@ " + n.arg(query) + "::text::tsquery"
		if !t.negated {
			n.positive = append(n.positive, words...)
		}
		parts := strings.Split(text, `"`)
		if len(parts) > 129 {
			return badNarrow("Too many search phrases")
		}
		for i := 1; i+1 < len(parts); i += 2 {
			if parts[i] == "" {
				continue
			}
			a := n.arg(search.Fold(parts[i]))
			condition += " AND (strpos(x.body," + a + ")>0 OR strpos(x.subject," + a + ")>0)"
		}
	}
	n.search = append(n.search, unless(t.negated, condition))
	return nil
}

// someMessages are few enough to look at each.
const someMessages = 2000

func (n *narrow) searchIDs(ctx context.Context, tx pgx.Tx, args []any, bound, order, most string, from int64, limit int) ([]int64, error) {
	conditions := n.conditions()
	where := ""
	for _, c := range conditions {
		where += " AND " + c
	}
	if n.flags != "" {
		where += " AND EXISTS (SELECT FROM message_flags f WHERE f.user_id=$1 AND f.message_id=m.message_id AND " + n.flags + ")"
	}
	prefix := "WITH mine AS MATERIALIZED (SELECT * FROM " + n.from() + " r" + n.chosen() + ")"
	query := strings.Join(n.search, " AND ")
	if err := searchTimeout(ctx, tx, 0); err != nil {
		return nil, err
	}
	// Few places are found through the index too, so that a search neither reads other
	// places nor takes longer because of them. More would cost more than they save.
	few := n.flags != ""
	var places []string
	sql, some := only(prefix+" SELECT array_agg(place) FROM (SELECT DISTINCT coalesce('#c' || channel_id, '#d' || conversation_id) AS place FROM mine LIMIT 51) p", n.args)
	if err := tx.QueryRow(ctx, sql, some...).Scan(&places); err != nil {
		return nil, err
	}
	if len(places) == 0 {
		return nil, nil
	}
	if len(places) <= 50 {
		few = true
		args = append(args, "'"+strings.Join(places, "' | '")+"'")
		query += " AND x.words @@ $" + strconv.Itoa(len(args)) + "::text::tsquery"
	}
	// In few places, first the nearest messages there. Often that is all of them, as in a
	// topic or among starred messages.
	var nearest []int64
	if few {
		plain := *n
		plain.search = nil
		ids, err := plain.find(ctx, tx, strings.HasSuffix(order, "DESC"), from, someMessages)
		if err != nil {
			return nil, err
		}
		if err := searchTimeout(ctx, tx, 0); err != nil {
			return nil, err
		}
		sql, some := only("SELECT x.message_id FROM message_search x WHERE x.message_id = ANY($"+strconv.Itoa(len(args)+1)+"::bigint[]) AND "+query+" "+strings.ReplaceAll(order, "m.message_id", "x.message_id")+" LIMIT "+most, append(slices.Clone(args), ids))
		rows, err := tx.Query(ctx, sql, some...)
		if err != nil {
			return nil, err
		}
		found, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil || len(found) >= limit || len(ids) < someMessages {
			return found, err
		}
		nearest = found
	}
	// By a number that isn't in an index, so that PostgreSQL doesn't start there.
	inIndex := strings.NewReplacer("m.message_id", "x.message_id").Replace
	unindexed := strings.NewReplacer("m.message_id", "(x.message_id + 0)").Replace
	end := " CROSS JOIN LATERAL (SELECT * FROM messages WHERE message_id = x.message_id OFFSET 0) m WHERE true" + where + n.reached() + " " + inIndex(order) + " LIMIT " + most
	// First the nearest messages, where a frequent word has enough matches.
	near := prefix + " SELECT x.message_id FROM (SELECT x.message_id FROM (SELECT * FROM message_search x WHERE " + inIndex(bound+" "+order) + " LIMIT 50000) x WHERE " + query + " OFFSET 0) x" + end
	// Then all that the index finds, in their order.
	all := prefix + " SELECT x.message_id FROM (SELECT x.message_id + 0 AS message_id FROM message_search x WHERE " + unindexed(bound) + " AND " + query + " " + unindexed(order) + " OFFSET 0) x" + end
	run := func(tx pgx.Tx, sql string, spare time.Duration) ([]int64, error) {
		if err := searchTimeout(ctx, tx, spare); err != nil {
			return nil, err
		}
		rows, err := tx.Query(ctx, sql, args...)
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, pgx.RowTo[int64])
	}
	ids, err := run(tx, near, 0)
	if err != nil || len(ids) >= limit {
		return ids, err
	}
	// Both have the nearest matches without a gap, so the longer list has the other in it.
	if len(nearest) > len(ids) {
		ids = nearest
	}
	// With some found, there has to be time left to show them if this takes too long.
	var spare time.Duration
	if len(ids) > 0 {
		spare = time.Second
	}
	var found []int64
	err = pgx.BeginFunc(ctx, tx, func(tx pgx.Tx) (err error) {
		found, err = run(tx, all, spare)
		return err
	})
	if len(ids) > 0 && tooSlow(err) && ctx.Err() == nil {
		n.cut = true
		return ids, nil
	}
	return found, err
}

// tooSlow says whether a statement ended because of its time.
func tooSlow(err error) bool {
	var e *pgconn.PgError
	return errors.Is(err, context.DeadlineExceeded) || errors.As(err, &e) && e.Code == "57014"
}

var parameter = regexp.MustCompile(`\$\d+`)

// only leaves out the values that a part of a query doesn't have, which PostgreSQL refuses.
func only(sql string, args []any) (string, []any) {
	var some []any
	places := map[string]string{}
	sql = parameter.ReplaceAllStringFunc(sql, func(name string) string {
		if places[name] == "" {
			i, _ := strconv.Atoi(name[1:])
			some = append(some, args[i-1])
			places[name] = "$" + strconv.Itoa(len(some))
		}
		return places[name]
	})
	return sql, some
}

// Let PostgreSQL cancel the statement before the client deadline closes the socket.
func searchTimeout(ctx context.Context, tx pgx.Tx, spare time.Duration) error {
	deadline, ok := ctx.Deadline()
	if !ok {
		return nil
	}
	ms := (time.Until(deadline) - spare).Milliseconds() - 25
	if ms <= 0 {
		return context.DeadlineExceeded
	}
	// Compiling a query takes longer than a search, and a plan for any words is slow.
	_, err := tx.Exec(ctx, "SELECT set_config('statement_timeout',$1,true), set_config('jit','off',true), set_config('plan_cache_mode','force_custom_plan',true)", strconv.FormatInt(ms, 10))
	return err
}

// searchContext gives a search five seconds. Searches together use at most half of the
// connections to the database, so that others don't have to wait for them.
func (s *Service) searchContext(ctx context.Context, terms filters) (context.Context, context.CancelFunc) {
	if !slices.ContainsFunc(terms, func(t term) bool { return t.operator == "search" }) {
		return ctx, func() {}
	}
	s.once.Do(func() { s.searches = make(chan struct{}, max(1, s.DB.Config().MaxConns/2)) })
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	select {
	case s.searches <- struct{}{}:
		return ctx, func() { cancel(); <-s.searches }
	case <-ctx.Done():
		return ctx, cancel
	}
}

func searchError(ctx context.Context, terms filters, err error) error {
	if err == nil || !slices.ContainsFunc(terms, func(t term) bool { return t.operator == "search" }) {
		return err
	}
	if tooSlow(err) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return zulipapi.Fail("Search timed out after 5 seconds. Try a narrower search.")
	}
	return err
}

type matches struct {
	Content string `json:"match_content"`
	Subject string `json:"match_subject"`
}

func (n *narrow) highlight(ctx context.Context, tx pgx.Tx, list []shown) error {
	if len(n.positive) == 0 {
		for i, m := range list {
			list[i].matches = &matches{m.page, html.EscapeString(m.Topic)}
		}
		return nil
	}
	tokens := map[string]bool{}
	for _, m := range list {
		if err := ctx.Err(); err != nil {
			return err
		}
		for _, w := range search.Words(m.Topic + " " + search.Read(m.page).Text) {
			if len(w) <= 512 {
				tokens[w] = false
			}
		}
	}
	var all []string
	for w := range tokens {
		all = append(all, w)
	}
	if err := searchTimeout(ctx, tx, 0); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT w FROM unnest($1::text[]) w WHERE search_vector(ARRAY[w]) @@ ANY(ARRAY(SELECT search_query(ARRAY[q]) FROM unnest($2::text[]) q))`, all, n.positive)
	if err != nil {
		return err
	}
	found, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, w := range found {
		tokens[w] = true
	}
	match := func(w string) bool {
		if tokens[w] {
			return true
		}
		for _, q := range n.positive {
			if strings.HasPrefix(w, q) {
				return true
			}
		}
		return false
	}
	for i, m := range list {
		if err := ctx.Err(); err != nil {
			return err
		}
		list[i].matches = &matches{search.Mark(m.page, match), search.Mark(html.EscapeString(m.Topic), match)}
	}
	return nil
}

func (s *Service) matches(c *zulipapi.Call) (any, error) {
	var in struct {
		IDs    []int64 `json:"msg_ids"`
		Narrow filters `json:"narrow"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	if len(in.IDs) > maxAtOnce {
		return nil, zulipapi.Fail("Too many messages requested.")
	}
	ctx, cancel := s.searchContext(c.Request.Context(), in.Narrow)
	defer cancel()
	result := map[int64]*matches{}
	err := s.view(ctx, func(tx pgx.Tx) error {
		n, err := s.narrow(ctx, tx, c, in.Narrow)
		if err != nil || n.nothing {
			return err
		}
		ids, err := n.among(ctx, tx, in.IDs)
		if err != nil {
			return err
		}
		list, err := s.read(ctx, tx, c, ids, format{Markdown: true})
		if err != nil {
			return err
		}
		if err = n.highlight(ctx, tx, list); err != nil {
			return err
		}
		for _, m := range list {
			result[m.ID] = m.matches
		}
		return nil
	})
	return map[string]any{"messages": result}, searchError(ctx, in.Narrow, err)
}
