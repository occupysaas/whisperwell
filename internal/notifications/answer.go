// Adapted from Zulip: zerver/lib/email_mirror.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. An answer has to come from the person's own
// address, and the person hears when it wasn't sent.

package notifications

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"log/slog"
	"net/mail"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	ours "github.com/occupysaas/whisperwell/internal/mail"
	"github.com/occupysaas/whisperwell/internal/markup"
	"github.com/occupysaas/whisperwell/internal/notices"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

var isToken = regexp.MustCompile(`^[a-z2-7]{26}$`)

var above = ours.Phrase{Key: "email.above"}

// replyTo makes an address for answers about a message.
func (s *Service) replyTo(ctx context.Context, person, message int64) (string, error) {
	token := strings.ToLower(rand.Text())
	hash := sha256.Sum256([]byte(token))
	_, err := s.DB.Exec(ctx, "INSERT INTO reply_addresses (token_hash, user_id, message_id) VALUES ($1, $2, $3)", hash[:], person, message)
	return s.Mailbox.with(token), err
}

// addressed are the headers that can have our address.
var addressed = []string{"Delivered-To", "X-Original-To", "Envelope-To", "To", "Cc"}

// tokenIn finds the token in an email's addresses, or nothing.
func (m *Mailbox) tokenIn(h mail.Header) string {
	for _, name := range addressed {
		for _, value := range h[name] {
			list, _ := mail.ParseAddressList(value)
			for _, a := range list {
				if token := m.token(a.Address); token != "" {
					return token
				}
			}
		}
	}
	return ""
}

// automatic says whether a program wrote an email by itself, such as during a holiday.
func automatic(h mail.Header) bool {
	kind := strings.ToLower(strings.TrimSpace(h.Get("Auto-Submitted")))
	switch strings.ToLower(strings.TrimSpace(h.Get("Precedence"))) {
	case "bulk", "junk", "list", "auto_reply":
		return true
	}
	return kind != "" && kind != "no" || h.Get("X-Autoreply") != "" || h.Get("X-Autorespond") != "" || h.Get("List-Id") != "" || strings.TrimSpace(h.Get("Return-Path")) == "<>"
}

// answer writes an email's text in the conversation that it answers to. done says that
// the email isn't needed any more. With an error it's read again later. delivery names it
// if it has no Message-ID.
func (s *Service) answer(ctx context.Context, raw io.Reader, delivery string) (done bool, err error) {
	m, err := mail.ReadMessage(raw)
	if err != nil {
		slog.Info("an answer by email can't be read")
		return false, nil
	}
	token := s.Mailbox.tokenIn(m.Header)
	if token == "" || automatic(m.Header) {
		return false, nil
	}
	hash := sha256.Sum256([]byte(token))
	var person int64
	var about *int64
	var address string
	err = s.DB.QueryRow(ctx, "SELECT user_id, message_id, email::text FROM reply_addresses JOIN users USING (user_id) WHERE token_hash = $1 AND active AND made > now() - interval '60 days'", hash[:]).Scan(&person, &about, &address)
	if errors.Is(err, pgx.ErrNoRows) {
		slog.Info("an answer by email came to an address that doesn't work any more")
		return false, nil
	}
	if err != nil {
		return false, err
	}

	name := strings.TrimSpace(m.Header.Get("Message-Id"))
	if name == "" {
		name = delivery
	}
	problem := ""
	from, err := mail.ParseAddressList(m.Header.Get("From"))
	text, readError := readAnswer(m, ours.Marks(above))
	safe := false
	text.text, safe = withoutToken(text.text, token)
	switch {
	case err != nil || len(from) != 1 || !strings.EqualFold(from[0].Address, address):
		problem = "notice.answerAddress"
	case about == nil || readError != nil || !safe || text.text == "" || utf8.RuneCountInString(text.text) > markup.MaxContent:
		problem = "notice.answerFailed"
	}
	// The server can stop before it marks an email, and some mailboxes show one again after
	// it was deleted. What happened the first time counts.
	id := sha256.Sum256([]byte(token + " " + name + " " + text.text))
	var sent bool
	err = s.DB.QueryRow(ctx, "SELECT sent FROM answered_emails WHERE email_hash = $1", id[:]).Scan(&sent)
	if !errors.Is(err, pgx.ErrNoRows) {
		return sent, err
	}
	finish := func(sent bool, tell string, write func(pgx.Tx) error) error {
		return s.Messages.People.Auth.Begin(ctx, func(tx pgx.Tx) error {
			if tell != "" {
				// The bot's messages need it, and it comes before other locks.
				if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('account administration'))"); err != nil {
					return err
				}
			}
			if _, err := tx.Exec(ctx, "INSERT INTO answered_emails (email_hash, sent) VALUES ($1, $2)", id[:], sent); err != nil {
				return err
			}
			if err := write(tx); err != nil || tell == "" {
				return err
			}
			return notices.Answer(ctx, tx, person, tell)
		})
	}
	if problem == "" {
		tell := ""
		if text.files {
			tell = "notice.answerFiles"
		}
		err = finish(true, tell, func(tx pgx.Tx) error {
			return s.Messages.Answer(ctx, tx, person, *about, s.Site, "Email", text.text)
		})
		var refused *zulipapi.Error
		if !errors.As(err, &refused) {
			return err == nil, err
		}
		problem = "notice.answerFailed"
	}
	// What wasn't sent stays in the mailbox.
	return false, finish(false, problem, func(pgx.Tx) error { return nil })
}

// withoutToken takes away what a program quoted of our address, as whoever knows it could
// answer too. safe is false if some of it may be left.
func withoutToken(text, token string) (clean string, safe bool) {
	find := regexp.MustCompile("(?i)" + token)
	var lines []string
	for line := range strings.Lines(text) {
		if find.MatchString(line) {
			if headerLine.MatchString(strings.TrimSpace(line)) {
				continue
			}
			line = find.ReplaceAllString(line, "…")
		}
		lines = append(lines, line)
	}
	clean = strings.TrimSpace(strings.Join(lines, ""))
	letters := strings.Map(func(r rune) rune {
		if r < utf8.RuneSelf && (r >= 'a' && r <= 'z' || r >= '2' && r <= '7') {
			return r
		}
		return -1
	}, strings.ToLower(clean))
	return clean, !strings.Contains(letters, token)
}
